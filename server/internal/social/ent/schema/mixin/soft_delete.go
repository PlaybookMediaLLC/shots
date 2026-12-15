package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

// SocialSoftDeleteMixin adds the Prisma-compatible soft-delete timestamp column
// deleted_at (StorageKey "deletedAt", optional and nillable) and normalizes
// deleted_at writes to UTC.
type SocialSoftDeleteMixin struct {
	mixin.Schema
}

// Fields of the SocialSoftDeleteMixin.
func (SocialSoftDeleteMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("deleted_at").
			StorageKey("deletedAt").
			Optional().
			Nillable(),
	}
}

// Hooks normalizes caller-supplied deleted_at timestamps to UTC.
func (SocialSoftDeleteMixin) Hooks() []ent.Hook {
	return []ent.Hook{normalizeTimeFieldsHook("deletedAt")}
}
