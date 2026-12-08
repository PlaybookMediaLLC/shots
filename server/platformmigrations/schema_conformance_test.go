package platformmigrations

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/jackc/pgx/v5/pgconn"
)

func assertPgSQLState(t *testing.T, err error, wantState, label string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected PostgreSQL SQLSTATE %s, got nil error", label, wantState)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != wantState {
		t.Fatalf("%s: expected PostgreSQL SQLSTATE %s, got %v", label, wantState, err)
	}
}

// TestSchemaConformanceDataPreservationAndConstraints verifies against a real
// PostgreSQL database (when PLATFORM_MIGRATION_TEST_DATABASE_URL is set) that:
//  1. Migrations apply cleanly and idempotently while preserving seeded records.
//  2. Critical PostgreSQL CHECK and UNIQUE invariants (credit non-negativity and
//     upper bound, duplicate credit reference, billing event idempotency, and
//     one workspace_deletion row per org) actively reject invalid writes with the
//     exact expected SQLSTATE (23514 CHECK / 23505 UNIQUE).
func TestSchemaConformanceDataPreservationAndConstraints(t *testing.T) {
	databaseURL := os.Getenv("PLATFORM_MIGRATION_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set PLATFORM_MIGRATION_TEST_DATABASE_URL to verify live PostgreSQL schema conformance")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := Apply(ctx, db.SQL); err != nil {
		t.Fatalf("initial migration apply failed: %v", err)
	}

	requiredTables := []string{
		"user",
		"session",
		"organization",
		"member",
		"workspace_deletion",
		"workspace_entitlement",
		"billing_entitlement_event",
		"workspace_credit_grant",
		"scheduled_post",
		"publication_attempt",
		"audit_log",
		"campaign",
		"campaign_post",
		"release",
		"content_draft",
		"permission_group",
	}
	for _, tbl := range requiredTables {
		var exists bool
		if err := db.SQL.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, `public."`+tbl+`"`).Scan(&exists); err != nil {
			t.Fatalf("table check %s: %v", tbl, err)
		}
		if !exists {
			t.Fatalf("required table %q missing after Apply", tbl)
		}
	}

	const orgID = "org_mig_conformance_test"
	const userID = "usr_mig_conformance_test"
	t.Cleanup(func() {
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM workspace_deletion WHERE "organizationId" = $1`, orgID)
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM billing_entitlement_event WHERE "organizationId" = $1`, orgID)
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM workspace_credit_grant WHERE "organizationId" = $1`, orgID)
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM organization WHERE id = $1`, orgID)
		_, _ = db.SQL.ExecContext(context.Background(), `DELETE FROM "user" WHERE id = $1`, userID)
	})

	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO "user" (id, name, email, "emailVerified", "createdAt", "updatedAt")
		VALUES ($1, 'Migration User', 'mig-conformance@example.test', true, now(), now())
		ON CONFLICT (id) DO NOTHING
	`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO organization (id, name, slug, "createdAt")
		VALUES ($1, 'Migration Test Org', 'mig-conformance-test', now())
		ON CONFLICT (id) DO NOTHING
	`, orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_credit_grant (id, "organizationId", provider, reference, credits, remaining, "createdAt")
		VALUES ('grant_mig_1', $1, 'stripe', 'cs_mig_ref_1', 500, 500, now())
		ON CONFLICT (provider, reference) DO NOTHING
	`, orgID); err != nil {
		t.Fatalf("seed credit grant: %v", err)
	}

	// Re-apply all migrations and prove seeded data survives untouched
	if err := Apply(ctx, db.SQL); err != nil {
		t.Fatalf("repeat migration apply failed: %v", err)
	}
	var remaining int
	if err := db.SQL.QueryRowContext(ctx, `SELECT remaining FROM workspace_credit_grant WHERE id = 'grant_mig_1'`).Scan(&remaining); err != nil {
		t.Fatalf("seeded credit grant lost after repeat Apply: %v", err)
	}
	if remaining != 500 {
		t.Fatalf("expected seeded remaining=500, got %d", remaining)
	}

	// INV-05 CHECK (SQLSTATE 23514): remaining < 0 rejected
	_, err = db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_credit_grant (id, "organizationId", provider, reference, credits, remaining, "createdAt")
		VALUES ('grant_neg', $1, 'stripe', 'cs_mig_neg', 100, -1, now())
	`, orgID)
	assertPgSQLState(t, err, "23514", "INV-05 negative remaining")

	// INV-05 CHECK (SQLSTATE 23514): remaining > credits rejected
	_, err = db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_credit_grant (id, "organizationId", provider, reference, credits, remaining, "createdAt")
		VALUES ('grant_over', $1, 'stripe', 'cs_mig_over', 100, 101, now())
	`, orgID)
	assertPgSQLState(t, err, "23514", "INV-05 remaining > credits")

	// INV-04 UNIQUE (SQLSTATE 23505): duplicate (provider, reference) credit grant rejected
	_, err = db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_credit_grant (id, "organizationId", provider, reference, credits, remaining, "createdAt")
		VALUES ('grant_dup', $1, 'stripe', 'cs_mig_ref_1', 500, 500, now())
	`, orgID)
	assertPgSQLState(t, err, "23505", "INV-04 duplicate credit grant")

	// INV-04 UNIQUE (SQLSTATE 23505): duplicate (provider, eventId) billing_entitlement_event rejected
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO billing_entitlement_event (id, "organizationId", provider, "eventId", "eventType", "entitlementVersion", "createdAt")
		VALUES ('bee_mig_1', $1, 'stripe', 'evt_mig_1', 'customer.subscription.updated', 1, now())
		ON CONFLICT (provider, "eventId") DO NOTHING
	`, orgID); err != nil {
		t.Fatalf("seed billing_entitlement_event: %v", err)
	}
	_, err = db.SQL.ExecContext(ctx, `
		INSERT INTO billing_entitlement_event (id, "organizationId", provider, "eventId", "eventType", "entitlementVersion", "createdAt")
		VALUES ('bee_mig_2', $1, 'stripe', 'evt_mig_1', 'customer.subscription.updated', 2, now())
	`, orgID)
	assertPgSQLState(t, err, "23505", "INV-04 duplicate billing_entitlement_event")

	// INV-14 UNIQUE (SQLSTATE 23505): duplicate workspace_deletion per organization rejected
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_deletion (id, "organizationId", "requestedByUserId", status, "scheduledFor", "createdAt", "updatedAt")
		VALUES ('wdel_mig_1', $1, $2, 'PENDING', now() + interval '7 days', now(), now())
		ON CONFLICT ("organizationId") DO NOTHING
	`, orgID, userID); err != nil {
		t.Fatalf("seed workspace_deletion: %v", err)
	}
	_, err = db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_deletion (id, "organizationId", "requestedByUserId", status, "scheduledFor", "createdAt", "updatedAt")
		VALUES ('wdel_mig_2', $1, $2, 'PENDING', now() + interval '7 days', now(), now())
	`, orgID, userID)
	assertPgSQLState(t, err, "23505", "INV-14 duplicate workspace_deletion")
}
