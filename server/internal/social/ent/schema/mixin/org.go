// Package mixin provides reusable Ent schema mixins for the social database
// schemas, preserving exact Prisma column names (StorageKey) and UTC semantics.
package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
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
