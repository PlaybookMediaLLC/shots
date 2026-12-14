package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	entmixin "entgo.io/ent/schema/mixin"
)

// OwnerScopedMixin adds the immutable per-user owner field used by CASA Tier 2
// private schemas (VoiceNote, DocSync*, AssistantThread, VoiceMemberSettings).
// It composes alongside TenantMixin without duplicating organization_id.
type OwnerScopedMixin struct {
	entmixin.Schema
	// FieldName overrides the Ent field name. Defaults to "owner_user_id".
	// Schemas using "user_id" (such as AssistantThread) should set "user_id".
	FieldName string
	// StorageKey overrides the SQL column name. Defaults to "ownerUserId" when
	// FieldName is "owner_user_id", or "userId" when FieldName is "user_id".
	// Snake_case tables (such as DocSync*) should set "owner_user_id".
	StorageKey string
	// Optional marks the owner field Optional().Nillable() when the underlying
	// SQL column is nullable.
	Optional bool
}

// ResolvedFieldName returns the Ent field name for the owner column.
func (m OwnerScopedMixin) ResolvedFieldName() string {
	if m.FieldName != "" {
		return m.FieldName
	}
	return "owner_user_id"
}

// ColumnName returns the resolved SQL column name for the owner field.
func (m OwnerScopedMixin) ColumnName() string {
	if m.StorageKey != "" {
		return m.StorageKey
	}
	if m.ResolvedFieldName() == "user_id" {
		return "userId"
	}
	return "ownerUserId"
}

// Fields of OwnerScopedMixin.
func (m OwnerScopedMixin) Fields() []ent.Field {
	f := field.String(m.ResolvedFieldName()).
		StorageKey(m.ColumnName()).
		Immutable()
	if m.Optional {
		f = f.Optional().Nillable()
	}
	return []ent.Field{f}
}
