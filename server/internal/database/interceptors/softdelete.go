package interceptors

import (
	"context"
	"maps"

	entgo "entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// SoftDeleteConfig configures SoftDeleteInterceptor.
type SoftDeleteConfig struct {
	// Entities maps entity type names to their SQL deleted_at column name.
	// If nil, defaults to hooks.DefaultSoftDeleteEntities(). Pass an empty
	// non-nil map to disable soft-delete filtering.
	Entities map[string]string
}

// SoftDeleteInterceptor is an intercept.TraverseFunc that appends
// `deleted_at IS NULL` across root queries, graph traversals, and eager loads
// for all configured soft-deletable entities unless
// tenantctx.IsIncludeSoftDeleted(ctx) is active.
func SoftDeleteInterceptor(cfg SoftDeleteConfig) entgo.Interceptor {
	entities := cfg.Entities
	if entities == nil {
		entities = hooks.DefaultSoftDeleteEntities()
	} else {
		entities = maps.Clone(entities)
	}
	return intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
		if tenantctx.IsIncludeSoftDeleted(ctx) {
			return nil
		}
		col, ok := entities[q.Type()]
		if !ok || col == "" {
			return nil
		}
		q.WhereP(func(s *entsql.Selector) {
			s.Where(entsql.IsNull(s.C(col)))
		})
		return nil
	})
}
