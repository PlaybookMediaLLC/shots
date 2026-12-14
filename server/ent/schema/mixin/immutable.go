package mixin

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent"
	entmixin "entgo.io/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// ErrImmutableEntity is returned when an update or disallowed delete is
// attempted on an append-only / immutable entity.
var ErrImmutableEntity = errors.New("mixin: entity is immutable and cannot be modified")

// ImmutableMixin enforces append-only semantics at the Ent mutation boundary,
// mirroring PostgreSQL immutability triggers so invalid writes fail fast in Go
// before hitting Postgres.
//
// By default it rejects all Update / UpdateOne / Delete / DeleteOne mutations.
// Set AllowRetentionDelete for tables like AuditLog that allow deletion ONLY
// when tenantctx.IsAuditRetention(ctx) is active (mirroring PostgreSQL
// shots.audit_retention = 'on'). Set AllowDelete for immutable revision tables
// that only forbid updates.
type ImmutableMixin struct {
	entmixin.Schema
	// AllowRetentionDelete permits Delete / DeleteOne ONLY when
	// tenantctx.IsAuditRetention(ctx) is true.
	AllowRetentionDelete bool
	// AllowDelete permits Delete / DeleteOne unconditionally while still
	// rejecting Update / UpdateOne.
	AllowDelete bool
}

// Hooks of ImmutableMixin.
func (m ImmutableMixin) Hooks() []ent.Hook {
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, mut ent.Mutation) (ent.Value, error) {
				op := mut.Op()
				if op.Is(ent.OpUpdate | ent.OpUpdateOne) {
					return nil, fmt.Errorf("%w: %s cannot be updated", ErrImmutableEntity, mut.Type())
				}
				if op.Is(ent.OpDelete | ent.OpDeleteOne) {
					if m.AllowDelete {
						return next.Mutate(ctx, mut)
					}
					if m.AllowRetentionDelete && tenantctx.IsAuditRetention(ctx) {
						return next.Mutate(ctx, mut)
					}
					return nil, fmt.Errorf("%w: %s cannot be deleted", ErrImmutableEntity, mut.Type())
				}
				return next.Mutate(ctx, mut)
			})
		},
	}
}
