// Package policy defines fail-closed Ent privacy rules for all 41 social Ent
// schemas, backed solely by server/internal/tenantctx and EntQL filter
// injection.
//
// Zero import cycles & ADR-0002 separation: this package imports only
// entgo.io/ent, entgo.io/ent/privacy, entgo.io/ent/entql, and
// server/internal/tenantctx. It never imports internal/social/ent,
// services/ent, or internal/product, and never performs DB queries during
// privacy evaluation.
//
// Critical tenancy invariant (social_tenant_binding): social tables scope by
// Viewer.SocialOrganizationID() (goOrganizationId), NEVER by platform
// OrganizationID. A TenantViewer with an empty SocialOrganizationID fails
// closed even when its platform OrganizationID is populated.
package policy

import (
	"context"
	"reflect"
	"strings"
	"sync"

	"entgo.io/ent"
	"entgo.io/ent/entql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	// FieldOrganizationID is the Prisma StorageKey for organization_id columns.
	FieldOrganizationID = "organizationId"
	// FieldOrgID is the Prisma StorageKey for org_id columns (Tags, UsedCodes, Customer).
	FieldOrgID = "orgId"
	// FieldID is the primary key column on Organization.
	FieldID = "id"
	// FieldBuyerOrganizationID is the Prisma StorageKey on MessagesGroup.
	FieldBuyerOrganizationID = "buyerOrganizationId"
)

// EdgeScope names an edge on a child/join schema and the social organization
// field StorageKey on the target parent schema (e.g. Edge: "integration",
// Field: "organizationId").
type EdgeScope struct {
	Edge  string
	Field string
}

// Filter is the minimal EntQL filter interface satisfied by every generated
// *ent.<Entity>Filter type.
type Filter interface {
	Where(entql.P)
}

type filterProvider interface {
	Filter() Filter
}

type idMutation interface {
	ID() (string, bool)
}

var filterMethodIndexCache sync.Map // map[reflect.Type]int (-1 when absent)

// extractFilter resolves the EntQL Filter from any generated *ent.<Entity>Query
// or *ent.<Entity>Mutation without importing internal/social/ent.
func extractFilter(target any) (Filter, error) {
	if target == nil {
		return nil, privacy.Denyf("social/privacy: nil query or mutation target")
	}
	if f, ok := target.(Filter); ok {
		return f, nil
	}
	if fp, ok := target.(filterProvider); ok {
		if f := fp.Filter(); f != nil {
			return f, nil
		}
		return nil, privacy.Denyf("social/privacy: nil filter returned by %T", target)
	}

	rv := reflect.ValueOf(target)
	rt := rv.Type()
	idx := -1
	if cached, ok := filterMethodIndexCache.Load(rt); ok {
		idx = cached.(int)
	} else {
		if m, exists := rt.MethodByName("Filter"); exists &&
			m.Type.NumIn() == 1 && m.Type.NumOut() == 1 {
			idx = m.Index
		}
		filterMethodIndexCache.Store(rt, idx)
	}
	if idx < 0 {
		return nil, privacy.Denyf("social/privacy: target %T does not expose Filter()", target)
	}
	res := rv.Method(idx).Call(nil)
	if len(res) != 1 || res[0].IsNil() {
		return nil, privacy.Denyf("social/privacy: target %T returned nil Filter()", target)
	}
	f, ok := res[0].Interface().(Filter)
	if !ok {
		return nil, privacy.Denyf("social/privacy: filter %T does not implement Where(entql.P)", res[0].Interface())
	}
	return f, nil
}

// readMutationOrgField reads the social organization identifier from m using
// its Prisma StorageKey (or ID() when fieldKey == "id").
func readMutationOrgField(m ent.Mutation, fieldKey string) (string, bool) {
	if fieldKey == FieldID {
		if idm, ok := m.(idMutation); ok {
			if id, exists := idm.ID(); exists {
				return id, true
			}
		}
	}
	raw, exists := m.Field(fieldKey)
	if !exists {
		return "", false
	}
	switch v := raw.(type) {
	case string:
		return v, true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

// DenyIfNoViewer fails closed when ctx carries no valid Viewer (including a
// SystemViewer constructed with an empty Reason, which tenantctx normalizes to
// zero).
func DenyIfNoViewer() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || v.IsZero() {
			return privacy.Denyf("social/privacy: missing viewer in context")
		}
		return privacy.Skip
	})
}

// AllowIfSystemViewer allows operations for an audited SystemViewer carrying a
// non-empty Reason. Non-system viewers skip to subsequent tenant rules.
func AllowIfSystemViewer() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if ok && v.IsSystem() {
			return privacy.Allow
		}
		return privacy.Skip
	})
}

// RequireSocialOrgViewer fails closed when a TenantViewer has an empty
// SocialOrganizationID (even if its platform OrganizationID is populated).
func RequireSocialOrgViewer() privacy.QueryMutationRule {
	return privacy.ContextQueryMutationRule(func(ctx context.Context) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		if strings.TrimSpace(v.SocialOrganizationID()) == "" {
			return privacy.Denyf("social/privacy: tenant viewer missing social_organization_id")
		}
		return privacy.Skip
	})
}

// queryRuleFunc adapts a function to privacy.QueryRule without importing
// internal/social/ent/privacy.
type queryRuleFunc func(context.Context, ent.Query) error

func (f queryRuleFunc) EvalQuery(ctx context.Context, q ent.Query) error {
	return f(ctx, q)
}

// FilterTenantQueryRule injects an EntQL equality predicate on fieldKey for
// TenantViewer queries and allows the scoped query. Non-tenant viewers or empty
// SocialOrganizationID values skip (hitting AlwaysDenyRule).
func FilterTenantQueryRule(fieldKey string) privacy.QueryRule {
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		socialOrgID := strings.TrimSpace(v.SocialOrganizationID())
		if socialOrgID == "" {
			return privacy.Denyf("social/privacy: tenant viewer missing social_organization_id")
		}
		f, err := extractFilter(q)
		if err != nil {
			return err
		}
		f.Where(entql.FieldEQ(fieldKey, socialOrgID))
		return privacy.Allow
	})
}

// EnforceTenantMutationRule enforces social organization isolation on all
// mutations (Create, Update, UpdateOne, Delete, DeleteOne) for a TenantViewer:
//   - OpCreate: requires fieldKey to be present, non-empty, and equal to
//     Viewer.SocialOrganizationID().
//   - OpUpdate / OpUpdateOne: denies clearing fieldKey or reassigning it to
//     another organization (unless tenantctx.IsOrgTransfer(ctx) is set), and
//     injects EntQL predicate fieldKey == Viewer.SocialOrganizationID().
//   - OpDelete / OpDeleteOne: injects EntQL predicate fieldKey ==
//     Viewer.SocialOrganizationID().
func EnforceTenantMutationRule(fieldKey string) privacy.MutationRule {
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		socialOrgID := strings.TrimSpace(v.SocialOrganizationID())
		if socialOrgID == "" {
			return privacy.Denyf("social/privacy: tenant viewer missing social_organization_id")
		}

		op := m.Op()
		switch {
		case op.Is(ent.OpCreate):
			val, exists := readMutationOrgField(m, fieldKey)
			if !exists || strings.TrimSpace(val) == "" {
				return privacy.Denyf("social/privacy: %s create missing %s", m.Type(), fieldKey)
			}
			if val != socialOrgID {
				return privacy.Denyf("social/privacy: %s create %s does not match viewer social_organization_id", m.Type(), fieldKey)
			}
			return privacy.Allow

		case op.Is(ent.OpUpdate | ent.OpUpdateOne):
			transfer := tenantctx.IsOrgTransfer(ctx)
			if m.FieldCleared(fieldKey) && !transfer {
				return privacy.Denyf("social/privacy: cannot clear %s.%s", m.Type(), fieldKey)
			}
			if val, exists := readMutationOrgField(m, fieldKey); exists {
				if strings.TrimSpace(val) == "" {
					return privacy.Denyf("social/privacy: blank %s.%s", m.Type(), fieldKey)
				}
				if val != socialOrgID && !transfer {
					return privacy.Denyf("social/privacy: cross-org update forbidden on %s.%s", m.Type(), fieldKey)
				}
			}
			f, err := extractFilter(m)
			if err != nil {
				return err
			}
			f.Where(entql.FieldEQ(fieldKey, socialOrgID))
			return privacy.Allow

		case op.Is(ent.OpDelete | ent.OpDeleteOne):
			f, err := extractFilter(m)
			if err != nil {
				return err
			}
			f.Where(entql.FieldEQ(fieldKey, socialOrgID))
			return privacy.Allow

		default:
			return privacy.Skip
		}
	})
}

func parentEdgesPredicate(scopes []EdgeScope, socialOrgID string) entql.P {
	preds := make([]entql.P, 0, len(scopes))
	for _, s := range scopes {
		preds = append(preds, entql.HasEdgeWith(s.Edge, entql.FieldEQ(s.Field, socialOrgID)))
	}
	if len(preds) == 1 {
		return preds[0]
	}
	return entql.And(preds[0], preds[1], preds[2:]...)
}

// FilterParentEdgesQueryRule scopes child/join entity queries to rows whose
// parent edge(s) match Viewer.SocialOrganizationID() using EntQL HasEdgeWith
// (evaluated in the same SQL statement with zero extra DB round-trips).
func FilterParentEdgesQueryRule(scopes ...EdgeScope) privacy.QueryRule {
	cloned := append([]EdgeScope(nil), scopes...)
	return queryRuleFunc(func(ctx context.Context, q ent.Query) error {
		if len(cloned) == 0 {
			return privacy.Denyf("social/privacy: parent edge rule requires at least one edge scope")
		}
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		socialOrgID := strings.TrimSpace(v.SocialOrganizationID())
		if socialOrgID == "" {
			return privacy.Denyf("social/privacy: tenant viewer missing social_organization_id")
		}
		f, err := extractFilter(q)
		if err != nil {
			return err
		}
		f.Where(parentEdgesPredicate(cloned, socialOrgID))
		return privacy.Allow
	})
}

// FilterParentEdgesMutationRule scopes child/join entity updates and deletes to
// rows whose parent edge(s) match Viewer.SocialOrganizationID(). OpCreate fails
// closed for TenantViewer (requires SystemViewer) because child/join tables do
// not carry an inline organization column and privacy rules must not perform
// extra DB round-trips.
func FilterParentEdgesMutationRule(scopes ...EdgeScope) privacy.MutationRule {
	cloned := append([]EdgeScope(nil), scopes...)
	return privacy.MutationRuleFunc(func(ctx context.Context, m ent.Mutation) error {
		if len(cloned) == 0 {
			return privacy.Denyf("social/privacy: parent edge rule requires at least one edge scope")
		}
		v, ok := tenantctx.FromContext(ctx)
		if !ok || !v.IsTenant() {
			return privacy.Skip
		}
		socialOrgID := strings.TrimSpace(v.SocialOrganizationID())
		if socialOrgID == "" {
			return privacy.Denyf("social/privacy: tenant viewer missing social_organization_id")
		}
		if m.Op().Is(ent.OpCreate) {
			return privacy.Denyf("social/privacy: %s create requires system viewer to verify parent ownership", m.Type())
		}
		if !m.Op().Is(ent.OpUpdate | ent.OpUpdateOne | ent.OpDelete | ent.OpDeleteOne) {
			return privacy.Skip
		}
		f, err := extractFilter(m)
		if err != nil {
			return err
		}
		f.Where(parentEdgesPredicate(cloned, socialOrgID))
		return privacy.Allow
	})
}

// OrgFieldPolicy constructs a fail-closed privacy.Policy scoped by fieldKey
// ("organizationId", "orgId", "id", or "buyerOrganizationId").
func OrgFieldPolicy(fieldKey string) ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSocialOrgViewer(),
			FilterTenantQueryRule(fieldKey),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSocialOrgViewer(),
			EnforceTenantMutationRule(fieldKey),
			privacy.AlwaysDenyRule(),
		},
	}
}

// OrgScopedPolicy returns the fail-closed privacy policy for social schemas
// with an organization_id ("organizationId") column (Integration, Plugs,
// Webhooks, ThirdParty, Media, Clipping, Signatures, Comments, Post,
// Notifications, AutoPost, Sets, Errors, UserOrganization, GitHub, Credits,
// Subscription, OAuthApp, OAuthAuthorization).
func OrgScopedPolicy() ent.Policy {
	return OrgFieldPolicy(FieldOrganizationID)
}

// ShortOrgScopedPolicy returns the fail-closed privacy policy for social
// schemas with an org_id ("orgId") column (Tags, UsedCodes, Customer).
func ShortOrgScopedPolicy() ent.Policy {
	return OrgFieldPolicy(FieldOrgID)
}

// OrganizationPolicy returns the fail-closed privacy policy for the social
// Organization schema itself (scoped by id == Viewer.SocialOrganizationID()).
func OrganizationPolicy() ent.Policy {
	return OrgFieldPolicy(FieldID)
}

// BuyerOrgScopedPolicy returns the fail-closed privacy policy for
// MessagesGroup (scoped by buyerOrganizationId == Viewer.SocialOrganizationID()).
func BuyerOrgScopedPolicy() ent.Policy {
	return OrgFieldPolicy(FieldBuyerOrganizationID)
}

// ParentEdgePolicy returns a fail-closed privacy policy for child schemas
// scoped through a single parent edge (ExisingPlugData, ClippingClip,
// OrderItems, OAuthSelfHostedAuthorization, Orders, Messages).
func ParentEdgePolicy(edge, parentField string) ent.Policy {
	return ParentEdgesPolicy(EdgeScope{Edge: edge, Field: parentField})
}

// ParentEdgesPolicy returns a fail-closed privacy policy for join/child schemas
// scoped through one or more parent edges (IntegrationsWebhooks, TagsPosts).
func ParentEdgesPolicy(scopes ...EdgeScope) ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSocialOrgViewer(),
			FilterParentEdgesQueryRule(scopes...),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSocialOrgViewer(),
			FilterParentEdgesMutationRule(scopes...),
			privacy.AlwaysDenyRule(),
		},
	}
}

// UserPolicy returns the fail-closed privacy policy for the social User schema:
//   - Query: allowed for SystemViewer, or for TenantViewer restricted via
//     HasEdgeWith("organizations", organizationId == SocialOrganizationID) so
//     org team/member eager loads work without exposing users outside the org.
//   - Mutation: SystemViewer only (AlwaysDenyRule fallback).
func UserPolicy() ent.Policy {
	return privacy.Policy{
		Query: privacy.QueryPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			RequireSocialOrgViewer(),
			FilterParentEdgesQueryRule(EdgeScope{Edge: "organizations", Field: FieldOrganizationID}),
			privacy.AlwaysDenyRule(),
		},
		Mutation: privacy.MutationPolicy{
			DenyIfNoViewer(),
			AllowIfSystemViewer(),
			privacy.AlwaysDenyRule(),
		},
	}
}

// SystemOnlyPolicy returns a fail-closed privacy policy that permits only an
// audited SystemViewer (with non-empty Reason) and denies all TenantViewers
// and missing viewers (PayoutProblems, ItemUser, SocialMediaAgency, Star,
// Trending, TrendingLog, PopularPosts, Announcement).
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
