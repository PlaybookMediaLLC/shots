package hooks

import (
	"context"
	"fmt"
	"strings"

	entgo "entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// TenantScopeKind classifies how a platform Ent schema stores its organization ID.
type TenantScopeKind uint8

const (
	// TenantScopeGlobal marks identity/auth/system tables without an organization column.
	TenantScopeGlobal TenantScopeKind = iota
	// TenantScopeStandard marks tables with an organization_id field (StorageKey "organizationId" or "organization_id").
	TenantScopeStandard
	// TenantScopeSingleton marks 1:1 per-organization tables whose primary key id IS organizationId.
	TenantScopeSingleton
	// TenantScopeReferenceID marks Apikey whose organization ID lives in reference_id ("referenceId").
	TenantScopeReferenceID
	// TenantScopeOptionalStandard marks tables whose organization_id column is
	// optional/nillable (such as CaptureInboundReceipt for unknown/revoked
	// inbound emails). Omitted/nil organization_id is permitted on create for
	// non-tenant/system contexts, explicit blank "" is still rejected, and
	// TenantViewer matching + update immutability remain enforced.
	TenantScopeOptionalStandard
)

// TenantScope describes the tenant column and Ent mutation field lookup for an entity.
type TenantScope struct {
	Kind       TenantScopeKind
	Column     string
	FieldNames []string
}

// globalEntities have no tenant column (identity, auth, global installations, outbox children).
var globalEntities = map[string]bool{
	ent.TypeAccountDeletionRequest:          true,
	ent.TypeAuditDrainDelivery:              true,
	ent.TypeAuditOutbox:                     true,
	ent.TypeGitHubDeliveryRecovery:          true,
	ent.TypeGitHubInstallation:              true,
	ent.TypeOrganization:                    true,
	ent.TypePermissionGroupMember:           true,
	ent.TypePlatformAutoDMOptOut:            true,
	ent.TypePlatformFounderHubDevice:        true,
	ent.TypePlatformFounderHubDeviceCommand: true,
	ent.TypePlatformFounderHubRevision:      true,
	ent.TypePlatformFounderHubSettings:      true,
	ent.TypePlatformFounderHubTemplate:      true,
	ent.TypePlatformFounderHubUser:          true,
	ent.TypePlatformOAuthAccessToken:        true,
	ent.TypePlatformOAuthClient:             true,
	ent.TypePlatformOAuthConsent:            true,
	ent.TypePlatformOAuthJWK:                true,
	ent.TypePlatformOAuthRefreshToken:       true,
	ent.TypePlatformSlackInstallation:       true,
	ent.TypePlatformSlackPacing:             true,
	ent.TypeReleaseAutomationExecutor:       true,
	ent.TypeScreenshotCache:                 true,
	ent.TypeSession:                         true,
	ent.TypeUser:                            true,
	ent.TypeUserPreference:                  true,
}

// singletonOrgEntities store organizationId as their primary key id.
var singletonOrgEntities = map[string]bool{
	ent.TypeAuditRetentionPolicy:           true,
	ent.TypeContentDraftSettings:           true,
	ent.TypeOrganizationEnterpriseSettings: true,
	ent.TypePlatformFounderHubWorkspace:    true,
	ent.TypePlatformNotificationPolicy:     true,
	ent.TypeSocialTenantBinding:            true,
	ent.TypeVoiceSettings:                  true,
	ent.TypeWorkspaceEntitlement:           true,
	ent.TypeWorkspaceSettings:              true,
}

// snakeCaseOrgEntities use snake_case "organization_id" as their SQL StorageKey.
var snakeCaseOrgEntities = map[string]bool{
	ent.TypeDocSourceConnection: true,
	ent.TypeDocSyncBinding:      true,
	ent.TypeDocSyncConflict:     true,
	ent.TypeDocSyncIdempotency:  true,
	ent.TypeDocSyncItem:         true,
}

// optionalOrgEntities have an optional/nillable organization_id column that may
// legitimately be NULL on create (for example unknown/revoked inbound emails).
var optionalOrgEntities = map[string]bool{
	ent.TypeCaptureInboundReceipt: true,
}

// strictOwnerScopedEntities forbid mutating or clearing owner_user_id / user_id
// on update unconditionally (unless tenantctx.IsOrgTransfer(ctx) is active).
var strictOwnerScopedEntities = map[string][]string{
	ent.TypeAssistantThread:     {"userId", "user_id"},
	ent.TypeDocSourceConnection: {"owner_user_id", "ownerUserId"},
	ent.TypeDocSyncBinding:      {"owner_user_id", "ownerUserId"},
	ent.TypeDocSyncConflict:     {"owner_user_id", "ownerUserId"},
	ent.TypeDocSyncIdempotency:  {"owner_user_id", "ownerUserId"},
	ent.TypeDocSyncItem:         {"owner_user_id", "ownerUserId"},
	ent.TypeVoiceCommand:        {"ownerUserId", "owner_user_id"},
	ent.TypeVoiceNote:           {"ownerUserId", "owner_user_id"},
}

// TenantScopeForEntity resolves the tenant-scoping descriptor for a platform
// entity type. Returns (spec, true) for tenant-scoped entities and
// (TenantScope{Kind: TenantScopeGlobal}, false) for global entities.
func TenantScopeForEntity(entityType string) (TenantScope, bool) {
	if entityType == "" || globalEntities[entityType] {
		return TenantScope{Kind: TenantScopeGlobal}, false
	}
	if singletonOrgEntities[entityType] {
		return TenantScope{
			Kind:       TenantScopeSingleton,
			Column:     "organizationId",
			FieldNames: []string{"organizationId", "id"},
		}, true
	}
	if entityType == ent.TypeApikey {
		return TenantScope{
			Kind:       TenantScopeReferenceID,
			Column:     "referenceId",
			FieldNames: []string{"referenceId", "reference_id"},
		}, true
	}
	if optionalOrgEntities[entityType] {
		return TenantScope{
			Kind:       TenantScopeOptionalStandard,
			Column:     "organizationId",
			FieldNames: []string{"organizationId", "organization_id"},
		}, true
	}
	if snakeCaseOrgEntities[entityType] {
		return TenantScope{
			Kind:       TenantScopeStandard,
			Column:     "organization_id",
			FieldNames: []string{"organization_id", "organizationId"},
		}, true
	}
	return TenantScope{
		Kind:       TenantScopeStandard,
		Column:     "organizationId",
		FieldNames: []string{"organizationId", "organization_id"},
	}, true
}

// IsSingletonOrgEntity reports whether entityType stores organizationId in its
// primary key id (and therefore must NOT receive a random CUID on create).
func IsSingletonOrgEntity(entityType string) bool {
	return singletonOrgEntities[entityType]
}

type stringIDGetter interface {
	ID() (string, bool)
}

type wherePMutator interface {
	WhereP(...func(*entsql.Selector))
}

func readTenantIDFromMutation(m entgo.Mutation, spec TenantScope) (string, bool) {
	if spec.Kind == TenantScopeSingleton {
		if idGetter, ok := m.(stringIDGetter); ok {
			if id, exists := idGetter.ID(); exists {
				return id, true
			}
		}
	}
	for _, name := range spec.FieldNames {
		if v, ok := m.Field(name); ok {
			if s, isStr := v.(string); isStr {
				return s, true
			}
		}
	}
	return "", false
}

func hasOrClearedAnyField(m entgo.Mutation, names ...string) bool {
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, ok := m.Field(name); ok {
			return true
		}
		if m.FieldCleared(name) {
			return true
		}
	}
	return false
}

// TenantBoundaryHook enforces multi-tenant isolation and ownership immutability
// at the Ent mutation boundary (INV-01 / INV-02 / ADR-0007):
//   - On OpCreate: enforces non-empty organization_id (or singleton id / Apikey
//     reference_id) and matches TenantViewer.OrganizationID whenever a
//     TenantViewer is present in ctx.
//   - On OpUpdate/OpUpdateOne: rejects setting or clearing organization_id (or
//     reference_id) and rejects mutating/clearing owner_user_id on owner-scoped
//     entities (or any entity when a TenantViewer is active) unless
//     tenantctx.IsOrgTransfer(ctx) is set.
//   - On OpUpdate/OpUpdateOne/OpDelete/OpDeleteOne: when a TenantViewer is
//     present in ctx (and not during an org transfer), appends a storage-level
//     WhereP predicate scoping the write strictly to viewer.OrganizationID().
//
// Wave 2 compatibility: when no Viewer is attached to ctx, non-empty org_id on
// create and immutability on update are still enforced while legacy callers
// without a Viewer remain functional until Wave 3 fail-closed Privacy rollout.
func TenantBoundaryHook() entgo.Hook {
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			entity := m.Type()
			op := m.Op()
			spec, isTenantScoped := TenantScopeForEntity(entity)
			viewer, hasViewer := tenantctx.FromContext(ctx)
			isTenantViewer := hasViewer && viewer.IsTenant()
			isTransfer := tenantctx.IsOrgTransfer(ctx)

			switch {
			case op.Is(entgo.OpCreate):
				if isTenantScoped {
					orgID, ok := readTenantIDFromMutation(m, spec)
					if spec.Kind == TenantScopeOptionalStandard {
						if ok {
							if strings.TrimSpace(orgID) == "" {
								return nil, fmt.Errorf("%w: %s create requires non-empty %s when set", ErrTenantBoundary, entity, spec.Column)
							}
							if isTenantViewer && !isTransfer {
								if viewer.OrganizationID() == "" || orgID != viewer.OrganizationID() {
									return nil, fmt.Errorf("%w: %s create organization does not match active tenant viewer", ErrTenantBoundary, entity)
								}
							}
						} else if isTenantViewer && !isTransfer {
							return nil, fmt.Errorf("%w: %s create requires non-empty %s for tenant viewer", ErrTenantBoundary, entity, spec.Column)
						}
					} else {
						if !ok || strings.TrimSpace(orgID) == "" {
							return nil, fmt.Errorf("%w: %s create requires non-empty %s", ErrTenantBoundary, entity, spec.Column)
						}
						if isTenantViewer && !isTransfer {
							if viewer.OrganizationID() == "" || orgID != viewer.OrganizationID() {
								return nil, fmt.Errorf("%w: %s create organization does not match active tenant viewer", ErrTenantBoundary, entity)
							}
						}
					}
				}
				if ownerFields, ok := strictOwnerScopedEntities[entity]; ok && isTenantViewer && !isTransfer && viewer.UserID() != "" {
					for _, f := range ownerFields {
						if v, exists := m.Field(f); exists {
							if ownerID, isStr := v.(string); isStr && ownerID != "" && ownerID != viewer.UserID() {
								return nil, fmt.Errorf("%w: %s create owner does not match active tenant viewer", ErrTenantBoundary, entity)
							}
							break
						}
					}
				}

			case op.Is(entgo.OpUpdate | entgo.OpUpdateOne):
				if !isTransfer {
					if isTenantScoped && spec.Kind != TenantScopeSingleton && hasOrClearedAnyField(m, spec.FieldNames...) {
						return nil, fmt.Errorf("%w: %s cannot reassign or clear %s", ErrTenantBoundary, entity, spec.Column)
					}
					if ownerFields, strict := strictOwnerScopedEntities[entity]; strict {
						if hasOrClearedAnyField(m, ownerFields...) {
							return nil, fmt.Errorf("%w: %s cannot reassign or clear owner field", ErrTenantBoundary, entity)
						}
					} else if isTenantViewer && hasOrClearedAnyField(m, "ownerUserId", "owner_user_id") {
						return nil, fmt.Errorf("%w: %s cannot reassign or clear owner_user_id", ErrTenantBoundary, entity)
					}
				}
				if isTenantScoped && isTenantViewer && !isTransfer {
					if viewer.OrganizationID() == "" {
						return nil, fmt.Errorf("%w: active tenant viewer missing organization_id", ErrTenantBoundary)
					}
					if wp, ok := m.(wherePMutator); ok {
						orgID := viewer.OrganizationID()
						col := spec.Column
						wp.WhereP(func(s *entsql.Selector) {
							s.Where(entsql.EQ(s.C(col), orgID))
						})
					}
				}

			case op.Is(entgo.OpDelete | entgo.OpDeleteOne):
				if isTenantScoped && isTenantViewer && !isTransfer {
					if viewer.OrganizationID() == "" {
						return nil, fmt.Errorf("%w: active tenant viewer missing organization_id", ErrTenantBoundary)
					}
					if wp, ok := m.(wherePMutator); ok {
						orgID := viewer.OrganizationID()
						col := spec.Column
						wp.WhereP(func(s *entsql.Selector) {
							s.Where(entsql.EQ(s.C(col), orgID))
						})
					}
				}
			}

			return next.Mutate(ctx, m)
		})
	}
}
