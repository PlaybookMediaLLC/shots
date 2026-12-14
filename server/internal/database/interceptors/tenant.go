package interceptors

import (
	"context"
	"fmt"

	entgo "entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// TenantTraversalInterceptor is an intercept.TraverseFunc that enforces
// organization_id (or singleton organizationId / Apikey referenceId) matching
// on EVERY root query, graph traversal hop, and eager load whenever a
// TenantViewer is present in ctx.
//
// Performance guarantee: zero extra DB queries (injects a single column
// equality predicate directly on the SQL selector).
//
// Wave 2 compatibility: when no Viewer is present (or SystemViewer is active),
// the interceptor passes through so legacy callers without a Viewer remain
// functional until Wave 3 Privacy enforcement. When a TenantViewer IS present
// with an empty OrganizationID on a tenant-scoped entity, it fails closed with
// ErrMissingTenantOrganizationID.
func TenantTraversalInterceptor() entgo.Interceptor {
	return intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
		viewer, hasViewer := tenantctx.FromContext(ctx)
		if !hasViewer || !viewer.IsTenant() {
			return nil
		}
		spec, isTenantScoped := hooks.TenantScopeForEntity(q.Type())
		if !isTenantScoped {
			return nil
		}
		orgID := viewer.OrganizationID()
		if orgID == "" {
			return fmt.Errorf("%w: %s traversal blocked", ErrMissingTenantOrganizationID, q.Type())
		}
		col := spec.Column
		q.WhereP(func(s *entsql.Selector) {
			s.Where(entsql.EQ(s.C(col), orgID))
		})
		return nil
	})
}
