package mixin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent"
	socialmixin "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func TestSocialOrgMixinDefaultsAndVariants(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		m              socialmixin.SocialOrgMixin
		wantName       string
		wantStorageKey string
		wantOptional   bool
		wantNillable   bool
		wantImmutable  bool
	}{
		{
			name:           "zero value defaults to organization_id/organizationId",
			m:              socialmixin.SocialOrgMixin{},
			wantName:       "organization_id",
			wantStorageKey: "organizationId",
		},
		{
			name:           "NewSocialOrgMixin",
			m:              socialmixin.NewSocialOrgMixin(),
			wantName:       "organization_id",
			wantStorageKey: "organizationId",
		},
		{
			name:           "NewShortOrgMixin",
			m:              socialmixin.NewShortOrgMixin(),
			wantName:       "org_id",
			wantStorageKey: "orgId",
		},
		{
			name:           "FieldName org_id infers orgId storage key",
			m:              socialmixin.SocialOrgMixin{FieldName: "org_id"},
			wantName:       "org_id",
			wantStorageKey: "orgId",
		},
		{
			name:           "NewOptionalSocialOrgMixin",
			m:              socialmixin.NewOptionalSocialOrgMixin(),
			wantName:       "organization_id",
			wantStorageKey: "organizationId",
			wantOptional:   true,
			wantNillable:   true,
		},
		{
			name:           "Immutable org mixin",
			m:              socialmixin.SocialOrgMixin{Immutable: true},
			wantName:       "organization_id",
			wantStorageKey: "organizationId",
			wantImmutable:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fields := tc.m.Fields()
			if len(fields) != 1 {
				t.Fatalf("got %d fields, want 1", len(fields))
			}
			desc := fields[0].Descriptor()
			if desc.Name != tc.wantName {
				t.Errorf("field name = %q, want %q", desc.Name, tc.wantName)
			}
			if desc.StorageKey != tc.wantStorageKey {
				t.Errorf("storage key = %q, want %q", desc.StorageKey, tc.wantStorageKey)
			}
			if desc.Optional != tc.wantOptional {
				t.Errorf("optional = %v, want %v", desc.Optional, tc.wantOptional)
			}
			if desc.Nillable != tc.wantNillable {
				t.Errorf("nillable = %v, want %v", desc.Nillable, tc.wantNillable)
			}
			if desc.Immutable != tc.wantImmutable {
				t.Errorf("immutable = %v, want %v", desc.Immutable, tc.wantImmutable)
			}
		})
	}
}

func TestSocialTimeMixin(t *testing.T) {
	t.Parallel()

	t.Run("default created_at and updated_at in UTC", func(t *testing.T) {
		t.Parallel()
		fields := (socialmixin.SocialTimeMixin{}).Fields()
		if len(fields) != 2 {
			t.Fatalf("got %d fields, want 2", len(fields))
		}
		created := fields[0].Descriptor()
		if created.Name != "created_at" || created.StorageKey != "createdAt" || !created.Immutable || created.Optional || created.Nillable {
			t.Fatalf("unexpected created_at descriptor: %+v", created)
		}
		createdFn, ok := created.Default.(func() time.Time)
		if !ok {
			t.Fatalf("created_at Default is %T, want func() time.Time", created.Default)
		}
		if got := createdFn(); got.Location() != time.UTC {
			t.Errorf("created_at default location = %v, want UTC", got.Location())
		}

		updated := fields[1].Descriptor()
		if updated.Name != "updated_at" || updated.StorageKey != "updatedAt" || updated.Immutable || updated.Optional || updated.Nillable {
			t.Fatalf("unexpected updated_at descriptor: %+v", updated)
		}
		updatedFn, ok := updated.Default.(func() time.Time)
		if !ok {
			t.Fatalf("updated_at Default is %T, want func() time.Time", updated.Default)
		}
		if got := updatedFn(); got.Location() != time.UTC {
			t.Errorf("updated_at default location = %v, want UTC", got.Location())
		}
		updateDefFn, ok := updated.UpdateDefault.(func() time.Time)
		if !ok {
			t.Fatalf("updated_at UpdateDefault is %T, want func() time.Time", updated.UpdateDefault)
		}
		if got := updateDefFn(); got.Location() != time.UTC {
			t.Errorf("updated_at UpdateDefault location = %v, want UTC", got.Location())
		}
	})

	t.Run("optional updated_at for Integration-style schema", func(t *testing.T) {
		t.Parallel()
		fields := (socialmixin.SocialTimeMixin{OptionalUpdatedAt: true}).Fields()
		if len(fields) != 2 {
			t.Fatalf("got %d fields, want 2", len(fields))
		}
		updated := fields[1].Descriptor()
		if !updated.Optional || !updated.Nillable {
			t.Fatalf("expected optional+nillable updated_at, got %+v", updated)
		}
	})

	t.Run("create-only for Announcement-style schema", func(t *testing.T) {
		t.Parallel()
		fields := (socialmixin.SocialTimeMixin{CreateOnly: true}).Fields()
		if len(fields) != 1 {
			t.Fatalf("got %d fields, want 1", len(fields))
		}
		if fields[0].Descriptor().Name != "created_at" {
			t.Fatalf("got %q, want created_at", fields[0].Descriptor().Name)
		}
	})
}

func TestSocialSoftDeleteMixin(t *testing.T) {
	t.Parallel()

	fields := (socialmixin.SocialSoftDeleteMixin{}).Fields()
	if len(fields) != 1 {
		t.Fatalf("got %d fields, want 1", len(fields))
	}
	desc := fields[0].Descriptor()
	if desc.Name != "deleted_at" {
		t.Errorf("field name = %q, want deleted_at", desc.Name)
	}
	if desc.StorageKey != "deletedAt" {
		t.Errorf("storage key = %q, want deletedAt", desc.StorageKey)
	}
	if !desc.Optional || !desc.Nillable {
		t.Errorf("expected optional and nillable deleted_at, got optional=%v nillable=%v", desc.Optional, desc.Nillable)
	}
}

type fakeMutation struct {
	op       ent.Op
	typ      string
	fields   map[string]any
	old      map[string]any
	cleared  map[string]bool
	oldCalls int
}

func (m *fakeMutation) Op() ent.Op                          { return m.op }
func (m *fakeMutation) Type() string                        { return m.typ }
func (m *fakeMutation) Fields() []string                    { return nil }
func (m *fakeMutation) Field(name string) (ent.Value, bool) { v, ok := m.fields[name]; return v, ok }
func (m *fakeMutation) OldField(_ context.Context, name string) (ent.Value, error) {
	m.oldCalls++
	return m.old[name], nil
}
func (m *fakeMutation) SetField(name string, v ent.Value) error {
	if m.fields == nil {
		m.fields = map[string]any{}
	}
	m.fields[name] = v
	return nil
}
func (m *fakeMutation) AddedFields() []string               { return nil }
func (m *fakeMutation) AddedField(string) (ent.Value, bool) { return nil, false }
func (m *fakeMutation) AddField(string, ent.Value) error    { return nil }
func (m *fakeMutation) ClearedFields() []string             { return nil }
func (m *fakeMutation) FieldCleared(name string) bool       { return m.cleared[name] }
func (m *fakeMutation) ClearField(string) error             { return nil }
func (m *fakeMutation) ResetField(string) error             { return nil }
func (m *fakeMutation) AddedEdges() []string                { return nil }
func (m *fakeMutation) AddedIDs(string) []ent.Value         { return nil }
func (m *fakeMutation) RemovedEdges() []string              { return nil }
func (m *fakeMutation) RemovedIDs(string) []ent.Value       { return nil }
func (m *fakeMutation) ClearedEdges() []string              { return nil }
func (m *fakeMutation) EdgeCleared(string) bool             { return false }
func (m *fakeMutation) ClearEdge(string) error              { return nil }
func (m *fakeMutation) ResetEdge(string) error              { return nil }

func runMixinHooks(ctx context.Context, hks []ent.Hook, m ent.Mutation) error {
	var mut ent.Mutator = ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return nil, nil
	})
	for i := len(hks) - 1; i >= 0; i-- {
		mut = hks[i](mut)
	}
	_, err := mut.Mutate(ctx, m)
	return err
}

func TestSocialOrgMixinHooks(t *testing.T) {
	t.Parallel()

	orgMixin := socialmixin.NewSocialOrgMixin()
	shortMixin := socialmixin.NewShortOrgMixin()

	// Create rejects blank organizationId.
	err := runMixinHooks(context.Background(), orgMixin.Hooks(), &fakeMutation{
		op:     ent.OpCreate,
		typ:    "Post",
		fields: map[string]any{"organizationId": "  "},
	})
	if !errors.Is(err, socialmixin.ErrEmptySocialOrgID) {
		t.Fatalf("expected ErrEmptySocialOrgID, got %v", err)
	}

	// Create with TenantViewer enforces SocialOrganizationID on orgId too.
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_A",
		SocialOrganizationID: "soc_A",
	})
	err = runMixinHooks(ctxA, shortMixin.Hooks(), &fakeMutation{
		op:     ent.OpCreate,
		typ:    "Tags",
		fields: map[string]any{"orgId": "soc_B"},
	})
	if !errors.Is(err, socialmixin.ErrSocialTenantMismatch) {
		t.Fatalf("expected ErrSocialTenantMismatch on orgId, got %v", err)
	}

	// UpdateOne blocks cross-org reassignment, allows same-org update, and skips OldField when untouched.
	reassign := &fakeMutation{
		op:     ent.OpUpdateOne,
		typ:    "Post",
		fields: map[string]any{"organizationId": "soc_B"},
		old:    map[string]any{"organizationId": "soc_A"},
	}
	if err := runMixinHooks(context.Background(), orgMixin.Hooks(), reassign); !errors.Is(err, socialmixin.ErrCrossOrgReassignment) {
		t.Fatalf("expected ErrCrossOrgReassignment, got %v", err)
	}

	untouched := &fakeMutation{
		op:     ent.OpUpdateOne,
		typ:    "Post",
		fields: map[string]any{"content": "updated"},
		old:    map[string]any{"organizationId": "soc_A"},
	}
	if err := runMixinHooks(context.Background(), orgMixin.Hooks(), untouched); err != nil {
		t.Fatalf("unexpected error on untouched org field: %v", err)
	}
	if untouched.oldCalls != 0 {
		t.Fatalf("expected 0 OldField calls when org field is not mutated, got %d", untouched.oldCalls)
	}
}

func TestSocialTimeAndSoftDeleteMixinUTCHooks(t *testing.T) {
	t.Parallel()

	pst := time.FixedZone("PST", -8*3600)
	nonUTC := time.Date(2026, 8, 1, 9, 0, 0, 0, pst)

	m := &fakeMutation{
		op: ent.OpCreate,
		fields: map[string]any{
			"createdAt": nonUTC,
			"updatedAt": nonUTC,
			"deletedAt": nonUTC,
		},
	}
	hks := append((socialmixin.SocialTimeMixin{}).Hooks(), (socialmixin.SocialSoftDeleteMixin{}).Hooks()...)
	if err := runMixinHooks(context.Background(), hks, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, k := range []string{"createdAt", "updatedAt", "deletedAt"} {
		got, ok := m.fields[k].(time.Time)
		if !ok || got.Location() != time.UTC || !got.Equal(nonUTC) {
			t.Errorf("%s not normalized to UTC: %v (%v)", k, got, got.Location())
		}
	}
}
