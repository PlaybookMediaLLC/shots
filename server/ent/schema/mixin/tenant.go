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

// ErrTenantScopeViolation is returned when a mutation omits organization_id,
// violates the active TenantViewer boundary, or attempts to reassign/clear
// organization_id outside an authorized org transfer.
var ErrTenantScopeViolation = errors.New("mixin: tenant scope violation")

// TenantAnnotation records the SQL column name of a schema's organization_id
// field for runtime hooks and interceptors.
type TenantAnnotation struct {
	ColumnName string
}

// Name implements schema.Annotation.
func (TenantAnnotation) Name() string {
	return "ShotsTenant"
}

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

// Annotations of TenantMixin.
func (m TenantMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{
		TenantAnnotation{ColumnName: m.ColumnName()},
	}
}

// Fields of TenantMixin.
func (m TenantMixin) Fields() []ent.Field {
	return []ent.Field{
		field.String("organization_id").
			StorageKey(m.ColumnName()).
			Immutable(),
	}
}

// Hooks of TenantMixin enforces non-empty organization_id on create, matches
// against TenantViewer.OrganizationID when a tenant viewer is present in ctx,
// and blocks mutating or clearing organization_id on update unless
// tenantctx.IsOrgTransfer(ctx) is active.
func (m TenantMixin) Hooks() []ent.Hook {
	col := m.ColumnName()
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, mut ent.Mutation) (ent.Value, error) {
				op := mut.Op()
				switch {
				case op.Is(ent.OpCreate):
					orgID, ok := readStringField(mut, col, "organization_id")
					if !ok || strings.TrimSpace(orgID) == "" {
						return nil, fmt.Errorf("%w: %s requires non-empty organization_id", ErrTenantScopeViolation, mut.Type())
					}
					if viewer, hasViewer := tenantctx.FromContext(ctx); hasViewer && viewer.IsTenant() {
						if viewer.OrganizationID() == "" || orgID != viewer.OrganizationID() {
							return nil, fmt.Errorf("%w: %s organization_id does not match active tenant viewer", ErrTenantScopeViolation, mut.Type())
						}
					}
				case op.Is(ent.OpUpdate | ent.OpUpdateOne):
					if !tenantctx.IsOrgTransfer(ctx) && hasOrClearedField(mut, col, "organization_id") {
						return nil, fmt.Errorf("%w: %s organization_id cannot be reassigned or cleared", ErrTenantScopeViolation, mut.Type())
					}
				}
				return next.Mutate(ctx, mut)
			})
		},
	}
}

func readStringField(mut ent.Mutation, names ...string) (string, bool) {
	for _, name := range names {
		if name == "" {
			continue
		}
		v, ok := mut.Field(name)
		if !ok {
			continue
		}
		s, ok := v.(string)
		return s, ok
	}
	return "", false
}

func hasOrClearedField(mut ent.Mutation, names ...string) bool {
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, ok := mut.Field(name); ok {
			return true
		}
		if mut.FieldCleared(name) {
			return true
		}
	}
	return false
}
