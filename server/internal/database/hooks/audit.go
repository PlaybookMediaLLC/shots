package hooks

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

// AuditConfig configures TransactionalAuditHook.
type AuditConfig struct {
	// Entities is the opt-in set of entity type names to audit automatically.
	// AuditLog, AuditOutbox, AuditDrainDelivery, and OutboxEvent are ALWAYS
	// excluded even if listed here to guarantee zero infinite recursion.
	Entities map[string]bool
	// StrictRequireTx fails closed with ErrAuditRequiresTx if an audited
	// mutation runs outside an active database transaction (ADR-0008).
	StrictRequireTx bool
	// ActionPrefix prefixes generated action names (defaults to "ent").
	// Resulting action: "<prefix>.<entity>.<op>".
	ActionPrefix string
}

type clientProvider interface {
	Client() *ent.Client
}

// TransactionalAuditHook is an opt-in mutation hook that records an AuditLog
// entry with a safe, redacted field-change diff inside the mutation's active
// transaction:
//   - NEVER recurses on AuditLog, AuditOutbox, AuditDrainDelivery, or OutboxEvent.
//   - Honors tenantctx.IsSkipAuditHook(ctx) so domain paths using explicit
//     publishing.AppendAudit never double-audit.
//   - Runs inside m.Tx() (failing closed with ErrAuditRequiresTx when
//     StrictRequireTx is true and the mutation is not in a transaction).
//   - Redacts all sensitive fields via IsSensitiveField / RedactValue.
func TransactionalAuditHook(cfg AuditConfig) entgo.Hook {
	allowed := maps.Clone(cfg.Entities)
	prefix := strings.TrimSpace(cfg.ActionPrefix)
	if prefix == "" {
		prefix = "ent"
	}

	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			entity := m.Type()
			if IsAuditExcludedEntity(entity) || tenantctx.IsSkipAuditHook(ctx) {
				return next.Mutate(ctx, m)
			}
			if len(allowed) > 0 && !allowed[entity] {
				return next.Mutate(ctx, m)
			}

			var tx *ent.Tx
			if tp, ok := m.(txProvider); ok {
				if t, err := tp.Tx(); err == nil && t != nil {
					tx = t
				}
			}
			if tx == nil && cfg.StrictRequireTx {
				return nil, fmt.Errorf("%w: %s %s", ErrAuditRequiresTx, entity, m.Op())
			}

			diff := buildRedactedChangeDiff(m)
			orgID := extractSafeOrgID(ctx, m)

			val, err := next.Mutate(ctx, m)
			if err != nil {
				return nil, err
			}

			// Resolve organization ID from returned entity if not already known.
			if orgID == "" {
				orgID = extractSafeOrgID(ctx, m)
			}
			if orgID == "" {
				// Global entities without an organization cannot populate AuditLog.organization_id.
				return val, nil
			}

			var auditClient *ent.AuditLogClient
			if tx != nil {
				auditClient = tx.AuditLog
			} else if cp, ok := m.(clientProvider); ok && cp.Client() != nil {
				auditClient = cp.Client().AuditLog
			}
			if auditClient == nil {
				return val, nil
			}

			entityID := extractEntityID(m, val)
			actorType, actorUserID, actorDisplay, requestID, actorSource := resolveAuditActor(ctx)
			action := prefix + "." + strings.ToLower(entity) + "." + strings.ToLower(m.Op().String())
			metadata := map[string]any{
				"op":            m.Op().String(),
				"changedFields": diff.ChangedFields,
				"clearedFields": diff.ClearedFields,
				"changes":       diff.RedactedValues,
			}
			if actorSource != "" {
				metadata["actorSource"] = actorSource
			}

			builder := auditClient.Create().
				SetID(cuid.New()).
				SetOrganizationID(orgID).
				SetRequestID(requestID).
				SetActorType(actorType).
				SetAction(action).
				SetOutcome(auditlog.OutcomeSUCCEEDED).
				SetEntityType(entity).
				SetMetadata(metadata).
				SetSearchText(strings.TrimSpace(strings.Join([]string{action, actorDisplay, entity, entityID}, " ")))
			if entityID != "" {
				builder.SetEntityID(entityID)
			}
			if actorUserID != "" {
				builder.SetActorUserID(actorUserID)
			}
			if actorDisplay != "" {
				builder.SetActorDisplay(actorDisplay)
			}

			// Mark skip-audit-hook defensively even though AuditLog is excluded.
			if _, err := builder.Save(tenantctx.WithSkipAuditHook(ctx)); err != nil {
				return nil, fmt.Errorf("transactional audit hook (%s): %w", action, err)
			}
			return val, nil
		})
	}
}

// ChangeDiff summarizes changed and cleared fields with all sensitive values redacted.
type ChangeDiff struct {
	ChangedFields  []string
	ClearedFields  []string
	RedactedValues map[string]any
}

func buildRedactedChangeDiff(m entgo.Mutation) ChangeDiff {
	fields := slices.Clone(m.Fields())
	slices.Sort(fields)
	cleared := slices.Clone(m.ClearedFields())
	slices.Sort(cleared)

	redacted := make(map[string]any, len(fields))
	for _, f := range fields {
		v, ok := m.Field(f)
		if !ok {
			continue
		}
		if IsSensitiveField(f) {
			redacted[f] = RedactedPlaceholder
		} else {
			redacted[f] = RedactValue(f, v)
		}
	}
	return ChangeDiff{
		ChangedFields:  fields,
		ClearedFields:  cleared,
		RedactedValues: redacted,
	}
}

func extractEntityID(m entgo.Mutation, result entgo.Value) string {
	if idg, ok := m.(stringIDGetter); ok {
		if id, exists := idg.ID(); exists && id != "" {
			return id
		}
	}
	type hasStringID interface {
		GetID() string
	}
	if r, ok := result.(hasStringID); ok {
		return r.GetID()
	}
	return ""
}

func resolveAuditActor(ctx context.Context) (actorType auditlog.ActorType, userID, display, requestID, source string) {
	actorType = auditlog.ActorTypeSERVICE
	if viewer, ok := tenantctx.FromContext(ctx); ok {
		requestID = viewer.RequestID()
		source = viewer.Source()
		if viewer.IsTenant() {
			userID = viewer.UserID()
			display = viewer.Display()
			switch viewer.ActorKind() {
			case tenantctx.ActorKindSupport:
				actorType = auditlog.ActorTypeSUPPORT
			case tenantctx.ActorKindWebhook:
				actorType = auditlog.ActorTypeWEBHOOK
			case tenantctx.ActorKindService, tenantctx.ActorKindAPIKey:
				actorType = auditlog.ActorTypeSERVICE
			default:
				actorType = auditlog.ActorTypeUSER
			}
		} else if viewer.IsSystem() {
			display = viewer.Reason()
			actorType = auditlog.ActorTypeSERVICE
		}
	}
	if requestID == "" {
		requestID = cuid.New()
	}
	return actorType, userID, display, requestID, source
}
