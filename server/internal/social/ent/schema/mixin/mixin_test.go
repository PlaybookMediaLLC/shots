package mixin_test

import (
	"testing"
	"time"

	socialmixin "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/schema/mixin"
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
