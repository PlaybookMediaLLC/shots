package mixin

import (
	"entgo.io/ent"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	entmixin "entgo.io/ent/schema/mixin"
)

// SoftDeleteAnnotation marks a schema as soft-deletable and records the SQL
// column name of its deleted_at timestamp for runtime hooks and interceptors.
type SoftDeleteAnnotation struct {
	ColumnName string
}

// Name implements schema.Annotation.
func (SoftDeleteAnnotation) Name() string {
	return "ShotsSoftDelete"
}

// SoftDeleteMixin adds the nullable deleted_at column used by soft-deletable
// platform schemas. By default it uses StorageKey("deletedAt") to match
// platform camelCase tables (VoiceNote, ScheduledPost, SocialSet, etc.);
// snake_case tables (such as DocSyncItem) can set StorageKey: "deleted_at".
//
// Runtime delete-to-update hooks and traversal interceptors (respecting
// tenantctx.IsSkipSoftDelete / tenantctx.IsIncludeSoftDeleted) live in
// internal/database/hooks and internal/database/interceptors so ent/schema/mixin
// remains free of generated ent import cycles.
type SoftDeleteMixin struct {
	entmixin.Schema
	// StorageKey overrides the SQL column name for deleted_at.
	// Defaults to "deletedAt".
	StorageKey string
}

// ColumnName returns the resolved SQL column name for deleted_at.
func (m SoftDeleteMixin) ColumnName() string {
	if m.StorageKey != "" {
		return m.StorageKey
	}
	return "deletedAt"
}

// Annotations of SoftDeleteMixin.
func (m SoftDeleteMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{
		SoftDeleteAnnotation{ColumnName: m.ColumnName()},
	}
}

// Fields of SoftDeleteMixin.
func (m SoftDeleteMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("deleted_at").
			StorageKey(m.ColumnName()).
			Optional().
			Nillable(),
	}
}
