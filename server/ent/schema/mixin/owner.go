package mixin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"entgo.io/ent"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	entmixin "entgo.io/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// ErrOwnerScopeViolation is returned when a mutation violates owner scoping or
// attempts to reassign or clear an immutable owner column outside an authorized
// transfer context.
var ErrOwnerScopeViolation = errors.New("mixin: owner scope violation")

// OwnerAnnotation records the field and SQL column names for an owner-scoped
// schema.
type OwnerAnnotation struct {
	FieldName  string
	ColumnName string
}

// Name implements schema.Annotation.
func (OwnerAnnotation) Name() string {
	return "ShotsOwnerScoped"
}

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

// Annotations of OwnerScopedMixin.
func (m OwnerScopedMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{
		OwnerAnnotation{
			FieldName:  m.ResolvedFieldName(),
			ColumnName: m.ColumnName(),
		},
	}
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

// Hooks of OwnerScopedMixin enforces owner presence on required schemas,
// matches against TenantViewer.UserID when a tenant viewer with a user ID is
// present, and blocks mutating or clearing the owner field on update unless
// tenantctx.IsOrgTransfer(ctx) is active.
func (m OwnerScopedMixin) Hooks() []ent.Hook {
	fieldName := m.ResolvedFieldName()
	colName := m.ColumnName()
	optional := m.Optional
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, mut ent.Mutation) (ent.Value, error) {
				op := mut.Op()
				switch {
				case op.Is(ent.OpCreate):
					ownerID, ok := readStringField(mut, colName, fieldName)
					if !ok || strings.TrimSpace(ownerID) == "" {
						if !optional {
							return nil, fmt.Errorf("%w: %s requires non-empty %s", ErrOwnerScopeViolation, mut.Type(), fieldName)
						}
					} else if !tenantctx.IsOrgTransfer(ctx) {
						if viewer, hasViewer := tenantctx.FromContext(ctx); hasViewer && viewer.IsTenant() && viewer.UserID() != "" {
							if ownerID != viewer.UserID() {
								return nil, fmt.Errorf("%w: %s %s does not match active tenant viewer", ErrOwnerScopeViolation, mut.Type(), fieldName)
							}
						}
					}
				case op.Is(ent.OpUpdate | ent.OpUpdateOne):
					if !tenantctx.IsOrgTransfer(ctx) && hasOrClearedField(mut, colName, fieldName) {
						return nil, fmt.Errorf("%w: %s %s cannot be reassigned or cleared", ErrOwnerScopeViolation, mut.Type(), fieldName)
					}
				}
				return next.Mutate(ctx, mut)
			})
		},
	}
}
