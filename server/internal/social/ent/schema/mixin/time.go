package mixin

import (
	"context"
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

// Hooks normalizes caller-supplied created_at and updated_at values to UTC so
// Prisma timestamp(3) columns always store UTC wall clocks regardless of caller location.
func (m SocialTimeMixin) Hooks() []ent.Hook {
	fields := []string{"createdAt"}
	if !m.CreateOnly {
		fields = append(fields, "updatedAt")
	}
	return []ent.Hook{normalizeTimeFieldsHook(fields...)}
}

func normalizeTimeFieldsHook(names ...string) ent.Hook {
	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
				for _, name := range names {
					raw, ok := m.Field(name)
					if !ok {
						continue
					}
					switch v := raw.(type) {
					case time.Time:
						if v.Location() != time.UTC {
							if err := m.SetField(name, v.UTC()); err != nil {
								return nil, err
							}
						}
					case *time.Time:
						if v != nil && v.Location() != time.UTC {
							utc := v.UTC()
							if err := m.SetField(name, utc); err != nil {
								return nil, err
							}
						}
					}
				}
			}
			return next.Mutate(ctx, m)
		})
	}
}
