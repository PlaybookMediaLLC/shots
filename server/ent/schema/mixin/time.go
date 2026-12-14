package mixin

import (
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
