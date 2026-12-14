package hooks

import (
	"context"
	"fmt"
	"maps"
	"strings"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/lucsky/cuid"
)

// PostCommitCallback runs after a mutation commits (or immediately after
// next.Mutate succeeds when running outside a transaction).
type PostCommitCallback func(ctx context.Context, m entgo.Mutation, result entgo.Value) error

// PostCommitHook queues fn via tx.OnCommit when the mutation executes inside a
// database transaction, guaranteeing fn NEVER runs if the transaction rolls
// back or fails to commit. When the mutation runs standalone (outside a tx),
// fn executes immediately after next.Mutate returns nil error.
//
// Never perform external I/O synchronously inside a hook before commit; use
// PostCommitHook so cache invalidation, Temporal signals, metrics, or collab
// epoch bumps run strictly post-commit.
func PostCommitHook(fn PostCommitCallback) entgo.Hook {
	if fn == nil {
		return func(next entgo.Mutator) entgo.Mutator { return next }
	}
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			val, err := next.Mutate(ctx, m)
			if err != nil {
				return nil, err
			}
			if tp, ok := m.(txProvider); ok {
				if tx, txErr := tp.Tx(); txErr == nil && tx != nil {
					tx.OnCommit(func(nextCommit ent.Committer) ent.Committer {
						return ent.CommitFunc(func(commitCtx context.Context, committedTx *ent.Tx) error {
							if err := nextCommit.Commit(commitCtx, committedTx); err != nil {
								return err
							}
							return fn(commitCtx, m, val)
						})
					})
					return val, nil
				}
			}
			if err := fn(ctx, m, val); err != nil {
				return val, err
			}
			return val, nil
		})
	}
}

// OutboxEventSpec describes the OutboxEvent payload constructed by EnqueueOutboxHook.
type OutboxEventSpec struct {
	Type           string
	AggregateType  string
	AggregateID    string
	IdempotencyKey string
	Payload        map[string]any
}

// OutboxHookConfig configures EnqueueOutboxHook.
type OutboxHookConfig struct {
	// Entities restricts outbox enqueuing to the specified entity type names.
	// AuditLog, AuditOutbox, AuditDrainDelivery, and OutboxEvent are ALWAYS
	// excluded to prevent infinite recursion.
	Entities map[string]bool
	// StrictRequireTx fails closed with ErrOutboxRequiresTx if the mutation runs
	// outside a transaction.
	StrictRequireTx bool
	// BuildEvent optionally customizes the OutboxEvent fields for a mutation.
	// Returning (spec, false) skips enqueuing for that mutation.
	BuildEvent func(ctx context.Context, m entgo.Mutation, result entgo.Value) (OutboxEventSpec, bool)
}

// EnqueueOutboxHook writes a durable OutboxEvent row inside the mutation's
// active transaction (m.Tx()) so event emission is atomic with the domain write.
// It unconditionally skips AuditLog, AuditOutbox, AuditDrainDelivery, and
// OutboxEvent to guarantee zero infinite recursion.
func EnqueueOutboxHook(cfg OutboxHookConfig) entgo.Hook {
	allowed := maps.Clone(cfg.Entities)
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			entity := m.Type()
			if IsAuditExcludedEntity(entity) {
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
				return nil, fmt.Errorf("%w: %s %s", ErrOutboxRequiresTx, entity, m.Op())
			}

			val, err := next.Mutate(ctx, m)
			if err != nil {
				return nil, err
			}

			orgID := extractSafeOrgID(ctx, m)
			if orgID == "" {
				return val, nil
			}

			var spec OutboxEventSpec
			if cfg.BuildEvent != nil {
				var ok bool
				spec, ok = cfg.BuildEvent(ctx, m, val)
				if !ok {
					return val, nil
				}
			} else {
				entityID := extractEntityID(m, val)
				if entityID == "" {
					entityID = cuid.New()
				}
				diff := buildRedactedChangeDiff(m)
				spec = OutboxEventSpec{
					Type:           "entity." + strings.ToLower(entity) + "." + strings.ToLower(m.Op().String()),
					AggregateType:  strings.ToLower(entity),
					AggregateID:    entityID,
					IdempotencyKey: fmt.Sprintf("ent:%s:%s:%s", entity, entityID, cuid.New()),
					Payload: map[string]any{
						"entity":        entity,
						"op":            m.Op().String(),
						"changedFields": diff.ChangedFields,
						"clearedFields": diff.ClearedFields,
					},
				}
			}
			if spec.IdempotencyKey == "" {
				spec.IdempotencyKey = fmt.Sprintf("ent:%s:%s:%s", entity, spec.AggregateID, cuid.New())
			}
			spec.Payload = RedactMap(spec.Payload)

			var outboxClient *ent.OutboxEventClient
			if tx != nil {
				outboxClient = tx.OutboxEvent
			} else if cp, ok := m.(clientProvider); ok && cp.Client() != nil {
				outboxClient = cp.Client().OutboxEvent
			}
			if outboxClient == nil {
				return val, nil
			}

			if err := outboxClient.Create().
				SetID(cuid.New()).
				SetOrganizationID(orgID).
				SetType(spec.Type).
				SetAggregateType(spec.AggregateType).
				SetAggregateID(spec.AggregateID).
				SetIdempotencyKey(spec.IdempotencyKey).
				SetPayload(spec.Payload).
				Exec(ctx); err != nil {
				return nil, fmt.Errorf("enqueue outbox hook (%s): %w", spec.Type, err)
			}
			return val, nil
		})
	}
}
