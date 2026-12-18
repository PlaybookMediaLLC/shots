package hooks

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/oauthauthorization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type integrationTarget struct{ mutation *ent.IntegrationMutation }

// ExecIntegrationUpdate scopes a write to one integration without Ent's
// UpdateOne readback. Bind the audit ID to this exact mutation and predicate.
func ExecIntegrationUpdate(ctx context.Context, update *ent.IntegrationUpdate, org, id string) error {
	ctx = context.WithValue(ctx, integrationTarget{update.Mutation()}, id)
	n, err := update.Where(integration.OrganizationID(org), integration.ID(id)).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("update integration: %w", &ent.NotFoundError{})
	}
	return nil
}

// SecurityAuditEvent captures secret-free structured security telemetry for
// sensitive social mutations (Integration, OAuthApp, OAuthAuthorization).
type SecurityAuditEvent struct {
	Timestamp     time.Time
	Domain        string
	Entity        string
	Action        string
	Operation     string
	EntityID      string
	SocialOrgID   string
	ActorKind     string
	UserID        string
	RequestID     string
	ChangedFields []string
	InTx          bool
}

// SecurityAuditSink receives structured SecurityAuditEvent records after a
// sensitive social mutation succeeds (and after commit when running inside a tx).
type SecurityAuditSink func(ctx context.Context, event SecurityAuditEvent)

type auditConfig struct {
	logger *slog.Logger
	clock  func() time.Time
	sink   SecurityAuditSink
}

// AuditOption configures SecurityAuditHook.
type AuditOption func(*auditConfig)

// WithAuditLogger overrides the slog.Logger used to emit security audit events.
func WithAuditLogger(l *slog.Logger) AuditOption {
	return func(c *auditConfig) { c.logger = l }
}

// WithAuditClock overrides the clock used for SecurityAuditEvent.Timestamp.
func WithAuditClock(fn func() time.Time) AuditOption {
	return func(c *auditConfig) { c.clock = fn }
}

// WithSecurityAuditSink registers a callback invoked for every security audit event.
func WithSecurityAuditSink(sink SecurityAuditSink) AuditOption {
	return func(c *auditConfig) { c.sink = sink }
}

// auditedEntities defines the sensitive social entities monitored by SecurityAuditHook.
var auditedEntities = map[string]struct{}{
	ent.TypeIntegration:        {},
	ent.TypeOAuthApp:           {},
	ent.TypeOAuthAuthorization: {},
}

// SecurityAuditHook emits structured security audit events for sensitive social
// mutations (Integration connect/disconnect/token-refresh/disable/enable/delete,
// OAuthApp, and OAuthAuthorization) logging entity, action, op, org, actor,
// requestID, and sanitized field names with ZERO credential or secret leakage.
//
// Inside a transaction, emission is deferred via tx.OnCommit so rolled-back
// transactions never emit phantom audit events. Honors tenantctx.IsSkipAuditHook(ctx).
func SecurityAuditHook(opts ...AuditOption) ent.Hook {
	cfg := auditConfig{
		clock: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if _, audited := auditedEntities[m.Type()]; !audited {
				return next.Mutate(ctx, m)
			}
			if tenantctx.IsSkipAuditHook(ctx) {
				return next.Mutate(ctx, m)
			}

			// Snapshot safe metadata before execution (mutation fields may be
			// transformed or cleared only before next.Mutate).
			event := buildSecurityAuditEvent(ctx, m, cfg.clock)

			val, err := next.Mutate(ctx, m)
			if err != nil {
				return nil, err
			}

			if mutation, ok := m.(*ent.IntegrationMutation); ok {
				if id, scoped := ctx.Value(integrationTarget{mutation}).(string); scoped {
					if val == 0 {
						return val, nil
					}
					event.EntityID = id
				}
			}
			if event.EntityID == "" {
				event.EntityID = extractEntityIDFromValue(val)
			}

			emit := func(emitCtx context.Context) error {
				emitSecurityAuditEvent(emitCtx, cfg, event)
				return nil
			}

			if tp, ok := m.(txProvider); ok {
				if tx, txErr := tp.Tx(); txErr == nil && tx != nil {
					RegisterAfterCommit(tx, emit)
					return val, nil
				}
			}

			_ = emit(ctx)
			return val, nil
		})
	}
}

func buildSecurityAuditEvent(ctx context.Context, m ent.Mutation, clock func() time.Time) SecurityAuditEvent {
	now := clock
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	viewer, hasViewer := tenantctx.FromContext(ctx)
	var actorKind, userID, requestID string
	if hasViewer {
		requestID = viewer.RequestID()
		if viewer.IsTenant() {
			actorKind = viewer.ActorKind()
			userID = viewer.UserID()
		} else if viewer.IsSystem() {
			actorKind = "system"
		}
	}

	entityID := ""
	if idm, ok := m.(interface{ ID() (string, bool) }); ok {
		if id, exists := idm.ID(); exists {
			entityID = id
		}
	}

	return SecurityAuditEvent{
		Timestamp:     now().UTC(),
		Domain:        "social",
		Entity:        m.Type(),
		Action:        classifySecurityAuditAction(m),
		Operation:     m.Op().String(),
		EntityID:      entityID,
		SocialOrgID:   extractSafeSocialOrgID(m, viewer, hasViewer),
		ActorKind:     actorKind,
		UserID:        userID,
		RequestID:     requestID,
		ChangedFields: SafeMutationFields(m),
		InTx:          isMutationInTx(m),
	}
}

func classifySecurityAuditAction(m ent.Mutation) string {
	op := m.Op()
	switch m.Type() {
	case ent.TypeIntegration:
		switch {
		case op.Is(ent.OpCreate):
			return "integration.connect"
		case op.Is(ent.OpDelete | ent.OpDeleteOne):
			return "integration.delete"
		default:
			if _, ok := m.Field(integration.FieldDeletedAt); ok {
				return "integration.disconnect"
			}
			if raw, ok := m.Field(integration.FieldDisabled); ok {
				if disabled, isBool := raw.(bool); isBool {
					if disabled {
						return "integration.disable"
					}
					return "integration.enable"
				}
			}
			if raw, ok := m.Field(integration.FieldRefreshNeeded); ok {
				if refreshNeeded, isBool := raw.(bool); isBool && refreshNeeded {
					return "integration.disconnect"
				}
			}
			if _, ok := m.Field(integration.FieldToken); ok {
				return "integration.token_refresh"
			}
			if _, ok := m.Field(integration.FieldRefreshToken); ok {
				return "integration.token_refresh"
			}
			if _, ok := m.Field(integration.FieldTokenExpiration); ok {
				return "integration.token_refresh"
			}
			return "integration.update"
		}

	case ent.TypeOAuthApp:
		switch {
		case op.Is(ent.OpCreate):
			return "oauth_app.create"
		case op.Is(ent.OpDelete | ent.OpDeleteOne):
			return "oauth_app.delete"
		default:
			if _, ok := m.Field("deletedAt"); ok {
				return "oauth_app.delete"
			}
			return "oauth_app.update"
		}

	case ent.TypeOAuthAuthorization:
		switch {
		case op.Is(ent.OpCreate):
			return "oauth_authorization.create"
		case op.Is(ent.OpDelete | ent.OpDeleteOne):
			return "oauth_authorization.delete"
		default:
			if _, ok := m.Field(oauthauthorization.FieldRevokedAt); ok {
				return "oauth_authorization.revoke"
			}
			return "oauth_authorization.update"
		}

	default:
		return m.Type() + "." + op.String()
	}
}

func extractEntityIDFromValue(v ent.Value) string {
	switch e := v.(type) {
	case *ent.Integration:
		if e != nil {
			return e.ID
		}
	case *ent.OAuthApp:
		if e != nil {
			return e.ID
		}
	case *ent.OAuthAuthorization:
		if e != nil {
			return e.ID
		}
	}
	return ""
}

func emitSecurityAuditEvent(ctx context.Context, cfg auditConfig, event SecurityAuditEvent) {
	logger := cfg.logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		"domain", event.Domain,
		"entity", event.Entity,
		"action", event.Action,
		"op", event.Operation,
		"in_tx", event.InTx,
		"changed_fields", event.ChangedFields,
	}
	if event.EntityID != "" {
		attrs = append(attrs, "entity_id", event.EntityID)
	}
	if event.SocialOrgID != "" {
		attrs = append(attrs, "social_org_id", event.SocialOrgID)
	}
	if event.ActorKind != "" {
		attrs = append(attrs, "actor_kind", event.ActorKind)
	}
	if event.UserID != "" {
		attrs = append(attrs, "user_id", event.UserID)
	}
	if event.RequestID != "" {
		attrs = append(attrs, "request_id", event.RequestID)
	}
	logger.InfoContext(ctx, "social security audit", attrs...)

	if cfg.sink != nil {
		cfg.sink(ctx, event)
	}
}
