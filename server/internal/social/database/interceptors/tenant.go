package interceptors

import (
	"context"
	"fmt"
	"strings"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// TenantTraversalInterceptor returns an intercept.TraverseFunc that constrains
// every root query, graph traversal hop, and eager load on organization-scoped
// social entities (both organization_id/"organizationId" and org_id/"orgId",
// plus Organization.id) whenever a TenantViewer is present in ctx.
//
// Fail-closed invariant (#31/#34): a TenantViewer with an empty
// SocialOrganizationID (even when platform OrganizationID is populated) is
// rejected with tenantctx.ErrMissingSocialOrganizationID instead of passing
// through unscoped.
//
// SystemViewer contexts (background maintenance/refresh/backfill) are passed
// through unchanged; missing-viewer contexts are denied by schema privacy rules.
func TenantTraversalInterceptor() ent.Interceptor {
	return intercept.TraverseFunc(func(ctx context.Context, q intercept.Query) error {
		viewer, ok := tenantctx.FromContext(ctx)
		if !ok || !viewer.IsTenant() {
			return nil
		}
		socialOrgID := strings.TrimSpace(viewer.SocialOrganizationID())
		if socialOrgID == "" {
			return fmt.Errorf("%w: %w: %s", privacy.Deny, tenantctx.ErrMissingSocialOrganizationID, q.Type())
		}

		entity := q.Type()
		if entity == ent.TypeOrganization {
			q.WhereP(func(s *sql.Selector) {
				s.Where(sql.EQ(s.C("id"), socialOrgID))
			})
			return nil
		}

		_, storageKey, _, scoped := hooks.OrgFieldForEntity(entity)
		if !scoped {
			return nil
		}

		col := storageKey
		q.WhereP(func(s *sql.Selector) {
			s.Where(sql.EQ(s.C(col), socialOrgID))
		})
		return nil
	})
}
