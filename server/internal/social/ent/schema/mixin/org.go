// Package mixin provides reusable Ent schema mixins for the social database
// schemas, preserving exact Prisma column names (StorageKey) and UTC semantics.
package mixin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"entgo.io/ent"
	"entgo.io/ent/privacy"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	// DefaultOrgFieldName is the canonical Ent field name for social organization ownership.
	DefaultOrgFieldName = "organization_id"
	// DefaultOrgStorageKey is the Prisma column name for organization_id.
	DefaultOrgStorageKey = "organizationId"

	// ShortOrgFieldName is the Ent field name used on legacy tables (Tags, UsedCodes, Customer).
	ShortOrgFieldName = "org_id"
	// ShortOrgStorageKey is the Prisma column name for org_id.
	ShortOrgStorageKey = "orgId"
)

// Sentinel errors returned by social mixin hooks.
var (
	ErrEmptySocialOrgID     = errors.New("social mixin: social organization ID must not be empty")
	ErrSocialTenantMismatch = errors.New("social mixin: social organization ID does not match tenant viewer")
	ErrCrossOrgReassignment = errors.New("social mixin: cross-organization reassignment is forbidden")
	ErrInvalidSocialOrgID   = errors.New("social mixin: social organization ID contains NUL byte")
)

// SocialOrgMixin adds a social organization foreign-key field parameterized for
// either organization_id ("organizationId") or org_id ("orgId") Prisma columns.
//
// Remember ADR-0002 / social_tenant_binding: values stored in social tables are
// social GoOrganizationIDs, never raw platform organization IDs.
type SocialOrgMixin struct {
	mixin.Schema
	// FieldName defaults to "organization_id" when empty.
	FieldName string
	// StorageKey defaults to "organizationId" (or "orgId" when FieldName is "org_id") when empty.
	StorageKey string
	// Optional makes the field optional and nillable (e.g. OAuthApp.organizationId).
	Optional bool
	// Immutable prevents modifying the organization column after creation.
	Immutable bool
}

// NewSocialOrgMixin returns a required SocialOrgMixin backed by organization_id / "organizationId".
func NewSocialOrgMixin() SocialOrgMixin {
	return SocialOrgMixin{
		FieldName:  DefaultOrgFieldName,
		StorageKey: DefaultOrgStorageKey,
	}
}

// NewShortOrgMixin returns a required SocialOrgMixin backed by org_id / "orgId"
// (used by Tags, UsedCodes, and Customer).
func NewShortOrgMixin() SocialOrgMixin {
	return SocialOrgMixin{
		FieldName:  ShortOrgFieldName,
		StorageKey: ShortOrgStorageKey,
	}
}

// NewOptionalSocialOrgMixin returns an optional/nillable SocialOrgMixin backed
// by organization_id / "organizationId" (used by OAuthApp).
func NewOptionalSocialOrgMixin() SocialOrgMixin {
	return SocialOrgMixin{
		FieldName:  DefaultOrgFieldName,
		StorageKey: DefaultOrgStorageKey,
		Optional:   true,
	}
}

// OrgFieldName returns the resolved Ent field name for this mixin.
func (m SocialOrgMixin) OrgFieldName() string {
	if m.FieldName != "" {
		return m.FieldName
	}
	return DefaultOrgFieldName
}

// OrgStorageKey returns the resolved Prisma DB column name for this mixin.
func (m SocialOrgMixin) OrgStorageKey() string {
	if m.StorageKey != "" {
		return m.StorageKey
	}
	if m.OrgFieldName() == ShortOrgFieldName {
		return ShortOrgStorageKey
	}
	return DefaultOrgStorageKey
}

// Fields of the SocialOrgMixin.
func (m SocialOrgMixin) Fields() []ent.Field {
	f := field.String(m.OrgFieldName()).StorageKey(m.OrgStorageKey())
	if m.Optional {
		f = f.Optional().Nillable()
	}
	if m.Immutable {
		f = f.Immutable()
	}
	return []ent.Field{f}
}

// Hooks enforces social organization boundary and immutability invariants on
// every schema adopting SocialOrgMixin.
//
//   - On OpCreate: rejects empty/NUL-byte org IDs (when required) and enforces
//     exact match with TenantViewer.SocialOrganizationID() when present in ctx.
//   - On OpUpdate/OpUpdateOne: rejects clearing required org IDs, blank values,
//     and cross-organization reassignment unless tenantctx.IsOrgTransfer(ctx).
func (m SocialOrgMixin) Hooks() []ent.Hook {
	// Ent mutations key Field/OldField/FieldCleared by the field's StorageKey
	// ("organizationId" or "orgId") when StorageKey is set.
	orgField := m.OrgStorageKey()
	optional := m.Optional

	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, mut ent.Mutation) (ent.Value, error) {
				op := mut.Op()
				viewer, hasViewer := tenantctx.FromContext(ctx)
				viewerSocialOrg := ""
				if hasViewer && viewer.IsTenant() {
					viewerSocialOrg = strings.TrimSpace(viewer.SocialOrganizationID())
					if viewerSocialOrg == "" {
						return nil, fmt.Errorf("%w: %w: %s", privacy.Deny, tenantctx.ErrMissingSocialOrganizationID, mut.Type())
					}
				}

				switch {
				case op.Is(ent.OpCreate):
					val, exists := readStringField(mut, orgField)
					if !exists {
						if !optional {
							return nil, fmt.Errorf("%w: %s.%s", ErrEmptySocialOrgID, mut.Type(), orgField)
						}
						return next.Mutate(ctx, mut)
					}
					if strings.ContainsRune(val, 0) {
						return nil, fmt.Errorf("%w: %s.%s", ErrInvalidSocialOrgID, mut.Type(), orgField)
					}
					if strings.TrimSpace(val) == "" {
						return nil, fmt.Errorf("%w: %s.%s", ErrEmptySocialOrgID, mut.Type(), orgField)
					}
					if viewerSocialOrg != "" && val != viewerSocialOrg {
						return nil, fmt.Errorf("%w: %s.%s", ErrSocialTenantMismatch, mut.Type(), orgField)
					}

				case op.Is(ent.OpUpdate | ent.OpUpdateOne):
					if mut.FieldCleared(orgField) && !optional && !tenantctx.IsOrgTransfer(ctx) {
						return nil, fmt.Errorf("%w: cannot clear %s.%s", ErrCrossOrgReassignment, mut.Type(), orgField)
					}
					val, exists := readStringField(mut, orgField)
					if !exists {
						return next.Mutate(ctx, mut)
					}
					if strings.ContainsRune(val, 0) {
						return nil, fmt.Errorf("%w: %s.%s", ErrInvalidSocialOrgID, mut.Type(), orgField)
					}
					if strings.TrimSpace(val) == "" {
						return nil, fmt.Errorf("%w: %s.%s", ErrEmptySocialOrgID, mut.Type(), orgField)
					}
					if viewerSocialOrg != "" && val != viewerSocialOrg && !tenantctx.IsOrgTransfer(ctx) {
						return nil, fmt.Errorf("%w: %s.%s", ErrSocialTenantMismatch, mut.Type(), orgField)
					}
					if !tenantctx.IsOrgTransfer(ctx) {
						if op.Is(ent.OpUpdateOne) {
							oldVal, err := readOldStringField(ctx, mut, orgField)
							if err != nil {
								return nil, err
							}
							if oldVal != "" && oldVal != val {
								return nil, fmt.Errorf("%w: %s.%s", ErrCrossOrgReassignment, mut.Type(), orgField)
							}
						} else if viewerSocialOrg == "" {
							// Bulk OpUpdate reassigning organization ownership without an explicit transfer context.
							return nil, fmt.Errorf("%w: bulk update of %s.%s", ErrCrossOrgReassignment, mut.Type(), orgField)
						}
					}
				}

				return next.Mutate(ctx, mut)
			})
		},
	}
}

func readStringField(m ent.Mutation, name string) (string, bool) {
	raw, ok := m.Field(name)
	if !ok {
		return "", false
	}
	switch v := raw.(type) {
	case string:
		return v, true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

func readOldStringField(ctx context.Context, m ent.Mutation, name string) (string, error) {
	raw, err := m.OldField(ctx, name)
	if err != nil {
		return "", err
	}
	switch v := raw.(type) {
	case string:
		return v, nil
	case *string:
		if v == nil {
			return "", nil
		}
		return *v, nil
	default:
		return "", nil
	}
}
