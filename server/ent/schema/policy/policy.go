// Package policy implements fail-closed Ent privacy policies for the Shots
// platform Ent client (ADR-0007 / INV-01 / INV-02).
//
// Zero-cycle guarantee: this package intentionally imports ONLY entgo.io/ent,
// entgo.io/ent/entql, entgo.io/ent/privacy, and internal/tenantctx — NEVER
// services/ent or services/ent/privacy — so ent/schema can attach Policy()
// methods without creating Go import cycles.
//
// Performance guarantee: every rule evaluates strictly in-memory from
// tenantctx.FromContext(ctx) and injects entql.P predicates onto the query or
// mutation filter, issuing ZERO extra database round-trips.
package policy

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
	"sync"

	"entgo.io/ent"
	"entgo.io/ent/entql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// Filter matches the entql.P filter interface implemented by generated Ent
// query and mutation filters (<Entity>Filter) without importing services/ent.
type Filter interface {
	Where(entql.P)
}

type stringIDGetter interface {
	ID() (string, bool)
}

var filterMethodCache sync.Map // map[reflect.Type]int (-1 if absent)

// extractFilter resolves the entql Filter from an Ent query or mutation.
// Fast path checks direct Filter interface implementation (used by tests);
// generated Ent builders expose Filter() *<Entity>Filter, whose concrete return
// type satisfies Filter.
func extractFilter(target any) (Filter, bool) {
	if target == nil {
		return nil, false
	}
	if f, ok := target.(Filter); ok {
		return f, true
	}
	t := reflect.TypeOf(target)
	idx := -1
	if cached, ok := filterMethodCache.Load(t); ok {
		idx = cached.(int)
	} else {
		if m, exists := t.MethodByName("Filter"); exists && m.Type.NumIn() == 1 && m.Type.NumOut() == 1 {
			idx = m.Index
		}
		filterMethodCache.Store(t, idx)
	}
	if idx < 0 {
		return nil, false
	}
	out := reflect.ValueOf(target).Method(idx).Call(nil)
	if len(out) != 1 || out[0].IsNil() {
		return nil, false
	}
	f, ok := out[0].Interface().(Filter)
	return f, ok
}

// queryRuleFunc adapts an ordinary function into a privacy.QueryRule.
type queryRuleFunc func(context.Context, ent.Query) error

func (f queryRuleFunc) EvalQuery(ctx context.Context, q ent.Query) error {
	return f(ctx, q)
}

// denyDecision returns privacy.Denyf in normal (fail-closed) execution.
// Only when tenantctx.IsPrivacyShadowMode(ctx) is explicitly enabled on ctx
// (diagnostic/rollout test aid, never enabled in production) does it log a
// warning and return privacy.Allow.
func denyDecision(ctx context.Context, reason string) error {
	if tenantctx.IsPrivacyShadowMode(ctx) {
		slog.Warn("ent privacy shadow violation", "reason", reason)
		return privacy.Allow
	}
	return privacy.Denyf("policy: %s", reason)
}

// DenyIfNoViewer fails closed whenever ctx carries no valid Viewer (missing,
// zero, or SystemViewer with blank Reason).
func DenyIfNoViewer() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || v.IsZero() {
			return denyDecision(ctx, "missing viewer in context")
		}
		return privacy.Skip
	})
}

// AllowIfSystemViewer explicitly permits audited SystemViewer contexts that
// carry a non-empty Reason. Non-system viewers fall through via privacy.Skip.
func AllowIfSystemViewer() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if ok && v.IsSystem() {
			return privacy.Allow
		}
		return privacy.Skip
	})
}

// RequireSessionRule denies any non-session TenantViewer (rejecting API keys,
// webhooks, support grants, and service actors). Intended for CASA Tier 2
// private schemas after AllowIfSystemViewer.
func RequireSessionRule() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		return privacy.Skip
	})
}

// DenyImmutableUpdateRule unconditionally rejects OpUpdate and OpUpdateOne on
// append-only schemas (even for SystemViewer and even in shadow mode).
func DenyImmutableUpdateRule() privacy.MutationRule {
	return privacy.OnMutationOperation(privacy.MutationRuleFunc(func(_ context.Context, m ent.Mutation) error {
		return privacy.Denyf("policy: %s is immutable and cannot be updated", m.Type())
	}), ent.OpUpdate|ent.OpUpdateOne)
}

// DenyAuditLogDeleteRule rejects OpDelete and OpDeleteOne on AuditLog unless
// tenantctx.IsAuditRetention(ctx) is explicitly active (mirroring PostgreSQL
// shots.audit_retention = 'on'), even for SystemViewer.
func DenyAuditLogDeleteRule() privacy.MutationRule {
	return privacy.OnMutationOperation(privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		if !tenantctx.IsAuditRetention(ctx) {
			return privacy.Denyf("policy: %s cannot be deleted without audit retention context", m.Type())
		}
		return privacy.Skip
	}), ent.OpDelete|ent.OpDeleteOne)
}

// HumanOnlyApprovalMutationRule requires a signed-in human session (or audited
// SystemViewer) whenever an Approval row is created or updated to a final
// decision status (APPROVED or REJECTED). Pending approval creation by
// rendering/automation paths remains permitted for tenant viewers.
func HumanOnlyApprovalMutationRule() privacy.MutationRule {
	return privacy.OnMutationOperation(privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		statusVal, set := m.Field("status")
		if !set {
			return privacy.Skip
		}
		status := strings.ToUpper(strings.TrimSpace(stringValue(statusVal)))
		if status != "APPROVED" && status != "REJECTED" {
			return privacy.Skip
		}
		v, ok := tenantctx.FromContext(ctx)
		if ok && v.IsSystem() {
			return privacy.Skip
		}
		if !ok || !v.IsSession() {
			return privacy.Denyf("policy: %s decision %q requires a human session", m.Type(), status)
		}
		return privacy.Skip
	}), ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
}

// FilterTenantQueryRule scopes every query to viewer.OrganizationID() by
// injecting entql.FieldEQ(col, orgID) onto the query filter.
func FilterTenantQueryRule(col string) privacy.QueryRule {
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		orgID := v.OrganizationID()
		if orgID == "" {
			return denyDecision(ctx, "tenant viewer missing organization_id")
		}
		f, ok := extractFilter(q)
		if !ok {
			return privacy.Denyf("policy: query %T does not expose entql Filter", q)
		}
		f.Where(entql.FieldEQ(col, orgID))
		return privacy.Allow
	})
}

// EnforceTenantMutationRule enforces organization scoping across all write ops:
//   - OpCreate: verifies the mutation's org field (or ID for singletons) equals
//     viewer.OrganizationID() and is non-empty (unless IsOrgTransfer).
//   - OpUpdate/OpUpdateOne/OpDelete/OpDeleteOne: rejects reassigning/clearing
//     the org field (unless singleton or IsOrgTransfer) and injects
//     entql.FieldEQ(col, viewer.OrganizationID()) onto the mutation filter.
func EnforceTenantMutationRule(col string, isSingleton bool) privacy.MutationRule {
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		orgID := v.OrganizationID()
		if orgID == "" {
			return denyDecision(ctx, "tenant viewer missing organization_id")
		}
		isTransfer := tenantctx.IsOrgTransfer(ctx)
		op := m.Op()
		switch {
		case op.Is(ent.OpCreate):
			got, exists := readMutationTenantID(m, col, isSingleton)
			if !exists || strings.TrimSpace(got) == "" {
				return privacy.Denyf("policy: %s create requires non-empty %s", m.Type(), col)
			}
			if !isTransfer && got != orgID {
				return privacy.Denyf("policy: %s create organization mismatch", m.Type())
			}
			return privacy.Allow

		case op.Is(ent.OpUpdate | ent.OpUpdateOne | ent.OpDelete | ent.OpDeleteOne):
			if op.Is(ent.OpUpdate|ent.OpUpdateOne) && !isSingleton && !isTransfer {
				if _, set := m.Field(col); set || m.FieldCleared(col) {
					return privacy.Denyf("policy: %s cannot reassign or clear %s", m.Type(), col)
				}
			}
			if !isTransfer {
				f, ok := extractFilter(m)
				if !ok {
					return privacy.Denyf("policy: mutation %T does not expose entql Filter", m)
				}
				f.Where(entql.FieldEQ(col, orgID))
			}
			return privacy.Allow

		default:
			return privacy.Denyf("policy: unsupported mutation op %s on %s", op, m.Type())
		}
	})
}

// FilterOwnerOnlyQueryRule enforces both organization and per-user owner
// filtering on CASA Tier 2 private schemas (session viewer required).
func FilterOwnerOnlyQueryRule(orgCol, ownerCol string) privacy.QueryRule {
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		orgID := v.OrganizationID()
		userID := v.UserID()
		if orgID == "" || userID == "" {
			return denyDecision(ctx, "session viewer missing organization_id or user_id")
		}
		f, ok := extractFilter(q)
		if !ok {
			return privacy.Denyf("policy: query %T does not expose entql Filter", q)
		}
		f.Where(entql.And(
			entql.FieldEQ(orgCol, orgID),
			entql.FieldEQ(ownerCol, userID),
		))
		return privacy.Allow
	})
}

// EnforceOwnerOnlyMutationRule enforces both organization and per-user owner
// isolation on mutations for CASA Tier 2 private schemas (session required).
func EnforceOwnerOnlyMutationRule(orgCol, ownerCol string) privacy.MutationRule {
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		orgID := v.OrganizationID()
		userID := v.UserID()
		if orgID == "" || userID == "" {
			return denyDecision(ctx, "session viewer missing organization_id or user_id")
		}
		op := m.Op()
		switch {
		case op.Is(ent.OpCreate):
			gotOrg, okOrg := readMutationStringField(m, orgCol)
			if !okOrg || strings.TrimSpace(gotOrg) == "" || gotOrg != orgID {
				return privacy.Denyf("policy: %s create organization mismatch", m.Type())
			}
			gotOwner, okOwner := readMutationStringField(m, ownerCol)
			if !okOwner || strings.TrimSpace(gotOwner) == "" || gotOwner != userID {
				return privacy.Denyf("policy: %s create owner mismatch", m.Type())
			}
			return privacy.Allow

		case op.Is(ent.OpUpdate | ent.OpUpdateOne | ent.OpDelete | ent.OpDeleteOne):
			if op.Is(ent.OpUpdate | ent.OpUpdateOne) {
				if _, set := m.Field(orgCol); set || m.FieldCleared(orgCol) {
					return privacy.Denyf("policy: %s cannot reassign or clear %s", m.Type(), orgCol)
				}
				if _, set := m.Field(ownerCol); set || m.FieldCleared(ownerCol) {
					return privacy.Denyf("policy: %s cannot reassign or clear %s", m.Type(), ownerCol)
				}
			}
			f, ok := extractFilter(m)
			if !ok {
				return privacy.Denyf("policy: mutation %T does not expose entql Filter", m)
			}
			f.Where(entql.And(
				entql.FieldEQ(orgCol, orgID),
				entql.FieldEQ(ownerCol, userID),
			))
			return privacy.Allow

		default:
			return privacy.Denyf("policy: unsupported mutation op %s on %s", op, m.Type())
		}
	})
}

// FilterOwnerViaEdgeQueryRule enforces both organization scoping and per-user
// owner scoping via a required parent edge (e.g. VoiceAudioRun -> note ->
// VoiceNote.ownerUserId) for CASA Tier 2 private child schemas (session viewer
// required, zero extra DB round-trips).
func FilterOwnerViaEdgeQueryRule(orgCol, edgeName, parentOwnerCol string) privacy.QueryRule {
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		orgID := v.OrganizationID()
		userID := v.UserID()
		if orgID == "" || userID == "" {
			return denyDecision(ctx, "session viewer missing organization_id or user_id")
		}
		f, ok := extractFilter(q)
		if !ok {
			return privacy.Denyf("policy: query %T does not expose entql Filter", q)
		}
		f.Where(entql.And(
			entql.FieldEQ(orgCol, orgID),
			entql.HasEdgeWith(edgeName, entql.And(
				entql.FieldEQ(orgCol, orgID),
				entql.FieldEQ(parentOwnerCol, userID),
			)),
		))
		return privacy.Allow
	})
}

// EnforceOwnerViaEdgeMutationRule enforces organization scoping and per-user
// parent-edge owner isolation on mutations for CASA Tier 2 private child
// schemas (session required):
//   - OpCreate: requires IsSession() and verifies orgCol == viewer.OrganizationID().
//   - OpUpdate/OpUpdateOne/OpDelete/OpDeleteOne: rejects reassigning/clearing
//     orgCol or mutating the parent edge, and injects orgCol == orgID AND
//     HasEdgeWith(edgeName, orgCol == orgID && parentOwnerCol == userID).
func EnforceOwnerViaEdgeMutationRule(orgCol, edgeName, parentOwnerCol string) privacy.MutationRule {
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		orgID := v.OrganizationID()
		userID := v.UserID()
		if orgID == "" || userID == "" {
			return denyDecision(ctx, "session viewer missing organization_id or user_id")
		}
		op := m.Op()
		switch {
		case op.Is(ent.OpCreate):
			gotOrg, okOrg := readMutationStringField(m, orgCol)
			if !okOrg || strings.TrimSpace(gotOrg) == "" || gotOrg != orgID {
				return privacy.Denyf("policy: %s create organization mismatch", m.Type())
			}
			return privacy.Allow

		case op.Is(ent.OpUpdate | ent.OpUpdateOne | ent.OpDelete | ent.OpDeleteOne):
			if op.Is(ent.OpUpdate | ent.OpUpdateOne) {
				if _, set := m.Field(orgCol); set || m.FieldCleared(orgCol) {
					return privacy.Denyf("policy: %s cannot reassign or clear %s", m.Type(), orgCol)
				}
				if m.EdgeCleared(edgeName) || len(m.AddedIDs(edgeName)) > 0 || len(m.RemovedIDs(edgeName)) > 0 {
					return privacy.Denyf("policy: %s cannot reassign or clear edge %s", m.Type(), edgeName)
				}
			}
			f, ok := extractFilter(m)
			if !ok {
				return privacy.Denyf("policy: mutation %T does not expose entql Filter", m)
			}
			f.Where(entql.And(
				entql.FieldEQ(orgCol, orgID),
				entql.HasEdgeWith(edgeName, entql.And(
					entql.FieldEQ(orgCol, orgID),
					entql.FieldEQ(parentOwnerCol, userID),
				)),
			))
			return privacy.Allow

		default:
			return privacy.Denyf("policy: unsupported mutation op %s on %s", op, m.Type())
		}
	})
}

// FilterUserScopedQueryRule scopes per-user global schemas (without an
// organization column) to the signed-in human session's UserID.
func FilterUserScopedQueryRule(userCol string) privacy.QueryRule {
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		userID := v.UserID()
		if userID == "" {
			return denyDecision(ctx, "session viewer missing user_id")
		}
		f, ok := extractFilter(q)
		if !ok {
			return privacy.Denyf("policy: query %T does not expose entql Filter", q)
		}
		f.Where(entql.FieldEQ(userCol, userID))
		return privacy.Allow
	})
}

// EnforceUserScopedMutationRule enforces per-user scoping on mutations for
// user-scoped global tables.
func EnforceUserScopedMutationRule(userCol string, isSingleton, allowCreate bool) privacy.MutationRule {
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsSession() {
			return denyDecision(ctx, "human session viewer required")
		}
		userID := v.UserID()
		if userID == "" {
			return denyDecision(ctx, "session viewer missing user_id")
		}
		op := m.Op()
		switch {
		case op.Is(ent.OpCreate):
			if !allowCreate {
				return privacy.Denyf("policy: %s create requires system viewer", m.Type())
			}
			got, exists := readMutationTenantID(m, userCol, isSingleton)
			if !exists || strings.TrimSpace(got) == "" || got != userID {
				return privacy.Denyf("policy: %s create user mismatch", m.Type())
			}
			return privacy.Allow

		case op.Is(ent.OpUpdate | ent.OpUpdateOne | ent.OpDelete | ent.OpDeleteOne):
			if op.Is(ent.OpUpdate|ent.OpUpdateOne) && !isSingleton {
				if _, set := m.Field(userCol); set || m.FieldCleared(userCol) {
					return privacy.Denyf("policy: %s cannot reassign or clear %s", m.Type(), userCol)
				}
			}
			f, ok := extractFilter(m)
			if !ok {
				return privacy.Denyf("policy: mutation %T does not expose entql Filter", m)
			}
			f.Where(entql.FieldEQ(userCol, userID))
			return privacy.Allow

		default:
			return privacy.Denyf("policy: unsupported mutation op %s on %s", op, m.Type())
		}
	})
}

// AllowAuthenticatedTenantRule admits any valid TenantViewer carrying a
// non-empty OrganizationID or UserID (used on shared/join/identity read tables
// where authorization is enforced at the parent domain entity).
func AllowAuthenticatedTenantRule() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if ok && v.IsTenant() && (v.OrganizationID() != "" || v.UserID() != "") {
			return privacy.Allow
		}
		return privacy.Skip
	})
}

// TenantOption customizes TenantPolicy construction.
type TenantOption func(*tenantConfig)

type tenantConfig struct {
	column            string
	singleton         bool
	immutableUpdate   bool
	auditRetention    bool
	sessionOnly       bool
	humanOnlyApproval bool
}

// WithColumn overrides the tenant SQL storage key (defaults to "organizationId").
func WithColumn(col string) TenantOption {
	return func(c *tenantConfig) {
		if col != "" {
			c.column = col
		}
	}
}

// WithSingleton marks the schema as a 1:1 per-organization singleton whose
// primary key ID stores the organization ID.
func WithSingleton() TenantOption {
	return func(c *tenantConfig) { c.singleton = true }
}

// WithImmutableUpdate rejects OpUpdate|OpUpdateOne unconditionally (even for
// SystemViewer).
func WithImmutableUpdate() TenantOption {
	return func(c *tenantConfig) { c.immutableUpdate = true }
}

// WithAuditRetention rejects OpDelete|OpDeleteOne unless
// tenantctx.IsAuditRetention(ctx) is active (even for SystemViewer).
func WithAuditRetention() TenantOption {
	return func(c *tenantConfig) { c.auditRetention = true }
}

// WithSessionOnly rejects non-session TenantViewers (API keys, webhooks, etc.).
func WithSessionOnly() TenantOption {
	return func(c *tenantConfig) { c.sessionOnly = true }
}

// WithHumanOnlyApproval enforces human-session-only approval decisions.
func WithHumanOnlyApproval() TenantOption {
	return func(c *tenantConfig) { c.humanOnlyApproval = true }
}

// TenantPolicy builds a fail-closed privacy policy for an organization-scoped
// platform schema. Every query and mutation policy ends with
// privacy.AlwaysDenyRule().
func TenantPolicy(opts ...TenantOption) ent.Policy {
	cfg := tenantConfig{column: "organizationId"}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	qRules := privacy.QueryPolicy{
		DenyIfNoViewer(),
		AllowIfSystemViewer(),
	}
	if cfg.sessionOnly {
		qRules = append(qRules, RequireSessionRule())
	}
	qRules = append(qRules,
		FilterTenantQueryRule(cfg.column),
		privacy.AlwaysDenyRule(),
	)

	var mRules privacy.MutationPolicy
	if cfg.immutableUpdate {
		mRules = append(mRules, DenyImmutableUpdateRule())
	}
	if cfg.auditRetention {
		mRules = append(mRules, DenyAuditLogDeleteRule())
	}
	mRules = append(mRules,
		DenyIfNoViewer(),
		AllowIfSystemViewer(),
	)
	if cfg.sessionOnly {
		mRules = append(mRules, RequireSessionRule())
	}
	if cfg.humanOnlyApproval {
		mRules = append(mRules, HumanOnlyApprovalMutationRule())
	}
	mRules = append(mRules,
		EnforceTenantMutationRule(cfg.column, cfg.singleton),
		privacy.AlwaysDenyRule(),
	)

	return privacy.Policy{
		Query:    qRules,
		Mutation: mRules,
	}
}

// TenantSingletonPolicy builds a fail-closed policy for a 1:1 per-organization
// singleton table whose primary key holds the organization ID (StorageKey
// "organizationId" or "id").
func TenantSingletonPolicy(idCol string) ent.Policy {
	return TenantPolicy(WithColumn(idCol), WithSingleton())
}

// ApikeyPolicy builds a fail-closed policy for Apikey (org ID in "referenceId").
func ApikeyPolicy() ent.Policy {
	return TenantPolicy(WithColumn("referenceId"))
}

// ImmutableTenantPolicy builds a fail-closed tenant policy that also forbids
// updates unconditionally (mirroring PostgreSQL BEFORE UPDATE triggers).
func ImmutableTenantPolicy() ent.Policy {
	return TenantPolicy(WithImmutableUpdate())
}

// AuditLogPolicy builds a fail-closed policy for AuditLog: immutable updates
// rejected unconditionally, deletes rejected unless IsAuditRetention(ctx), and
// full tenant scoping on organizationId.
func AuditLogPolicy() ent.Policy {
	return TenantPolicy(WithImmutableUpdate(), WithAuditRetention())
}

// ApprovalPolicy builds a fail-closed tenant policy for Approval that also
// requires a human session for APPROVED/REJECTED decisions.
func ApprovalPolicy() ent.Policy {
	return TenantPolicy(WithHumanOnlyApproval())
}

// SessionOnlyTenantPolicy builds a fail-closed policy for CASA Tier 2 private
// child schemas that scope by organizationId and reject API keys.
func SessionOnlyTenantPolicy(orgCol string) ent.Policy {
	return TenantPolicy(WithColumn(orgCol), WithSessionOnly())
}

// OwnerOnlyPolicy builds a fail-closed privacy policy for CASA Tier 2 per-user
// private schemas (VoiceNote, VoiceTranscriptRevision, VoiceCommand,
// VoiceMemberSettings, DocSync*, AssistantThread):
//   - Refuses missing viewers (fail closed)
//   - Allows audited SystemViewer
//   - Refuses non-session TenantViewers (API keys, webhooks, support, service)
//   - Filters and enforces BOTH orgCol AND ownerCol
//   - Ends with privacy.AlwaysDenyRule()
func OwnerOnlyPolicy(orgCol, ownerCol string) ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			FilterOwnerOnlyQueryRule(orgCol, ownerCol),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			EnforceOwnerOnlyMutationRule(orgCol, ownerCol),
			privacy.AlwaysDenyRule(),
		},
	}
}

// OwnerViaEdgePolicy builds a fail-closed privacy policy for CASA Tier 2
// per-user private child schemas whose owner lives on a required parent edge
// (such as VoiceAudioRun -> note -> VoiceNote.ownerUserId):
//   - Refuses missing viewers (fail closed)
//   - Allows audited SystemViewer
//   - Refuses non-session TenantViewers (API keys, webhooks, support, service)
//   - Scopes query/update/delete by orgCol AND HasEdgeWith(edgeName, orgCol && parentOwnerCol)
//   - Enforces IsSession() + orgCol match on create
//   - Ends with privacy.AlwaysDenyRule()
func OwnerViaEdgePolicy(orgCol, edgeName, parentOwnerCol string) ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			FilterOwnerViaEdgeQueryRule(orgCol, edgeName, parentOwnerCol),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			EnforceOwnerViaEdgeMutationRule(orgCol, edgeName, parentOwnerCol),
			privacy.AlwaysDenyRule(),
		},
	}
}

// UserScopedPolicy builds a fail-closed privacy policy for per-user global
// schemas without an organization column (Session, UserPreference,
// AccountDeletionRequest, PlatformFounderHubDevice*, etc.).
func UserScopedPolicy(userCol string, isSingleton bool) ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			FilterUserScopedQueryRule(userCol),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			EnforceUserScopedMutationRule(userCol, isSingleton, true),
			privacy.AlwaysDenyRule(),
		},
	}
}

// UserIdentityPolicy builds a fail-closed privacy policy for the User table:
//   - Queries: allowed for audited SystemViewer or any authenticated TenantViewer
//     (required for teammate profile lookups inside workspace endpoints).
//   - Mutations: allowed for audited SystemViewer, or a signed-in human session
//     mutating ONLY their own User row (id == viewer.UserID()).
func UserIdentityPolicy() ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			AllowAuthenticatedTenantRule(),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSessionRule(),
			EnforceUserScopedMutationRule("id", true, false),
			privacy.AlwaysDenyRule(),
		},
	}
}

// AuthenticatedGlobalPolicy builds a fail-closed privacy policy for global,
// join, or infrastructure schemas lacking an organization column (such as
// AuditOutbox, AuditDrainDelivery, PermissionGroupMember, GitHubInstallation,
// ScreenshotCache, ReleaseAutomationExecutor, and OAuth metadata tables):
// missing viewers are denied; valid SystemViewers and authenticated
// TenantViewers are admitted.
func AuthenticatedGlobalPolicy() ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			AllowAuthenticatedTenantRule(),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			AllowAuthenticatedTenantRule(),
			privacy.AlwaysDenyRule(),
		},
	}
}

// SystemOnlyPolicy builds a fail-closed privacy policy that permits ONLY
// audited SystemViewers (with a non-empty Reason). Used for sensitive global
// cryptographic material such as PlatformOAuthJWK.
func SystemOnlyPolicy() ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			privacy.AlwaysDenyRule(),
		},
	}
}

func readMutationTenantID(m ent.Mutation, col string, isSingleton bool) (string, bool) {
	if isSingleton {
		if getter, ok := m.(stringIDGetter); ok {
			if id, exists := getter.ID(); exists {
				return id, true
			}
		}
	}
	return readMutationStringField(m, col)
}

func readMutationStringField(m ent.Mutation, col string) (string, bool) {
	v, ok := m.Field(col)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func stringValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case interface{ String() string }:
		return x.String()
	default:
		return ""
	}
}
