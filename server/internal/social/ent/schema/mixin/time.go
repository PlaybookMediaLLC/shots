package mixin

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

func nowUTC() time.Time { return time.Now().UTC() }

// SocialTimeMixin adds Prisma-compatible UTC timestamp fields:
//   - created_at (StorageKey "createdAt", immutable, UTC default)
//   - updated_at (StorageKey "updatedAt", UTC default + update default)
//
// Set OptionalUpdatedAt for schemas whose Prisma column is nullable (e.g. Integration).
// Set CreateOnly for append-only schemas without an updatedAt column (e.g. Announcement).
type SocialTimeMixin struct {
	mixin.Schema
	OptionalUpdatedAt bool
	CreateOnly        bool
}

// Fields of the SocialTimeMixin.
func (m SocialTimeMixin) Fields() []ent.Field {
	created := field.Time("created_at").
		StorageKey("createdAt").
		Default(nowUTC).
		Immutable()

	if m.CreateOnly {
		return []ent.Field{created}
	}

	updated := field.Time("updated_at").
		StorageKey("updatedAt").
		Default(nowUTC).
		UpdateDefault(nowUTC)
	if m.OptionalUpdatedAt {
		updated = updated.Optional().Nillable()
	}

	return []ent.Field{created, updated}
}
