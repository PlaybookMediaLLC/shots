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
}

func (m stubMutation) Op() ent.Op   { return m.op }
func (m stubMutation) Type() string { return m.entityType }

func TestImmutableMixinHooks(t *testing.T) {
	passthrough := ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
		return "ok", nil
	})

	run := func(m ImmutableMixin, ctx context.Context, op ent.Op) error {
		hooks := m.Hooks()
		if len(hooks) != 1 {
			t.Fatalf("expected 1 hook, got %d", len(hooks))
		}
		_, err := hooks[0](passthrough).Mutate(ctx, stubMutation{op: op, entityType: "AuditLog"})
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
