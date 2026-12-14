package mixin

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func TestTenantMixinStorageKeyAndImmutability(t *testing.T) {
	def := (TenantMixin{}).Fields()
	if len(def) != 1 {
		t.Fatalf("expected 1 field, got %d", len(def))
	}
	d := def[0].Descriptor()
	if d.Name != "organization_id" || d.StorageKey != "organizationId" || !d.Immutable {
		t.Fatalf("unexpected default TenantMixin descriptor: name=%q key=%q immutable=%v", d.Name, d.StorageKey, d.Immutable)
	}

	snake := (TenantMixin{StorageKey: "organization_id"}).Fields()[0].Descriptor()
	if snake.StorageKey != "organization_id" {
		t.Fatalf("expected snake_case storage key organization_id, got %q", snake.StorageKey)
	}
}

func TestOwnerScopedMixinVariants(t *testing.T) {
	def := (OwnerScopedMixin{}).Fields()[0].Descriptor()
	if def.Name != "owner_user_id" || def.StorageKey != "ownerUserId" || !def.Immutable || def.Optional || def.Nillable {
		t.Fatalf("unexpected default OwnerScopedMixin: %+v", def)
	}

	userID := (OwnerScopedMixin{FieldName: "user_id"}).Fields()[0].Descriptor()
	if userID.Name != "user_id" || userID.StorageKey != "userId" || !userID.Immutable {
		t.Fatalf("unexpected user_id OwnerScopedMixin: %+v", userID)
	}

	snakeOpt := (OwnerScopedMixin{StorageKey: "owner_user_id", Optional: true}).Fields()[0].Descriptor()
	if snakeOpt.StorageKey != "owner_user_id" || !snakeOpt.Optional || !snakeOpt.Nillable {
		t.Fatalf("unexpected snake optional OwnerScopedMixin: %+v", snakeOpt)
	}
}

func TestTimeMixinUTCAndStorageKeys(t *testing.T) {
	fields := (TimeMixin{}).Fields()
	if len(fields) != 2 {
		t.Fatalf("expected 2 fields, got %d", len(fields))
	}
	created := fields[0].Descriptor()
	updated := fields[1].Descriptor()
	if created.Name != "created_at" || created.StorageKey != "createdAt" || !created.Immutable {
		t.Fatalf("unexpected created_at descriptor: %+v", created)
	}
	if updated.Name != "updated_at" || updated.StorageKey != "updatedAt" || updated.Immutable {
		t.Fatalf("unexpected updated_at descriptor: %+v", updated)
	}

	defaultFn, ok := created.Default.(func() time.Time)
	if !ok {
		t.Fatalf("expected func() time.Time default, got %T", created.Default)
	}
	if loc := defaultFn().Location(); loc != time.UTC {
		t.Fatalf("expected UTC default timestamp, got %v", loc)
	}

	createOnly := (TimeMixin{CreatedStorageKey: "created_at", CreateOnly: true}).Fields()
	if len(createOnly) != 1 || createOnly[0].Descriptor().StorageKey != "created_at" {
		t.Fatalf("unexpected CreateOnly TimeMixin fields: %d", len(createOnly))
	}
}

func TestSoftDeleteMixinStorageKeyAndAnnotation(t *testing.T) {
	m := SoftDeleteMixin{}
	fields := m.Fields()
	if len(fields) != 1 {
		t.Fatalf("expected 1 field, got %d", len(fields))
	}
	d := fields[0].Descriptor()
	if d.Name != "deleted_at" || d.StorageKey != "deletedAt" || !d.Optional || !d.Nillable {
		t.Fatalf("unexpected SoftDeleteMixin descriptor: %+v", d)
	}

	snake := SoftDeleteMixin{StorageKey: "deleted_at"}
	if snake.Fields()[0].Descriptor().StorageKey != "deleted_at" {
		t.Fatalf("expected deleted_at storage key")
	}
	anns := snake.Annotations()
	if len(anns) != 1 {
		t.Fatalf("expected 1 annotation, got %d", len(anns))
	}
	if sda, ok := anns[0].(SoftDeleteAnnotation); !ok || sda.ColumnName != "deleted_at" || sda.Name() != "ShotsSoftDelete" {
		t.Fatalf("unexpected annotation: %#v", anns[0])
	}
}

type stubMutation struct {
	ent.Mutation
	op         ent.Op
	entityType string
	fields     map[string]ent.Value
	cleared    map[string]bool
}

func (m *stubMutation) Op() ent.Op   { return m.op }
func (m *stubMutation) Type() string { return m.entityType }
func (m *stubMutation) Field(name string) (ent.Value, bool) {
	if m.fields == nil {
		return nil, false
	}
	v, ok := m.fields[name]
	return v, ok
}
func (m *stubMutation) SetField(name string, value ent.Value) error {
	if m.fields == nil {
		m.fields = map[string]ent.Value{}
	}
	m.fields[name] = value
	return nil
}
func (m *stubMutation) FieldCleared(name string) bool {
	return m.cleared != nil && m.cleared[name]
}

func TestImmutableMixinHooks(t *testing.T) {
	passthrough := ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return "ok", nil
	})

	run := func(m ImmutableMixin, ctx context.Context, op ent.Op) error {
		hooks := m.Hooks()
		if len(hooks) != 1 {
			t.Fatalf("expected 1 hook, got %d", len(hooks))
		}
		_, err := hooks[0](passthrough).Mutate(ctx, &stubMutation{op: op, entityType: "AuditLog"})
		return err
	}

	strict := ImmutableMixin{}
	if err := run(strict, context.Background(), ent.OpCreate); err != nil {
		t.Fatalf("OpCreate should succeed: %v", err)
	}
	for _, op := range []ent.Op{ent.OpUpdate, ent.OpUpdateOne, ent.OpDelete, ent.OpDeleteOne} {
		if err := run(strict, context.Background(), op); !errors.Is(err, ErrImmutableEntity) {
			t.Fatalf("strict op=%v: expected ErrImmutableEntity, got %v", op, err)
		}
	}

	retention := ImmutableMixin{AllowRetentionDelete: true}
	if err := run(retention, context.Background(), ent.OpUpdateOne); !errors.Is(err, ErrImmutableEntity) {
		t.Fatalf("retention OpUpdateOne must fail even with retention flag, got %v", err)
	}
	if err := run(retention, tenantctx.WithAuditRetention(context.Background()), ent.OpUpdateOne); !errors.Is(err, ErrImmutableEntity) {
		t.Fatalf("retention OpUpdateOne with audit retention ctx must still fail, got %v", err)
	}
	if err := run(retention, context.Background(), ent.OpDelete); !errors.Is(err, ErrImmutableEntity) {
		t.Fatalf("retention OpDelete without audit retention ctx must fail, got %v", err)
	}
	if err := run(retention, tenantctx.WithAuditRetention(context.Background()), ent.OpDelete); err != nil {
		t.Fatalf("retention OpDelete with audit retention ctx should succeed, got %v", err)
	}

	allowDel := ImmutableMixin{AllowDelete: true}
	if err := run(allowDel, context.Background(), ent.OpUpdate); !errors.Is(err, ErrImmutableEntity) {
		t.Fatalf("AllowDelete OpUpdate must still fail, got %v", err)
	}
	if err := run(allowDel, context.Background(), ent.OpDeleteOne); err != nil {
		t.Fatalf("AllowDelete OpDeleteOne should succeed, got %v", err)
	}
}

func TestTimeMixinHooksNormalizeUTC(t *testing.T) {
	passthrough := ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return "ok", nil
	})
	est := time.FixedZone("EST", -5*3600)
	created := time.Date(2026, 6, 1, 10, 0, 0, 0, est)
	updated := time.Date(2026, 6, 1, 11, 0, 0, 0, est)

	m := TimeMixin{}
	mut := &stubMutation{
		op:         ent.OpCreate,
		entityType: "Campaign",
		fields: map[string]ent.Value{
			"createdAt": created,
			"updatedAt": updated,
		},
	}
	if _, err := m.Hooks()[0](passthrough).Mutate(context.Background(), mut); err != nil {
		t.Fatalf("TimeMixin hook failed: %v", err)
	}
	gotCreated := mut.fields["createdAt"].(time.Time)
	gotUpdated := mut.fields["updatedAt"].(time.Time)
	if gotCreated.Location() != time.UTC || !gotCreated.Equal(created) {
		t.Fatalf("createdAt not normalized to UTC: %v", gotCreated)
	}
	if gotUpdated.Location() != time.UTC || !gotUpdated.Equal(updated) {
		t.Fatalf("updatedAt not normalized to UTC: %v", gotUpdated)
	}
}

func TestTenantMixinHooksAndAnnotations(t *testing.T) {
	passthrough := ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return "ok", nil
	})
	m := TenantMixin{}
	anns := m.Annotations()
	if len(anns) != 1 {
		t.Fatalf("expected 1 annotation, got %d", len(anns))
	}
	if ta, ok := anns[0].(TenantAnnotation); !ok || ta.ColumnName != "organizationId" || ta.Name() != "ShotsTenant" {
		t.Fatalf("unexpected annotation: %#v", anns[0])
	}
	hook := m.Hooks()[0]

	// Missing org on create fails.
	if _, err := hook(passthrough).Mutate(context.Background(), &stubMutation{op: ent.OpCreate, entityType: "Campaign"}); !errors.Is(err, ErrTenantScopeViolation) {
		t.Fatalf("expected ErrTenantScopeViolation on empty org create, got %v", err)
	}
	// Valid org without viewer succeeds (Wave 2 compatibility).
	if _, err := hook(passthrough).Mutate(context.Background(), &stubMutation{
		op: ent.OpCreate, entityType: "Campaign", fields: map[string]ent.Value{"organizationId": "org_1"},
	}); err != nil {
		t.Fatalf("unexpected error with valid org without viewer: %v", err)
	}
	// Matching viewer succeeds; cross-org viewer fails.
	viewerCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_1"})
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpCreate, entityType: "Campaign", fields: map[string]ent.Value{"organizationId": "org_1"},
	}); err != nil {
		t.Fatalf("matching viewer create failed: %v", err)
	}
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpCreate, entityType: "Campaign", fields: map[string]ent.Value{"organizationId": "org_2"},
	}); !errors.Is(err, ErrTenantScopeViolation) {
		t.Fatalf("cross-org viewer create should fail, got %v", err)
	}
	// Reassignment on update fails unless org transfer ctx is active.
	updateMut := &stubMutation{
		op: ent.OpUpdateOne, entityType: "Campaign", fields: map[string]ent.Value{"organizationId": "org_2"},
	}
	if _, err := hook(passthrough).Mutate(viewerCtx, updateMut); !errors.Is(err, ErrTenantScopeViolation) {
		t.Fatalf("org reassignment on update should fail, got %v", err)
	}
	if _, err := hook(passthrough).Mutate(tenantctx.WithOrgTransfer(viewerCtx), updateMut); err != nil {
		t.Fatalf("org reassignment with transfer ctx should succeed, got %v", err)
	}
	// Clearing organization_id fails.
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpUpdateOne, entityType: "Campaign", cleared: map[string]bool{"organizationId": true},
	}); !errors.Is(err, ErrTenantScopeViolation) {
		t.Fatalf("clearing organizationId should fail, got %v", err)
	}
}

func TestOwnerScopedMixinHooksAndAnnotations(t *testing.T) {
	passthrough := ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return "ok", nil
	})
	m := OwnerScopedMixin{}
	anns := m.Annotations()
	if len(anns) != 1 {
		t.Fatalf("expected 1 annotation, got %d", len(anns))
	}
	if oa, ok := anns[0].(OwnerAnnotation); !ok || oa.FieldName != "owner_user_id" || oa.ColumnName != "ownerUserId" || oa.Name() != "ShotsOwnerScoped" {
		t.Fatalf("unexpected annotation: %#v", anns[0])
	}
	hook := m.Hooks()[0]

	if _, err := hook(passthrough).Mutate(context.Background(), &stubMutation{op: ent.OpCreate, entityType: "VoiceNote"}); !errors.Is(err, ErrOwnerScopeViolation) {
		t.Fatalf("missing owner on required create should fail, got %v", err)
	}
	viewerCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_1", UserID: "user_1"})
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpCreate, entityType: "VoiceNote", fields: map[string]ent.Value{"ownerUserId": "user_2"},
	}); !errors.Is(err, ErrOwnerScopeViolation) {
		t.Fatalf("cross-user owner create should fail, got %v", err)
	}
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpCreate, entityType: "VoiceNote", fields: map[string]ent.Value{"ownerUserId": "user_1"},
	}); err != nil {
		t.Fatalf("matching owner create failed: %v", err)
	}
	if _, err := hook(passthrough).Mutate(viewerCtx, &stubMutation{
		op: ent.OpUpdateOne, entityType: "VoiceNote", fields: map[string]ent.Value{"ownerUserId": "user_2"},
	}); !errors.Is(err, ErrOwnerScopeViolation) {
		t.Fatalf("owner reassignment on update should fail, got %v", err)
	}
	if _, err := hook(passthrough).Mutate(tenantctx.WithOrgTransfer(viewerCtx), &stubMutation{
		op: ent.OpUpdateOne, entityType: "VoiceNote", fields: map[string]ent.Value{"ownerUserId": "user_2"},
	}); err != nil {
		t.Fatalf("owner reassignment with transfer ctx should succeed, got %v", err)
	}
}
