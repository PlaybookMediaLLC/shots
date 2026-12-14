package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

// SocialSoftDeleteMixin adds the Prisma-compatible soft-delete timestamp column
// deleted_at (StorageKey "deletedAt", optional and nillable).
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
