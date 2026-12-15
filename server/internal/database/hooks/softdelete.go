package hooks

import (
	"context"
	"maps"
	"time"

	entgo "entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// SoftDeleteConfig configures SoftDeleteHook.
type SoftDeleteConfig struct {
	// Entities maps entity type names to the SQL column name of their deleted_at
	// timestamp (e.g. "SocialSet": "deletedAt", "DocSyncItem": "deleted_at").
	// If nil, defaults to DefaultSoftDeleteEntities(). Pass an empty non-nil map
	// to disable soft-delete rewriting.
	Entities map[string]string
	// Now overrides time.Now for deterministic timestamps (always forced UTC).
	Now func() time.Time
}

// DefaultSoftDeleteEntities returns the platform entities whose DELETE
// operations are rewritten to soft-deletes by default.
//
// Note: ScheduledPost.deleted_at tracks remote deletion on the social platform
// (the post remains PUBLISHED and visible), so ScheduledPost is intentionally
// NOT in this set.
func DefaultSoftDeleteEntities() map[string]string {
	return map[string]string{
		ent.TypeSocialSet:   "deletedAt",
		ent.TypeDocSyncItem: "deleted_at",
	}
}

type softDeleteMutator interface {
	entgo.Mutation
	SetOp(entgo.Op)
	WhereP(...func(*entsql.Selector))
	Client() *ent.Client
}

// SoftDeleteHook intercepts OpDelete / OpDeleteOne on soft-deletable entities
// and rewrites the operation into an UPDATE setting `deleted_at = NOW()` (UTC)
// with an additional `WHERE deleted_at IS NULL` predicate.
//
// Honors tenantctx.IsSkipSoftDelete(ctx) so retention purges and workspace
// deletion jobs can perform genuine hard DELETEs.
func SoftDeleteHook(cfg SoftDeleteConfig) entgo.Hook {
	entities := cfg.Entities
	if entities == nil {
		entities = DefaultSoftDeleteEntities()
	} else {
		entities = maps.Clone(entities)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = nowUTC
	}

	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			if !m.Op().Is(entgo.OpDelete|entgo.OpDeleteOne) || tenantctx.IsSkipSoftDelete(ctx) {
				return next.Mutate(ctx, m)
			}
			col, ok := entities[m.Type()]
			if !ok || col == "" {
				return next.Mutate(ctx, m)
			}

			now := nowFn().UTC()
			// Generated Ent mutations implement softDeleteMutator and dispatch
			// rewritten OpUpdate through Client().Mutate so SQL executes UPDATE
			// and returns (affected int, error) as expected by Delete/DeleteOne.
			if mx, isEntMut := m.(softDeleteMutator); isEntMut {
				mx.WhereP(func(s *entsql.Selector) {
					s.Where(entsql.IsNull(s.C(col)))
				})
				mx.SetOp(entgo.OpUpdate)
				if err := mx.SetField(col, now); err != nil {
					return nil, err
				}
				return mx.Client().Mutate(ctx, mx)
			}

			// Fallback for synthetic/mock ent.Mutation implementations in unit tests.
			if wp, hasWP := m.(wherePMutator); hasWP {
				wp.WhereP(func(s *entsql.Selector) {
					s.Where(entsql.IsNull(s.C(col)))
				})
			}
			if opSetter, hasOp := m.(interface{ SetOp(entgo.Op) }); hasOp {
				opSetter.SetOp(entgo.OpUpdate)
			}
			if err := m.SetField(col, now); err != nil {
				return nil, err
			}
			return next.Mutate(ctx, m)
		})
	}
}
