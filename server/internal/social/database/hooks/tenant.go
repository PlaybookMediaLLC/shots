package hooks

import (
	"context"
	"fmt"
	"strings"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

type orgFieldSpec struct {
	fieldName  string
	storageKey string
	optional   bool
}

// socialOrgEntities maps every organization-scoped social entity to its exact
// Ent field name and Prisma StorageKey ("organizationId" or "orgId").
var socialOrgEntities = map[string]orgFieldSpec{
	// organization_id ("organizationId") — required
	ent.TypeIntegration:        {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypePlugs:              {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeWebhooks:           {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeThirdParty:         {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeMedia:              {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeClipping:           {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeSignatures:         {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeComments:           {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypePost:               {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeNotifications:      {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeAutoPost:           {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeSets:               {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeErrors:             {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeUserOrganization:   {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeGitHub:             {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeCredits:            {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeSubscription:       {fieldName: "organization_id", storageKey: "organizationId"},
	ent.TypeOAuthAuthorization: {fieldName: "organization_id", storageKey: "organizationId"},

	// organization_id ("organizationId") — optional/nillable
	ent.TypeOAuthApp: {fieldName: "organization_id", storageKey: "organizationId", optional: true},

	// org_id ("orgId") — required
	ent.TypeTags:      {fieldName: "org_id", storageKey: "orgId"},
	ent.TypeUsedCodes: {fieldName: "org_id", storageKey: "orgId"},
	ent.TypeCustomer:  {fieldName: "org_id", storageKey: "orgId"},
}

func orgSpecForEntity(entity string) (orgFieldSpec, bool) {
	spec, ok := socialOrgEntities[entity]
	return spec, ok
}

// OrgFieldForEntity returns the Ent field name, Prisma StorageKey, optionality,
// and whether entity is directly scoped to a social organization.
func OrgFieldForEntity(entity string) (fieldName, storageKey string, optional, ok bool) {
	spec, found := socialOrgEntities[entity]
	if !found {
		return "", "", false, false
	}
	return spec.fieldName, spec.storageKey, spec.optional, true
}

type wherePMutation interface {
	WhereP(...func(*sql.Selector))
}

// TenantGuardHook enforces social tenant boundary and organization immutability
// across all organization_id and org_id social schemas:
//   - On OpCreate: rejects missing/blank org ID (for required org schemas) and
//     enforces exact match with TenantViewer.SocialOrganizationID() when present.
//   - On OpUpdate/OpUpdateOne: rejects clearing required org ID, rejects blank
//     org ID, enforces TenantViewer match, and blocks cross-org reassignment
//     unless tenantctx.IsOrgTransfer(ctx) is active.
//   - On OpDelete/OpDeleteOne/OpUpdate/OpUpdateOne: when TenantViewer with
//     non-empty SocialOrganizationID is in ctx, constrains the mutation predicate
//     to that social organization so mutations can never cross tenant boundaries.
func TenantGuardHook() ent.Hook {
	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			viewer, hasViewer := tenantctx.FromContext(ctx)
			viewerSocialOrg := ""
			if hasViewer && viewer.IsTenant() {
				viewerSocialOrg = strings.TrimSpace(viewer.SocialOrganizationID())
				if viewerSocialOrg == "" {
					return nil, fmt.Errorf("%w: %w: %s", privacy.Deny, tenantctx.ErrMissingSocialOrganizationID, m.Type())
				}
			}

			spec, ok := orgSpecForEntity(m.Type())
			if !ok {
				// Organization entity itself: scope updates/deletes when TenantViewer is present.
				if m.Type() == ent.TypeOrganization && m.Op().Is(ent.OpUpdate|ent.OpUpdateOne|ent.OpDelete|ent.OpDeleteOne) {
					if viewerSocialOrg != "" {
						if wp, canScope := m.(wherePMutation); canScope {
							orgID := viewerSocialOrg
							wp.WhereP(func(s *sql.Selector) {
								s.Where(sql.EQ(s.C("id"), orgID))
							})
						}
					}
				}
				return next.Mutate(ctx, m)
			}

			op := m.Op()

			switch {
			case op.Is(ent.OpCreate):
				val, exists := readMutationString(m, spec.storageKey)
				if !exists {
					if !spec.optional {
						return nil, fmt.Errorf("%w: %s.%s", ErrEmptyOrganizationID, m.Type(), spec.fieldName)
					}
					return next.Mutate(ctx, m)
				}
				if strings.TrimSpace(val) == "" {
					return nil, fmt.Errorf("%w: %s.%s", ErrEmptyOrganizationID, m.Type(), spec.fieldName)
				}
				if viewerSocialOrg != "" && val != viewerSocialOrg {
					return nil, fmt.Errorf("%w: %s.%s", ErrTenantMismatch, m.Type(), spec.fieldName)
				}

			case op.Is(ent.OpUpdate | ent.OpUpdateOne):
				if m.FieldCleared(spec.storageKey) && !spec.optional && !tenantctx.IsOrgTransfer(ctx) {
					return nil, fmt.Errorf("%w: cannot clear %s.%s", ErrCrossOrgReassignment, m.Type(), spec.fieldName)
				}
				if val, exists := readMutationString(m, spec.storageKey); exists {
					if strings.TrimSpace(val) == "" {
						return nil, fmt.Errorf("%w: %s.%s", ErrEmptyOrganizationID, m.Type(), spec.fieldName)
					}
					if viewerSocialOrg != "" && val != viewerSocialOrg && !tenantctx.IsOrgTransfer(ctx) {
						return nil, fmt.Errorf("%w: %s.%s", ErrTenantMismatch, m.Type(), spec.fieldName)
					}
					if !tenantctx.IsOrgTransfer(ctx) {
						if op.Is(ent.OpUpdateOne) {
							oldVal, err := readMutationOldString(ctx, m, spec.storageKey)
							if err != nil {
								return nil, err
							}
							if oldVal != "" && oldVal != val {
								return nil, fmt.Errorf("%w: %s.%s", ErrCrossOrgReassignment, m.Type(), spec.fieldName)
							}
						} else if viewerSocialOrg == "" {
							return nil, fmt.Errorf("%w: bulk update of %s.%s", ErrCrossOrgReassignment, m.Type(), spec.fieldName)
						}
					}
				}
				if viewerSocialOrg != "" && !tenantctx.IsOrgTransfer(ctx) {
					if wp, canScope := m.(wherePMutation); canScope {
						col := spec.storageKey
						orgID := viewerSocialOrg
						wp.WhereP(func(s *sql.Selector) {
							s.Where(sql.EQ(s.C(col), orgID))
						})
					}
				}

			case op.Is(ent.OpDelete | ent.OpDeleteOne):
				if viewerSocialOrg != "" {
					if wp, canScope := m.(wherePMutation); canScope {
						col := spec.storageKey
						orgID := viewerSocialOrg
						wp.WhereP(func(s *sql.Selector) {
							s.Where(sql.EQ(s.C(col), orgID))
						})
					}
				}
			}

			return next.Mutate(ctx, m)
		})
	}
}
