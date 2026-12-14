package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	entmixin "entgo.io/ent/schema/mixin"
)

// TenantMixin adds the canonical immutable organization_id column used by
// platform tenant-scoped schemas. By default it uses StorageKey("organizationId")
// to match existing camelCase Prisma/platform tables; snake_case tables (such as
// DocSync*) can set StorageKey: "organization_id".
type TenantMixin struct {
	entmixin.Schema
	// StorageKey overrides the SQL column name for organization_id.
	// Defaults to "organizationId".
	StorageKey string
}

// ColumnName returns the resolved SQL column name for organization_id.
func (m TenantMixin) ColumnName() string {
	if m.StorageKey != "" {
		return m.StorageKey
	}
	return "organizationId"
}

// Fields of TenantMixin.
func (m TenantMixin) Fields() []ent.Field {
	return []ent.Field{
		field.String("organization_id").
			StorageKey(m.ColumnName()).
			Immutable(),
	}
}
