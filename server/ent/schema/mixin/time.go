package mixin

import (
	"context"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	entmixin "entgo.io/ent/schema/mixin"
)

func nowUTC() time.Time {
	return time.Now().UTC()
}

// TimeMixin adds canonical UTC created_at and updated_at timestamp fields.
// By default it uses camelCase StorageKey("createdAt") / StorageKey("updatedAt")
// to match platform Prisma tables; snake_case tables can override
// CreatedStorageKey / UpdatedStorageKey.
type TimeMixin struct {
	entmixin.Schema
	// CreatedStorageKey overrides the SQL column name for created_at.
	// Defaults to "createdAt".
	CreatedStorageKey string
	// UpdatedStorageKey overrides the SQL column name for updated_at.
	// Defaults to "updatedAt".
	UpdatedStorageKey string
	// CreateOnly omits updated_at for append-only / immutable tables.
	CreateOnly bool
}

// CreatedColumnName returns the resolved SQL column name for created_at.
func (m TimeMixin) CreatedColumnName() string {
	if m.CreatedStorageKey != "" {
		return m.CreatedStorageKey
	}
	return "createdAt"
}

// UpdatedColumnName returns the resolved SQL column name for updated_at.
func (m TimeMixin) UpdatedColumnName() string {
	if m.UpdatedStorageKey != "" {
		return m.UpdatedStorageKey
	}
	return "updatedAt"
}

// Fields of TimeMixin.
func (m TimeMixin) Fields() []ent.Field {
	created := field.Time("created_at").
		StorageKey(m.CreatedColumnName()).
		Default(nowUTC).
		Immutable()
	if m.CreateOnly {
		return []ent.Field{created}
	}
	updated := field.Time("updated_at").
		StorageKey(m.UpdatedColumnName()).
		Default(nowUTC).
		UpdateDefault(nowUTC)
	return []ent.Field{created, updated}
}

// Hooks of TimeMixin enforces UTC normalization on created_at and updated_at
// whenever set on Create, Update, or UpdateOne mutations.
func (m TimeMixin) Hooks() []ent.Hook {
	createdCol := m.CreatedColumnName()
	updatedCol := m.UpdatedColumnName()
	createOnly := m.CreateOnly
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, mut ent.Mutation) (ent.Value, error) {
				if mut.Op().Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
					if err := normalizeMutationTimeUTC(mut, createdCol, "created_at"); err != nil {
						return nil, err
					}
					if !createOnly {
						if err := normalizeMutationTimeUTC(mut, updatedCol, "updated_at"); err != nil {
							return nil, err
						}
					}
				}
				return next.Mutate(ctx, mut)
			})
		},
	}
}

func normalizeMutationTimeUTC(mut ent.Mutation, names ...string) error {
	for _, name := range names {
		if name == "" {
			continue
		}
		v, ok := mut.Field(name)
		if !ok {
			continue
		}
		ts, ok := v.(time.Time)
		if !ok {
			continue
		}
		if ts.Location() != time.UTC {
			if err := mut.SetField(name, ts.UTC()); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}
