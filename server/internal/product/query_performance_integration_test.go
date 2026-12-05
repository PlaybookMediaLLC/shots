package product

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/lucsky/cuid"
)

func openQueryPerfDB(t *testing.T) *database.Database {
	t.Helper()
	databaseURL := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var databaseName string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil || !strings.Contains(databaseName, "test") {
		t.Fatalf("refusing database %q: %v", databaseName, err)
	}
	return db
}

func hotBudget(name string, maxQueries int) dbtest.QueryBudget {
	return dbtest.QueryBudget{
		Name:             name,
		MaxQueries:       maxQueries,
		MaxDuplicates:    2,
		MaxTotalDuration: 500 * time.Millisecond,
		MaxSingleQuery:   200 * time.Millisecond,
	}
}

// TestHotQueriesEnforceQueryCountNPlusOneAndLatencyBudgets guards the platform's
// highest-traffic read paths against N+1 query regressions, unbounded fan-out,
// and slow SQL statements by running each endpoint with 2 seeded records and
// again with 12 seeded records, asserting strict upper bounds, growing result
// counts, and O(1) query-count invariance.
func TestHotQueriesEnforceQueryCountNPlusOneAndLatencyBudgets(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := context.Background()

	id := cuid.New()
	userID, orgID, sessionID := "qperf_user_"+id, "qperf_org_"+id, "qperf_sess_"+id
	extraOrgIDs := []string{}
	for _, fixture := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'Perf Owner',$2,true,now(),now())`, []any{userID, "qperf-" + id + "@example.test"}},
		{`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,'Perf Workspace',$2,now())`, []any{orgID, "qperf-" + id}},
		{`INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, []any{sessionID, "qperf_tok_" + id, userID, orgID}},
		{`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'owner',now())`, []any{"qperf_mem_" + id, orgID, userID}},
	} {
		if _, err := db.SQL.ExecContext(ctx, fixture.query, fixture.args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, extraOrg := range extraOrgIDs {
			_, _ = db.SQL.ExecContext(ctx, `DELETE FROM organization WHERE id=$1`, extraOrg)
		}
		_, _ = db.SQL.ExecContext(ctx, `DELETE FROM organization WHERE id=$1`, orgID)
		_, _ = db.SQL.ExecContext(ctx, `DELETE FROM "user" WHERE id=$1`, userID)
	})

	recordedClient, recorder := dbtest.NewRecordedClient(db)
	repo := NewConfiguration(recordedClient)
	subscribe(t, ctx, repo, orgID, "pro")
	actor := Actor{OrganizationID: orgID, UserID: userID, SessionID: sessionID, RequestID: "qperf_req_" + id}

	seedExtraWorkspaces := func(start, count int) {
		t.Helper()
		for i := start; i < start+count; i++ {
			extraOrg := fmt.Sprintf("qperf_org_%s_%02d", id, i)
			extraOrgIDs = append(extraOrgIDs, extraOrg)
			if _, err := db.SQL.ExecContext(ctx,
				`INSERT INTO organization (id,name,slug,"createdAt") VALUES ($1,$2,$3,now())`,
				extraOrg, fmt.Sprintf("Perf Workspace %02d", i), fmt.Sprintf("qperf-%s-%02d", id, i),
			); err != nil {
				t.Fatalf("seed extra org %d: %v", i, err)
			}
			if _, err := db.SQL.ExecContext(ctx,
				`INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'member',now())`,
				fmt.Sprintf("qperf_mem_%s_%02d", id, i), extraOrg, userID,
			); err != nil {
				t.Fatalf("seed extra member %d: %v", i, err)
			}
		}
	}

	seedItems := func(start, count int) {
		t.Helper()
		for i := start; i < start+count; i++ {
			if _, err := repo.CreateProject(ctx, actor, fmt.Sprintf("Perf Project %02d", i), projectTestDocument(fmt.Sprintf("perf-%02d", i))); err != nil {
				t.Fatalf("seed project %d: %v", i, err)
			}
			if _, err := repo.CreateRelease(ctx, actor, CreateReleaseInput{
				Title:            fmt.Sprintf("Perf Release %02d", i),
				BenefitStatement: "Ships faster with strict query budgets.",
				IdempotencyKey:   fmt.Sprintf("qperf-rel-%s-%02d", id, i),
			}); err != nil {
				t.Fatalf("seed release %d: %v", i, err)
			}
			if _, err := repo.CreateCampaign(ctx, actor, CreateCampaignInput{
				Name:      fmt.Sprintf("Perf Campaign %02d", i),
				Objective: "Verify O(1) campaign listing query counts.",
			}); err != nil {
				t.Fatalf("seed campaign %d: %v", i, err)
			}
			if _, err := repo.CreateContentDraft(ctx, actor, ContentDraftInput{
				Title:     fmt.Sprintf("Perf Draft %02d", i),
				PlainText: fmt.Sprintf("Draft body %02d for query performance verification.", i),
				Body:      []any{map[string]any{"type": "p", "children": []any{map[string]any{"text": "Perf draft"}}}},
			}); err != nil {
				t.Fatalf("seed content draft %d: %v", i, err)
			}
			// Seed real UPLOADED assets so ListAssets executes its secondary
			// audit-log and poster lookup queries at both dataset sizes.
			assetID := fmt.Sprintf("qperf_asset_%s_%02d", id, i)
			objectKey := fmt.Sprintf("org/%s/input/%02d-capture.png", orgID, i)
			if _, err := db.SQL.ExecContext(ctx,
				`INSERT INTO "asset" (id,"organizationId","objectKey","mediaType",bytes,width,height,status,"createdAt","updatedAt")
				 VALUES ($1,$2,$3,'image/png',4096,1200,800,'UPLOADED',now(),now())`,
				assetID, orgID, objectKey,
			); err != nil {
				t.Fatalf("seed asset %d: %v", i, err)
			}
		}
	}

	type hotOperation struct {
		name      string
		budget    dbtest.QueryBudget
		expectInc bool
		run       func() (int, error)
	}

	// Budgets are calibrated to +2 queries above measured baselines against
	// PostgreSQL 16 (Bootstrap=4, PageAccess=5, ListWorkspaces=1,
	// ListProjects=2, ListReleases=2, ListCampaigns=3, ListContentDrafts=7,
	// ListAssets=4 with rows, ListAuditLogs=5).
	operations := []hotOperation{
		{
			name:   "Bootstrap",
			budget: hotBudget("Bootstrap", 6),
			run: func() (int, error) {
				snap, err := repo.Bootstrap(ctx, actor)
				if err != nil {
					return 0, err
				}
				if snap.Organization.ID != orgID {
					return 0, fmt.Errorf("unexpected org %q", snap.Organization.ID)
				}
				return 1, nil
			},
		},
		{
			name:   "PageAccess",
			budget: hotBudget("PageAccess", 7),
			run: func() (int, error) {
				_, err := repo.PageAccess(ctx, actor)
				return 1, err
			},
		},
		{
			name:      "ListWorkspaces",
			budget:    hotBudget("ListWorkspaces", 3),
			expectInc: true,
			run: func() (int, error) {
				list, err := repo.ListWorkspaces(ctx, actor)
				if err != nil {
					return 0, err
				}
				return len(list), nil
			},
		},
		{
			name:      "ListProjects",
			budget:    hotBudget("ListProjects", 4),
			expectInc: true,
			run: func() (int, error) {
				page, err := repo.ListProjects(ctx, actor, ProjectListQuery{Limit: 24})
				if err != nil {
					return 0, err
				}
				return len(page.Items), nil
			},
		},
		{
			name:      "ListReleases",
			budget:    hotBudget("ListReleases", 4),
			expectInc: true,
			run: func() (int, error) {
				items, err := repo.ListReleases(ctx, actor, 24)
				if err != nil {
					return 0, err
				}
				return len(items), nil
			},
		},
		{
			name:      "ListCampaigns",
			budget:    hotBudget("ListCampaigns", 5),
			expectInc: true,
			run: func() (int, error) {
				items, err := repo.ListCampaigns(ctx, actor, CampaignListFilter{Limit: 24})
				if err != nil {
					return 0, err
				}
				return len(items), nil
			},
		},
		{
			name:      "ListContentDrafts",
			budget:    hotBudget("ListContentDrafts", 9),
			expectInc: true,
			run: func() (int, error) {
				page, err := repo.ListContentDrafts(ctx, actor, ContentDraftListQuery{Limit: 24})
				if err != nil {
					return 0, err
				}
				return len(page.Items), nil
			},
		},
		{
			name:      "ListAssets",
			budget:    hotBudget("ListAssets", 6),
			expectInc: true,
			run: func() (int, error) {
				page, err := repo.ListAssets(ctx, actor, AssetListOptions{Limit: 24})
				if err != nil {
					return 0, err
				}
				return len(page.Assets), nil
			},
		},
		{
			name:      "ListAuditLogs",
			budget:    hotBudget("ListAuditLogs", 7),
			expectInc: true,
			run: func() (int, error) {
				page, err := repo.ListAuditLogs(ctx, actor, AuditLogQuery{Limit: 24})
				if err != nil {
					return 0, err
				}
				return len(page.Items), nil
			},
		},
	}

	// Phase 1: measure with 2 seeded rows per collection (and 2 workspaces).
	seedExtraWorkspaces(0, 1)
	seedItems(0, 2)

	// One unmeasured warmup pass eliminates cold pool-dial latency jitter.
	for _, op := range operations {
		if _, err := op.run(); err != nil {
			t.Fatalf("%s warmup failed: %v", op.name, err)
		}
	}

	smallQueryCounts := make(map[string]int, len(operations))
	smallItemCounts := make(map[string]int, len(operations))
	for _, op := range operations {
		recorder.Reset()
		items, err := op.run()
		if err != nil {
			t.Fatalf("%s (N=2) failed: %v", op.name, err)
		}
		if items == 0 {
			t.Fatalf("%s (N=2) returned 0 items; fixture seeding is incomplete", op.name)
		}
		recorder.AssertBudget(t, op.budget)
		smallQueryCounts[op.name] = recorder.Count()
		smallItemCounts[op.name] = items
	}

	// Phase 2: grow dataset 6x (total 12 rows per collection, 7 workspaces) and
	// prove both growing results and O(1) query-count invariance.
	seedExtraWorkspaces(1, 5)
	seedItems(2, 10)
	for _, op := range operations {
		recorder.Reset()
		items, err := op.run()
		if err != nil {
			t.Fatalf("%s (N=12) failed: %v", op.name, err)
		}
		if op.expectInc && items <= smallItemCounts[op.name] {
			t.Fatalf("%s returned %d items in phase 2 vs %d in phase 1; expected dataset growth to be observed",
				op.name, items, smallItemCounts[op.name])
		}
		recorder.AssertBudget(t, op.budget)
		largeCount := recorder.Count()
		if largeCount > smallQueryCounts[op.name] {
			t.Fatalf("%s exhibits N+1 query growth: executed %d queries at N=2 (%d items) vs %d queries at N=12 (%d items)",
				op.name, smallQueryCounts[op.name], smallItemCounts[op.name], largeCount, items)
		}
		t.Logf("%-18s items=%2d->%2d queries=%2d->%2d total=%s max=%s",
			op.name, smallItemCounts[op.name], items, smallQueryCounts[op.name], largeCount,
			recorder.TotalDuration().Round(time.Microsecond),
			recorder.MaxQueryDuration().Round(time.Microsecond))
	}
}

// TestDatabaseIndexesAreValidAndHotQueriesUseIndexes verifies that all critical
// performance indexes exist and are valid, and that PostgreSQL selects the
// exact intended secondary index (never a pkey fallback or sequential scan) on
// hot platform queries.
func TestDatabaseIndexesAreValidAndHotQueriesUseIndexes(t *testing.T) {
	db := openQueryPerfDB(t)
	ctx := context.Background()

	// 1. No invalid or unready indexes (e.g., failed CONCURRENTLY builds).
	var invalidIndexes int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*)::int
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND NOT (i.indisvalid AND i.indisready)
	`).Scan(&invalidIndexes); err != nil {
		t.Fatalf("query invalid indexes: %v", err)
	}
	if invalidIndexes != 0 {
		t.Fatalf("found %d invalid/unready indexes in public schema", invalidIndexes)
	}

	// 2. Critical performance indexes exist (including 20261127090000 and 20261204000001/02).
	requiredIndexes := []string{
		"member_organizationId_userId_key",
		"member_userId_idx",
		"asset_pending_failed_updatedAt_idx",
		"asset_org_uploaded_bytes_idx",
		"asset_org_status_createdAt_id_idx",
		"scheduled_post_due_idx",
		"scheduled_post_processing_updatedAt_idx",
		"scheduled_post_organizationId_scheduledFor_id_idx",
		"release_organizationId_updatedAt_id_idx",
		"content_draft_organizationId_pinnedAt_id_idx",
		"content_draft_org_unpinned_updatedAt_id_idx",
		"content_draft_organizationId_createdAt_id_idx",
		"analytics_snapshot_latest_subject_idx",
		"audit_log_searchText_trgm_idx",
		"asset_objectKey_trgm_idx",
		"account_deletion_request_active_due_idx",
		"user_lower_email_idx",
		"organization_lower_slug_idx",
		"outbox_event_undelivered_createdAt_id_idx",
		"webhook_delivery_subscription_sending_idx",
		"capture_running_startedAt_idx",
		"capture_job_active_deadline_idx",
		"platform_notification_delivery_active_due_idx",
		"workspace_credit_grant_active_fifo_idx",
		"customer_communication_processing_updatedAt_idx",
		"frontend_source_enabled_updatedAt_id_idx",
		"frontend_activation_active_checks_idx",
		"analytics_post_org_conn_nextCheckAt_active_idx",
		"content_draft_title_trgm_idx",
		"content_draft_tagIds_gin_idx",
		"release_title_trgm_idx",
		"campaign_name_trgm_idx",
		"platform_social_mention_label_trgm_idx",
	}
	for _, idxName := range requiredIndexes {
		var exists bool
		if err := db.SQL.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)
		`, idxName).Scan(&exists); err != nil {
			t.Fatalf("check index %s: %v", idxName, err)
		}
		if !exists {
			t.Fatalf("required performance index %q is missing from public schema", idxName)
		}
	}

	// Refresh visibility maps on tables whose covering/index-only plans depend
	// on all-visible pages (earlier tests in the shared DB insert rows without
	// vacuuming, which otherwise makes an Index Only Scan tie with a plain
	// Index Scan on another index). Retry briefly in case a concurrently
	// sharded package holds a transient snapshot pinning OldestXmin.
	const vacuumMaxAttempts = 20
	for attempt := 1; attempt <= vacuumMaxAttempts; attempt++ {
		if _, err := db.SQL.ExecContext(ctx, `VACUUM asset, webhook_delivery`); err != nil {
			t.Fatalf("vacuum covering-index tables: %v", err)
		}
		var unvisible int
		if err := db.SQL.QueryRowContext(ctx, `
			SELECT COUNT(*)::int
			FROM pg_class
			WHERE relnamespace = 'public'::regnamespace
			  AND relname IN ('asset', 'webhook_delivery')
			  AND relpages > 0
			  AND relallvisible < relpages
		`).Scan(&unvisible); err != nil {
			t.Fatalf("check visibility maps after vacuum: %v", err)
		}
		if unvisible == 0 {
			break
		}
		if attempt == vacuumMaxAttempts {
			t.Logf("warning: %d covering-index table(s) still had relallvisible < relpages after %d vacuum attempts", unvisible, vacuumMaxAttempts)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 3. EXPLAIN index-viability checks on high-traffic queries.
	// Using enable_seqscan = off inside a read-only transaction proves that the
	// exact expected secondary index covers each predicate and ordering without
	// falling back to a sequential scan or primary-key scan + filter.
	const probeOrg = "org_explain_probe"
	const probeUser = "user_explain_probe"
	hotQueries := []struct {
		name             string
		query            string
		args             []any
		expectedIndex    string
		alternateIndexes []string
		requireIndexOnly bool
		maxExecMS        float64
	}{
		{
			name:          "scheduled_post_due_sweep",
			query:         `SELECT id FROM scheduled_post WHERE "status" = 'SCHEDULED' AND "scheduledFor" <= now() ORDER BY "scheduledFor" ASC LIMIT 50`,
			expectedIndex: "scheduled_post_due_idx",
			maxExecMS:     50,
		},
		{
			name:          "scheduled_post_org_keyset",
			query:         `SELECT id FROM scheduled_post WHERE "organizationId" = $1 ORDER BY "scheduledFor" DESC, id DESC LIMIT 24`,
			args:          []any{probeOrg},
			expectedIndex: "scheduled_post_organizationId_scheduledFor_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "release_org_keyset",
			query:         `SELECT id FROM release WHERE "organizationId" = $1 ORDER BY "updatedAt" DESC, id DESC LIMIT 24`,
			args:          []any{probeOrg},
			expectedIndex: "release_organizationId_updatedAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "content_draft_org_keyset",
			query:         `SELECT id FROM content_draft WHERE "organizationId" = $1 ORDER BY "createdAt" DESC, id DESC LIMIT 24`,
			args:          []any{probeOrg},
			expectedIndex: "content_draft_organizationId_createdAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "content_draft_pinned_partial",
			query:         `SELECT id FROM content_draft WHERE "organizationId" = $1 AND "pinnedAt" IS NOT NULL ORDER BY "pinnedAt" DESC, id DESC LIMIT 24`,
			args:          []any{probeOrg},
			expectedIndex: "content_draft_organizationId_pinnedAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "content_draft_unpinned_partial",
			query:         `SELECT id FROM content_draft WHERE "organizationId" = $1 AND "pinnedAt" IS NULL ORDER BY "updatedAt" DESC, id DESC LIMIT 24`,
			args:          []any{probeOrg},
			expectedIndex: "content_draft_org_unpinned_updatedAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "asset_cleanup_partial",
			query:         `SELECT id FROM asset WHERE "status" IN ('PENDING', 'FAILED') AND "updatedAt" < now() ORDER BY "updatedAt" ASC LIMIT 50`,
			expectedIndex: "asset_pending_failed_updatedAt_idx",
			maxExecMS:     50,
		},
		{
			name:             "asset_uploaded_bytes_covering",
			query:            `SELECT COALESCE(SUM("bytes"), 0) FROM asset WHERE "organizationId" = $1 AND "status" <> 'DELETED'`,
			args:             []any{probeOrg},
			expectedIndex:    "asset_org_uploaded_bytes_idx",
			requireIndexOnly: true,
			maxExecMS:        50,
		},
		{
			name:          "outbox_undelivered_sweep",
			query:         `SELECT id FROM outbox_event WHERE "deliveredAt" IS NULL AND "deadLetteredAt" IS NULL ORDER BY "createdAt" ASC, id ASC LIMIT 50`,
			expectedIndex: "outbox_event_undelivered_createdAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:             "webhook_delivery_sending_check",
			query:            `SELECT 1 FROM webhook_delivery WHERE "subscriptionId" = $1 AND status = 'SENDING' LIMIT 1`,
			args:             []any{probeOrg},
			expectedIndex:    "webhook_delivery_subscription_sending_idx",
			requireIndexOnly: true,
			maxExecMS:        50,
		},
		{
			name:          "webhook_delivery_pending_due",
			query:         `SELECT id FROM webhook_delivery WHERE status = 'PENDING' AND "nextAttemptAt" <= now() ORDER BY "nextAttemptAt" ASC LIMIT 50`,
			expectedIndex: "webhook_delivery_active_due_idx",
			maxExecMS:     50,
		},
		{
			name:          "notification_delivery_active_due",
			query:         `SELECT id FROM platform_notification_delivery WHERE status = 'PENDING' AND next_attempt_at <= now() ORDER BY next_attempt_at, id LIMIT 1`,
			expectedIndex: "platform_notification_delivery_active_due_idx",
			maxExecMS:     50,
		},
		{
			name:          "workspace_credit_grant_fifo",
			query:         `SELECT id FROM workspace_credit_grant WHERE "organizationId" = $1 AND remaining > 0 ORDER BY "createdAt" ASC, id ASC LIMIT 10`,
			args:          []any{probeOrg},
			expectedIndex: "workspace_credit_grant_active_fifo_idx",
			maxExecMS:     50,
		},
		{
			name:          "user_lower_email_lookup",
			query:         `SELECT id FROM "user" WHERE lower(email) = $1`,
			args:          []any{"probe@example.test"},
			expectedIndex: "user_lower_email_idx",
			maxExecMS:     50,
		},
		{
			name:          "audit_log_trgm_search",
			query:         `SELECT id FROM audit_log WHERE "searchText" ILIKE '%release%' LIMIT 24`,
			expectedIndex: "audit_log_searchText_trgm_idx",
			maxExecMS:     50,
		},
		{
			name:          "asset_object_key_trgm_search",
			query:         `SELECT id FROM asset WHERE "objectKey" ILIKE '%thumbnail%' LIMIT 24`,
			expectedIndex: "asset_objectKey_trgm_idx",
			maxExecMS:     50,
		},
		{
			name:          "member_org_list_lookup",
			query:         `SELECT id, role FROM member WHERE "organizationId" = $1`,
			args:          []any{probeOrg},
			expectedIndex: "member_organizationId_userId_key",
			maxExecMS:     50,
		},
		{
			// Range predicate + ORDER BY "userId" ASC pairs with enable_sort = off
			// so an empty-table full scan of member_organizationId_userId_key
			// (where "userId" is column 2) cannot tie with member_userId_idx.
			name:          "member_user_list_lookup",
			query:         `SELECT id, role FROM member WHERE "userId" >= $1 ORDER BY "userId" ASC LIMIT 24`,
			args:          []any{probeUser},
			expectedIndex: "member_userId_idx",
			maxExecMS:     50,
		},
		{
			// When test tables have ~1 membership per user, the narrower
			// single-column member_userId_idx estimates the same 1 row at
			// lower B-tree page cost than member_organizationId_userId_key.
			// Both are valid secondary index lookups; member_org_list_lookup
			// and member_user_list_lookup strictly prove each index.
			name:             "member_org_user_lookup",
			query:            `SELECT id, role FROM member WHERE "organizationId" = $1 AND "userId" = $2`,
			args:             []any{probeOrg, probeUser},
			expectedIndex:    "member_organizationId_userId_key",
			alternateIndexes: []string{"member_userId_idx"},
			maxExecMS:        50,
		},
		{
			// ORDER BY "updatedAt" ASC pairs with enable_sort = off to break
			// empty/small-table planner cost ties against
			// customer_communication_channel_status_scheduledFor_idx.
			name:          "customer_communication_processing_recovery",
			query:         `SELECT id FROM customer_communication WHERE status = 'PROCESSING' AND "updatedAt" < now() - interval '15 minutes' ORDER BY "updatedAt" ASC`,
			expectedIndex: "customer_communication_processing_updatedAt_idx",
			maxExecMS:     50,
		},
		{
			name:          "frontend_source_enabled_poll",
			query:         `SELECT id FROM frontend_source WHERE enabled = true AND "updatedAt" <= now() ORDER BY "updatedAt" ASC, id ASC LIMIT 100`,
			expectedIndex: "frontend_source_enabled_updatedAt_id_idx",
			maxExecMS:     50,
		},
		{
			name:          "frontend_activation_active_checks",
			query:         `SELECT id FROM frontend_activation WHERE "organizationId" = $1 AND "sourceId" = $2 AND NOT historical AND COALESCE(decision->>'state', '') NOT IN ('matched', 'not_matched') AND snapshot->>'production' = 'active' ORDER BY id DESC LIMIT 100`,
			args:          []any{probeOrg, "src_probe"},
			expectedIndex: "frontend_activation_active_checks_idx",
			maxExecMS:     50,
		},
		{
			name:          "content_draft_title_trgm_search",
			query:         `SELECT id FROM content_draft WHERE title ILIKE '%launch%' LIMIT 24`,
			expectedIndex: "content_draft_title_trgm_idx",
			maxExecMS:     50,
		},
		{
			name:          "content_draft_tag_ids_gin",
			query:         `SELECT id FROM content_draft WHERE "tagIds" ? 'tag-probe' LIMIT 24`,
			expectedIndex: "content_draft_tagIds_gin_idx",
			maxExecMS:     50,
		},
		{
			name:          "release_title_trgm_search",
			query:         `SELECT id FROM release WHERE title ILIKE '%release%' LIMIT 24`,
			expectedIndex: "release_title_trgm_idx",
			maxExecMS:     50,
		},
		{
			name:          "campaign_name_trgm_search",
			query:         `SELECT id FROM campaign WHERE name ILIKE '%spring%' LIMIT 24`,
			expectedIndex: "campaign_name_trgm_idx",
			maxExecMS:     50,
		},
	}

	for _, tc := range hotQueries {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := dbtest.ExplainIndexPlan(ctx, db.SQL, tc.query, tc.args...)
			if err != nil {
				t.Fatalf("EXPLAIN failed for %s: %v", tc.name, err)
			}
			allowed := append([]string{tc.expectedIndex}, tc.alternateIndexes...)
			if !slices.ContainsFunc(allowed, func(idx string) bool {
				return slices.Contains(plan.IndexNames, idx)
			}) {
				t.Fatalf("%s did not use expected index %q (used=%v nodes=%v seqScans=%v)\nplan=%s",
					tc.name, strings.Join(allowed, " or "), plan.IndexNames, plan.NodeTypes, plan.SeqScanTables, plan.RawJSON)
			}
			if tc.requireIndexOnly && !slices.Contains(plan.NodeTypes, "Index Only Scan") {
				t.Fatalf("%s did not use an Index Only Scan (used=%v nodes=%v)\nplan=%s",
					tc.name, plan.IndexNames, plan.NodeTypes, plan.RawJSON)
			}
			if len(plan.SeqScanTables) != 0 {
				t.Fatalf("%s unexpectedly performed sequential scans on %v (indexes=%v)\nplan=%s",
					tc.name, plan.SeqScanTables, plan.IndexNames, plan.RawJSON)
			}
			if plan.ExecutionMS > tc.maxExecMS {
				t.Fatalf("%s execution time %.2fms exceeded budget %.2fms (indexes=%v)",
					tc.name, plan.ExecutionMS, tc.maxExecMS, plan.IndexNames)
			}
			t.Logf("%s indexes=%v exec=%.3fms", tc.name, plan.IndexNames, plan.ExecutionMS)
		})
	}

	// Negative control: an unindexed substring filter cannot satisfy a named
	// secondary index and must surface as a sequential scan.
	t.Run("unindexed_predicate_negative_control", func(t *testing.T) {
		plan, err := dbtest.ExplainIndexPlan(ctx, db.SQL, `SELECT id FROM project WHERE name ILIKE '%unindexed%' LIMIT 10`)
		if err != nil {
			t.Fatalf("negative control EXPLAIN failed: %v", err)
		}
		if !slices.Contains(plan.SeqScanTables, "project") {
			t.Fatalf("expected unindexed project.name ILIKE to produce a Seq Scan on project, got seqScans=%v indexes=%v",
				plan.SeqScanTables, plan.IndexNames)
		}
	})
}
