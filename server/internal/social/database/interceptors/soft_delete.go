package interceptors

import (
	"context"

	"entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type softDeleteConfig struct {
	tenantScopedEntity map[string]struct{}
}

// SoftDeleteOption configures SoftDeleteInterceptor.
type SoftDeleteOption func(*softDeleteConfig)

// WithSoftDeleteTenantScopedEntities restricts automatic deletedAt IS NULL filtering
// on the named entities to contexts carrying a TenantViewer (preserving legacy Wave 2
// system/repository queries that inspect soft-deleted tombstones without WithIncludeSoftDeleted).
func WithSoftDeleteTenantScopedEntities(entities ...string) SoftDeleteOption {
	return func(c *softDeleteConfig) {
		if c.tenantScopedEntity == nil {
			c.tenantScopedEntity = make(map[string]struct{}, len(entities))
		}
		for _, e := range entities {
			c.tenantScopedEntity[e] = struct{}{}
		}
	}
}

// SoftDeleteInterceptor returns an intercept.TraverseFunc that appends
// `"deletedAt" IS NULL` to every root query, graph traversal hop, and eager load
// on soft-deletable social entities unless tenantctx.IsIncludeSoftDeleted(ctx) is set.
func SoftDeleteInterceptor(opts ...SoftDeleteOption) ent.Interceptor {
	var cfg softDeleteConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
		if tenantctx.IsIncludeSoftDeleted(ctx) {
			return nil
		}
		if !hooks.HasSoftDelete(q.Type()) {
			return nil
		}
		if _, scopedOnly := cfg.tenantScopedEntity[q.Type()]; scopedOnly {
			v, ok := tenantctx.FromContext(ctx)
			if !ok || !v.IsTenant() {
				return nil
			}
		}
		q.WhereP(func(s *sql.Selector) {
			s.Where(sql.IsNull(s.C("deletedAt")))
		})
		return nil
	})
}
