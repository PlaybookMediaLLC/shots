package hooks_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/captureinboundreceipt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func TestTenantScopeForCaptureInboundReceiptIsOptionalStandard(t *testing.T) {
	spec, ok := hooks.TenantScopeForEntity(ent.TypeCaptureInboundReceipt)
	if !ok {
		t.Fatal("expected CaptureInboundReceipt to be tenant-scoped")
	}
	if spec.Kind != hooks.TenantScopeOptionalStandard {
		t.Fatalf("Kind = %v, want TenantScopeOptionalStandard", spec.Kind)
	}
	if spec.Column != "organizationId" {
		t.Fatalf("Column = %q, want organizationId", spec.Column)
	}
}

func TestTenantBoundaryHookOptionalOrgCaptureInboundReceipt(t *testing.T) {
	now := time.Now().UTC()
	newCreate := func(client *ent.Client) *ent.CaptureInboundReceiptCreate {
		return client.CaptureInboundReceipt.Create().
			SetID("rcpt_1").
			SetProvider("resend").
			SetProviderEventID("evt_1").
			SetProviderEmailID("email_1").
			SetRecipientHash("hash_1").
			SetState(captureinboundreceipt.StateIGNORED).
			SetReceivedAt(now).
			SetExpiresAt(now.Add(time.Hour))
	}

	t.Run("fails closed without viewer under Wave 3 privacy", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		err := newCreate(client).Exec(context.Background())
		if !errors.Is(err, privacy.Deny) {
			t.Fatalf("expected privacy.Deny without viewer, got %v", err)
		}
		if len(h.snapshot()) != 0 {
			t.Fatalf("expected denied create not to hit driver, got %d stmts", len(h.snapshot()))
		}
	})

	t.Run("allows omitted organization_id with SystemViewer", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "webhook:inbound-email"})
		if err := newCreate(client).Exec(ctx); err != nil {
			t.Fatalf("expected omitted org_id to succeed with SystemViewer, got %v", err)
		}
		if len(h.snapshot()) == 0 {
			t.Fatal("expected INSERT query to reach driver")
		}
	})

	t.Run("rejects explicit blank organization_id even with SystemViewer", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "webhook:inbound-email"})
		err := newCreate(client).SetOrganizationID("   ").Exec(ctx)
		if !errors.Is(err, hooks.ErrTenantBoundary) {
			t.Fatalf("expected ErrTenantBoundary for explicit blank org_id, got %v", err)
		}
		if len(h.snapshot()) != 0 {
			t.Fatalf("expected blocked create not to hit driver, got %d stmts", len(h.snapshot()))
		}
	})

	t.Run("allows matching TenantViewer organization_id", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a", UserID: "user_1"})
		if err := newCreate(client).SetOrganizationID("org_a").Exec(ctx); err != nil {
			t.Fatalf("expected matching org_id to succeed, got %v", err)
		}
		if len(h.snapshot()) == 0 {
			t.Fatal("expected INSERT query to reach driver")
		}
	})

	t.Run("rejects mismatched TenantViewer organization_id", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a", UserID: "user_1"})
		err := newCreate(client).SetOrganizationID("org_b").Exec(ctx)
		if !errors.Is(err, hooks.ErrTenantBoundary) {
			t.Fatalf("expected ErrTenantBoundary for mismatched org_id, got %v", err)
		}
		if len(h.snapshot()) != 0 {
			t.Fatalf("expected blocked create not to hit driver, got %d stmts", len(h.snapshot()))
		}
	})

	t.Run("rejects omitted organization_id under TenantViewer", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a", UserID: "user_1"})
		err := newCreate(client).Exec(ctx)
		if !errors.Is(err, hooks.ErrTenantBoundary) {
			t.Fatalf("expected ErrTenantBoundary when TenantViewer omits org_id, got %v", err)
		}
		if len(h.snapshot()) != 0 {
			t.Fatalf("expected blocked create not to hit driver, got %d stmts", len(h.snapshot()))
		}
	})

	t.Run("blocks organization_id reassignment and clearing on update", func(t *testing.T) {
		h := &stubSQLHarness{}
		client := newStubClient(t, h)
		ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "webhook:inbound-email"})
		err := client.CaptureInboundReceipt.UpdateOneID("rcpt_1").
			SetOrganizationID("org_b").
			Exec(ctx)
		if !errors.Is(err, hooks.ErrTenantBoundary) {
			t.Fatalf("expected ErrTenantBoundary on org reassignment, got %v", err)
		}
		err = client.CaptureInboundReceipt.UpdateOneID("rcpt_1").
			ClearOrganizationID().
			Exec(ctx)
		if !errors.Is(err, hooks.ErrTenantBoundary) {
			t.Fatalf("expected ErrTenantBoundary on org clear, got %v", err)
		}
		if len(h.snapshot()) != 0 {
			t.Fatalf("expected blocked updates not to hit driver, got %d stmts", len(h.snapshot()))
		}
	})
}
