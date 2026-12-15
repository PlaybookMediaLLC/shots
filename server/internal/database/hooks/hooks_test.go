package hooks_test

import (
	"bytes"
	"context"
	stdsql "database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	entgo "entgo.io/ent"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// --- Minimal in-memory sql/driver harness for authentic *ent.Client tests ---

type recordedStmt struct {
	Kind  string // "exec" | "query"
	Query string
	Args  []sqldriver.NamedValue
}

type stubResult struct {
	affected int64
}

func (r stubResult) LastInsertId() (int64, error) { return 0, nil }
func (r stubResult) RowsAffected() (int64, error) { return r.affected, nil }

type stubRows struct {
	cols []string
	data [][]sqldriver.Value
	idx  int
}

func (r *stubRows) Columns() []string { return r.cols }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []sqldriver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

type stubSQLHarness struct {
	mu           sync.Mutex
	stmts        []recordedStmt
	commits      int
	rollbacks    int
	queryHandler func(query string, args []sqldriver.NamedValue) (cols []string, rows [][]sqldriver.Value, err error)
	execHandler  func(query string, args []sqldriver.NamedValue) (int64, error)
}

func newStubClient(t *testing.T, h *stubSQLHarness, hookOpts ...hooks.Option) *ent.Client {
	t.Helper()
	db := stdsql.OpenDB(&stubConnector{h: h})
	t.Cleanup(func() { _ = db.Close() })
	drv := entsql.OpenDB(dialect.Postgres, db)
	client := ent.NewClient(ent.Driver(drv))
	client.Use(hooks.DefaultHooks(hookOpts...)...)
	return client
}

func (h *stubSQLHarness) snapshot() []recordedStmt {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]recordedStmt, len(h.stmts))
	copy(out, h.stmts)
	return out
}

func (h *stubSQLHarness) reset() {
	h.mu.Lock()
	h.stmts = nil
	h.mu.Unlock()
}

type stubConnector struct{ h *stubSQLHarness }

func (c *stubConnector) Connect(context.Context) (sqldriver.Conn, error) {
	return &stubConn{h: c.h}, nil
}
func (c *stubConnector) Driver() sqldriver.Driver { return nil }

type stubConn struct{ h *stubSQLHarness }

func (c *stubConn) Prepare(string) (sqldriver.Stmt, error) { return nil, errors.New("unused") }
func (c *stubConn) Close() error                           { return nil }
func (c *stubConn) Begin() (sqldriver.Tx, error)           { return &stubTx{h: c.h}, nil }
func (c *stubConn) BeginTx(context.Context, sqldriver.TxOptions) (sqldriver.Tx, error) {
	return &stubTx{h: c.h}, nil
}
func (c *stubConn) ExecContext(_ context.Context, query string, args []sqldriver.NamedValue) (sqldriver.Result, error) {
	c.h.mu.Lock()
	c.h.stmts = append(c.h.stmts, recordedStmt{Kind: "exec", Query: query, Args: args})
	fn := c.h.execHandler
	c.h.mu.Unlock()
	if fn != nil {
		n, err := fn(query, args)
		return stubResult{affected: n}, err
	}
	return stubResult{affected: 1}, nil
}
func (c *stubConn) QueryContext(_ context.Context, query string, args []sqldriver.NamedValue) (sqldriver.Rows, error) {
	c.h.mu.Lock()
	c.h.stmts = append(c.h.stmts, recordedStmt{Kind: "query", Query: query, Args: args})
	fn := c.h.queryHandler
	c.h.mu.Unlock()
	if fn != nil {
		cols, rows, err := fn(query, args)
		if err != nil {
			return nil, err
		}
		return &stubRows{cols: cols, data: rows}, nil
	}
	return &stubRows{cols: []string{"id"}, data: nil}, nil
}

type stubTx struct{ h *stubSQLHarness }

func (t *stubTx) Commit() error {
	t.h.mu.Lock()
	t.h.commits++
	t.h.mu.Unlock()
	return nil
}
func (t *stubTx) Rollback() error {
	t.h.mu.Lock()
	t.h.rollbacks++
	t.h.mu.Unlock()
	return nil
}

// --- Capability 1: Observability OTel span + slow-mutation slog.Warn (zero PII) ---

func TestObservabilityHookSpanAndSlowWarnNoPII(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	h := &stubSQLHarness{
		execHandler: func(string, []sqldriver.NamedValue) (int64, error) {
			time.Sleep(15 * time.Millisecond)
			return 1, nil
		},
	}
	client := newStubClient(t, h,
		hooks.WithTracer(tp.Tracer("test")),
		hooks.WithLogger(logger),
		hooks.WithSlowMutationThreshold(5*time.Millisecond),
	)

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_obs",
		UserID:         "user_1",
	})
	secretPayload := "SUPER_SECRET_PASSWORD_VALUE_XYZ"
	_, err := client.Campaign.Create().
		SetOrganizationID("org_obs").
		SetName(secretPayload).
		SetObjective("launch").
		Save(ctx)
	if err != nil {
		t.Fatalf("create campaign failed: %v", err)
	}

	spans := exporter.GetSpans()
	if len(spans) == 0 {
		t.Fatalf("expected OTel span to be recorded")
	}
	gotSpan := spans[0]
	if gotSpan.Name != "ent.mutate.platform.Campaign.OpCreate" {
		t.Fatalf("unexpected span name: %q", gotSpan.Name)
	}
	attrMap := map[string]any{}
	for _, kv := range gotSpan.Attributes {
		attrMap[string(kv.Key)] = kv.Value.AsInterface()
	}
	if attrMap["ent.domain"] != "platform" || attrMap["ent.entity"] != "Campaign" || attrMap["ent.org_id"] != "org_obs" {
		t.Fatalf("unexpected span attributes: %+v", attrMap)
	}

	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "slow ent mutation") {
		t.Fatalf("expected slow-mutation warning log, got: %s", logOutput)
	}
	if strings.Contains(logOutput, secretPayload) {
		t.Fatalf("slow-mutation log leaked raw field value! log=%s", logOutput)
	}
}

// --- Capability 2: Tenant boundary & immutability guard ---

func TestTenantBoundaryHookCreateUpdateDeleteAndTransfer(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)

	// 1. Blank org_id rejected even with SystemViewer.
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:hooks"})
	_, err := client.Campaign.Create().
		SetOrganizationID("   ").
		SetName("Test").
		SetObjective("Obj").
		Save(sysCtx)
	if !errors.Is(err, hooks.ErrTenantBoundary) {
		t.Fatalf("expected ErrTenantBoundary for blank org_id, got %v", err)
	}

	// 2. Missing Viewer fails closed at Privacy layer (Wave 3 enforcement);
	// explicit SystemViewer succeeds.
	_, err = client.Campaign.Create().
		SetOrganizationID("org_a").
		SetName("Test").
		SetObjective("Obj").
		Save(context.Background())
	if !errors.Is(err, privacy.Deny) {
		t.Fatalf("expected privacy.Deny without viewer in Wave 3, got %v", err)
	}
	_, err = client.Campaign.Create().
		SetOrganizationID("org_a").
		SetName("Test").
		SetObjective("Obj").
		Save(sysCtx)
	if err != nil {
		t.Fatalf("expected create with SystemViewer to succeed, got %v", err)
	}

	// 3. Cross-org create with TenantViewer rejected.
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_a",
		UserID:         "user_a",
	})
	_, err = client.Campaign.Create().
		SetOrganizationID("org_b").
		SetName("Cross").
		SetObjective("Obj").
		Save(ctxA)
	if !errors.Is(err, hooks.ErrTenantBoundary) {
		t.Fatalf("expected ErrTenantBoundary on cross-org create, got %v", err)
	}

	// 4. Singleton entity (WorkspaceSettings) validates id against TenantViewer.OrganizationID.
	_, err = client.WorkspaceSettings.Create().
		SetID("org_b").
		Save(ctxA)
	if !errors.Is(err, hooks.ErrTenantBoundary) {
		t.Fatalf("expected ErrTenantBoundary on cross-org singleton create, got %v", err)
	}
	if _, err := client.WorkspaceSettings.Create().SetID("org_a").Save(ctxA); err != nil {
		t.Fatalf("expected matching singleton create to succeed, got %v", err)
	}

	// 5. Update and Delete with TenantViewer inject organizationId WHERE predicate.
	h.reset()
	if _, err := client.Campaign.Update().Where(campaign.ID("camp_1")).SetName("Renamed").Save(ctxA); err != nil {
		t.Fatalf("tenant update failed: %v", err)
	}
	stmts := h.snapshot()
	if len(stmts) != 1 || !strings.Contains(stmts[0].Query, `"organizationId"`) {
		t.Fatalf("expected tenant WhereP predicate on update SQL, got %+v", stmts)
	}

	h.reset()
	if _, err := client.Campaign.Delete().Where(campaign.ID("camp_1")).Exec(ctxA); err != nil {
		t.Fatalf("tenant delete failed: %v", err)
	}
	stmts = h.snapshot()
	if len(stmts) != 1 || !strings.Contains(stmts[0].Query, `"organizationId"`) {
		t.Fatalf("expected tenant WhereP predicate on delete SQL, got %+v", stmts)
	}

	// 6. Owner reassignment on SocialSet blocked when TenantViewer active unless OrgTransfer.
	_, err = client.SocialSet.Update().Where().SetOwnerUserID("user_other").Save(ctxA)
	if !errors.Is(err, hooks.ErrTenantBoundary) {
		t.Fatalf("expected ErrTenantBoundary on owner_user_id reassignment with viewer, got %v", err)
	}
	if _, err := client.SocialSet.Update().Where().SetOwnerUserID("user_other").Save(tenantctx.WithOrgTransfer(ctxA)); err != nil {
		t.Fatalf("expected owner_user_id reassignment with OrgTransfer to succeed, got %v", err)
	}
}

// --- Capability 3: Immutable / append-only guard ---

func TestImmutableHookAuditLogAndEvidenceEntities(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:immutable"})

	// AuditLog update unconditionally blocked before hitting DB.
	h.reset()
	_, err := client.AuditLog.Update().SetAction("tampered").Save(ctx)
	if err == nil || (!errors.Is(err, hooks.ErrImmutableMutation) && !strings.Contains(err.Error(), "immutable")) {
		t.Fatalf("expected immutable error on AuditLog.Update, got %v", err)
	}
	if len(h.snapshot()) != 0 {
		t.Fatalf("AuditLog.Update hit DB instead of failing fast: %+v", h.snapshot())
	}

	// AuditLog delete blocked without audit retention context, allowed with it.
	_, err = client.AuditLog.Delete().Exec(ctx)
	if err == nil || (!errors.Is(err, hooks.ErrImmutableMutation) && !strings.Contains(err.Error(), "immutable")) {
		t.Fatalf("expected immutable error on AuditLog.Delete without retention ctx, got %v", err)
	}
	if _, err := client.AuditLog.Delete().Exec(tenantctx.WithAuditRetention(ctx)); err != nil {
		t.Fatalf("AuditLog.Delete with retention ctx should succeed, got %v", err)
	}

	// Immutable evidence/lineage/kit entities reject updates before hitting DB.
	h.reset()
	_, err = client.ReleaseEvidence.Update().Save(ctx)
	if err == nil {
		t.Fatalf("expected ReleaseEvidence.Update to fail")
	}
	_, err = client.EvidenceClearance.Update().Save(ctx)
	if err == nil {
		t.Fatalf("expected EvidenceClearance.Update to fail")
	}
	_, err = client.ReleaseLineage.Update().Save(ctx)
	if err == nil {
		t.Fatalf("expected ReleaseLineage.Update to fail")
	}
	_, err = client.KitMember.Update().Save(ctx)
	if err == nil {
		t.Fatalf("expected KitMember.Update to fail")
	}
	if len(h.snapshot()) != 0 {
		t.Fatalf("immutable update guards must fail fast with 0 DB statements, got %d", len(h.snapshot()))
	}
}

// --- Capability 4: CUID auto-generation (bulk-safe O(1)), UTC, NUL rejection, non-negative bounds ---

func TestHygieneHookCUIDBulkUTCNulAndBounds(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:hygiene"})

	// 1. Auto-generated CUID + UTC normalization + Bulk Create O(1) SQL count.
	est := time.FixedZone("EST", -5*3600)
	localTime := time.Date(2026, 5, 1, 14, 0, 0, 0, est)
	h.reset()
	builders := []*ent.CampaignCreate{
		client.Campaign.Create().SetOrganizationID("org_1").SetName("C1").SetObjective("O1").SetCreatedAt(localTime),
		client.Campaign.Create().SetOrganizationID("org_1").SetName("C2").SetObjective("O2").SetCreatedAt(localTime),
		client.Campaign.Create().SetOrganizationID("org_1").SetName("C3").SetObjective("O3").SetCreatedAt(localTime),
	}
	created, err := client.Campaign.CreateBulk(builders...).Save(ctx)
	if err != nil {
		t.Fatalf("bulk create failed: %v", err)
	}
	if len(created) != 3 {
		t.Fatalf("expected 3 created rows, got %d", len(created))
	}
	for i, c := range created {
		if c.ID == "" {
			t.Fatalf("row %d missing auto-generated CUID", i)
		}
		if c.CreatedAt.Location() != time.UTC || !c.CreatedAt.Equal(localTime) {
			t.Fatalf("row %d CreatedAt not UTC: %v", i, c.CreatedAt)
		}
	}
	// Bulk create must execute exactly ONE INSERT statement (zero per-row SQL).
	if stmts := h.snapshot(); len(stmts) != 1 {
		t.Fatalf("expected exactly 1 SQL statement for CreateBulk(3), got %d: %+v", len(stmts), stmts)
	}

	// 2. NUL byte rejection without leaking field value.
	_, err = client.Campaign.Create().
		SetOrganizationID("org_1").
		SetName("bad\x00secret_text").
		SetObjective("Obj").
		Save(ctx)
	if !errors.Is(err, hooks.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for NUL byte, got %v", err)
	}
	if strings.Contains(err.Error(), "secret_text") {
		t.Fatalf("NUL-byte error leaked field value: %v", err)
	}

	// 3. WorkspaceCreditGrant bounds: 0 <= remaining <= credits, credits >= 0.
	_, err = client.WorkspaceCreditGrant.Create().
		SetOrganizationID("org_1").SetProvider("stripe").SetReference("ref_1").
		SetCredits(100).SetRemaining(150).Save(ctx)
	if err == nil {
		t.Fatalf("expected error when remaining > credits")
	}
	_, err = client.WorkspaceCreditGrant.Create().
		SetOrganizationID("org_1").SetProvider("stripe").SetReference("ref_2").
		SetCredits(100).SetRemaining(-1).Save(ctx)
	if err == nil {
		t.Fatalf("expected error when remaining < 0")
	}
	// UpdateOne checking OldField("credits") when remaining set without credits.
	h.queryHandler = func(query string, _ []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"id", "organizationId", "provider", "reference", "credits", "remaining", "createdAt"},
			[][]sqldriver.Value{{"grant_1", "org_1", "stripe", "ref_3", int64(50), int64(50), time.Now().UTC()}}, nil
	}
	_, err = client.WorkspaceCreditGrant.UpdateOneID("grant_1").SetRemaining(75).Save(ctx)
	if err == nil {
		t.Fatalf("expected error when UpdateOne remaining (75) > old credits (50)")
	}

	// 4. Asset.bytes >= 0.
	_, err = client.Asset.Create().
		SetOrganizationID("org_1").SetObjectKey("k").SetMediaType("image/png").SetBytes(-10).Save(ctx)
	if !errors.Is(err, hooks.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative Asset.bytes, got %v", err)
	}
}

// --- Capability 5: Optimistic version-bump helper hook ---

func TestOptimisticVersionBumpHook(t *testing.T) {
	h := &stubSQLHarness{
		queryHandler: func(query string, _ []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
			return []string{"id", "organizationId", "title", "body", "plainText", "assetIds", "channelConnectionIds",
					"discussions", "channelText", "status", "reviewStatus", "calendarVersion", "version",
					"naturalPostingTime", "engagement", "kind", "platformVersions", "scratchpad",
					"suppressSlackOnPublish", "tagIds", "collabGeneration", "createdAt", "updatedAt"},
				[][]sqldriver.Value{{"draft_1", "org_1", "Updated", []byte("[]"), "hi", []byte("[]"), []byte("[]"),
					[]byte("{}"), []byte("{}"), "draft", "none", int64(1), int64(2),
					false, []byte("{}"), "standard", []byte(`{"schemaVersion":1,"versions":[]}`), "",
					false, []byte("[]"), int64(0), time.Now().UTC(), time.Now().UTC()}}, nil
		},
	}
	client := newStubClient(t, h)
	client.ContentDraft.Use(hooks.OptimisticVersionBumpHook(hooks.VersionBumpConfig{}))

	// Auto-bumps version via SQL `version = version + 1` when version not set.
	h.reset()
	baseCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:version-bump"})
	ctx := hooks.WithExpectedVersion(baseCtx, 1)
	if _, err := client.ContentDraft.UpdateOneID("draft_1").SetTitle("Updated").Save(ctx); err != nil {
		t.Fatalf("version bump update failed: %v", err)
	}
	stmts := h.snapshot()
	if len(stmts) == 0 || !strings.Contains(stmts[0].Query, `COALESCE("content_draft"."version", 0) + $`) {
		t.Fatalf("expected atomic version increment SQL, got %+v", stmts)
	}
	if !strings.Contains(stmts[0].Query, `"content_draft"."version" = $`) {
		t.Fatalf("expected optimistic WHERE version = expected predicate, got %s", stmts[0].Query)
	}

	// Translates NotFoundError into ErrVersionConflict when expected version fails to match.
	h.execHandler = func(string, []sqldriver.NamedValue) (int64, error) { return 0, nil }
	prevQueryHandler := h.queryHandler
	h.queryHandler = func(query string, _ []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		if strings.Contains(strings.ToUpper(query), "COUNT(") {
			return []string{"count"}, [][]sqldriver.Value{{int64(0)}}, nil
		}
		return []string{"id"}, nil, nil
	}
	_, err := client.ContentDraft.UpdateOneID("draft_1").SetTitle("Stale").Save(ctx)
	if !errors.Is(err, hooks.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict on stale version, got %v", err)
	}

	// Does NOT double-bump if caller explicitly sets version.
	h.execHandler = nil
	h.queryHandler = prevQueryHandler
	h.reset()
	if _, err := client.ContentDraft.UpdateOneID("draft_1").SetVersion(5).SetTitle("Explicit").Save(baseCtx); err != nil {
		t.Fatalf("explicit version update failed: %v", err)
	}
	stmts = h.snapshot()
	if strings.Contains(stmts[0].Query, "COALESCE") {
		t.Fatalf("should not double-bump when version explicitly set: %s", stmts[0].Query)
	}
}

// --- Capability 6: State-machine transition guards + zero-overhead OldField ---

func TestStateTransitionHookCampaignCampaignPostAndScheduledPost(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:transitions"})

	// 1. Campaign: ARCHIVED -> APPROVED illegal; ARCHIVED content edit illegal; ARCHIVED -> DRAFT legal.
	h.queryHandler = func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"id", "organizationId", "name", "objective", "status", "createdAt", "updatedAt"},
			[][]sqldriver.Value{{"camp_1", "org_1", "Launch", "Grow", "ARCHIVED", time.Now().UTC(), time.Now().UTC()}}, nil
	}
	_, err := client.Campaign.UpdateOneID("camp_1").SetStatus(campaign.StatusAPPROVED).Save(ctx)
	if !errors.Is(err, hooks.ErrIllegalStateTransition) {
		t.Fatalf("expected ErrIllegalStateTransition for ARCHIVED->APPROVED, got %v", err)
	}
	_, err = client.Campaign.UpdateOneID("camp_1").SetName("Edited while archived").Save(ctx)
	if !errors.Is(err, hooks.ErrArchivedCampaignImmutable) {
		t.Fatalf("expected ErrArchivedCampaignImmutable editing archived campaign, got %v", err)
	}
	if _, err := client.Campaign.UpdateOneID("camp_1").SetStatus(campaign.StatusDRAFT).Save(ctx); err != nil {
		t.Fatalf("expected ARCHIVED->DRAFT restore to succeed, got %v", err)
	}

	// 2. Zero-overhead conditional OldField: unrelated update on Campaign (updated_at only) performs NO SELECT!
	h.reset()
	h.queryHandler = func(query string, _ []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query)), "SELECT") {
			return []string{"id", "organizationId", "name", "objective", "status", "createdAt", "updatedAt"},
				[][]sqldriver.Value{{"camp_1", "org_1", "Launch", "Grow", "DRAFT", time.Now().UTC(), time.Now().UTC()}}, nil
		}
		return []string{"id"}, nil, nil
	}
	if _, err := client.Campaign.UpdateOneID("camp_1").SetUpdatedAt(time.Now().UTC()).Save(ctx); err != nil {
		t.Fatalf("unrelated campaign update failed: %v", err)
	}
	// Ent's UpdateOne runs 1 UPDATE + 1 SELECT-after-update (to return the entity), NOT a pre-update OldField SELECT!
	stmts := h.snapshot()
	if len(stmts) == 0 || !strings.HasPrefix(strings.ToUpper(stmts[0].Query), "UPDATE") {
		t.Fatalf("unrelated Campaign update must NOT trigger pre-update OldField SELECT! stmts=%+v", stmts)
	}

	// 3. CampaignPost: PUBLISHED is terminal; DRAFT -> APPROVED illegal.
	h.queryHandler = func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"id", "organizationId", "campaignId", "channel", "copy", "claims", "status", "createdAt", "updatedAt"},
			[][]sqldriver.Value{{"post_1", "org_1", "camp_1", "x", "copy", []byte("[]"), "PUBLISHED", time.Now().UTC(), time.Now().UTC()}}, nil
	}
	_, err = client.CampaignPost.UpdateOneID("post_1").SetStatus(campaignpost.StatusDRAFT).Save(ctx)
	if !errors.Is(err, hooks.ErrIllegalStateTransition) {
		t.Fatalf("expected ErrIllegalStateTransition leaving CampaignPost PUBLISHED, got %v", err)
	}

	// 4. ScheduledPost (INV-07): PUBLISHED & CANCELLED terminal; UNKNOWN_DELIVERY cannot auto-retry to SCHEDULED/PROCESSING; non-status update skips OldField!
	h.queryHandler = func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"id", "organizationId", "channelConnectionId", "scheduledFor", "status", "caption", "idempotencyKey", "xLinksStrippedCount", "createdAt", "updatedAt"},
			[][]sqldriver.Value{{"sp_1", "org_1", "conn_1", time.Now().UTC(), "PUBLISHED", "hi", "idem_1", int64(0), time.Now().UTC(), time.Now().UTC()}}, nil
	}
	_, err = client.ScheduledPost.UpdateOneID("sp_1").SetStatus(scheduledpost.StatusSCHEDULED).Save(ctx)
	if !errors.Is(err, hooks.ErrIllegalStateTransition) {
		t.Fatalf("expected ErrIllegalStateTransition for PUBLISHED->SCHEDULED, got %v", err)
	}
	// Non-status update (metrics_at) on PUBLISHED ScheduledPost must succeed with ZERO pre-update OldField SELECT!
	h.reset()
	if _, err := client.ScheduledPost.UpdateOneID("sp_1").SetMetricsAt(time.Now().UTC()).Save(ctx); err != nil {
		t.Fatalf("non-status ScheduledPost update failed: %v", err)
	}
	if stmts := h.snapshot(); len(stmts) == 0 || !strings.HasPrefix(strings.ToUpper(stmts[0].Query), "UPDATE") {
		t.Fatalf("non-status ScheduledPost update must NOT execute pre-update OldField SELECT! stmts=%+v", stmts)
	}

	// UNKNOWN_DELIVERY -> PROCESSING forbidden (INV-07), UNKNOWN_DELIVERY -> PUBLISHED allowed (reconciliation).
	h.queryHandler = func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"id", "organizationId", "channelConnectionId", "scheduledFor", "status", "caption", "idempotencyKey", "xLinksStrippedCount", "createdAt", "updatedAt"},
			[][]sqldriver.Value{{"sp_2", "org_1", "conn_1", time.Now().UTC(), "UNKNOWN_DELIVERY", "hi", "idem_2", int64(0), time.Now().UTC(), time.Now().UTC()}}, nil
	}
	_, err = client.ScheduledPost.UpdateOneID("sp_2").SetStatus(scheduledpost.StatusPROCESSING).Save(ctx)
	if !errors.Is(err, hooks.ErrIllegalStateTransition) {
		t.Fatalf("expected ErrIllegalStateTransition for UNKNOWN_DELIVERY->PROCESSING, got %v", err)
	}
	if _, err := client.ScheduledPost.UpdateOneID("sp_2").SetStatus(scheduledpost.StatusPUBLISHED).Save(ctx); err != nil {
		t.Fatalf("expected UNKNOWN_DELIVERY->PUBLISHED reconciliation to succeed, got %v", err)
	}
	if hooks.IsValidScheduledPostTransition("MISSED_WINDOW", "SCHEDULED") {
		t.Fatalf("MISSED_WINDOW must be terminal")
	}
}

// --- Capability 7: Soft-delete mutation hook ---

func TestSoftDeleteHookRewritesAndHonorsSkipSoftDelete(t *testing.T) {
	fixedNow := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	h := &stubSQLHarness{}
	client := newStubClient(t, h, hooks.WithClock(func() time.Time { return fixedNow }))
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:softdelete"})

	// Default delete on SocialSet rewrites to UPDATE ... SET "deletedAt" = $1 WHERE ... "deletedAt" IS NULL.
	h.reset()
	if err := client.SocialSet.DeleteOneID("set_1").Exec(ctx); err != nil {
		t.Fatalf("soft delete failed: %v", err)
	}
	stmts := h.snapshot()
	if len(stmts) != 1 || !strings.HasPrefix(strings.ToUpper(stmts[0].Query), "UPDATE") ||
		!strings.Contains(stmts[0].Query, `"deletedAt"`) || !strings.Contains(stmts[0].Query, "IS NULL") {
		t.Fatalf("expected soft-delete UPDATE SQL, got %+v", stmts)
	}

	// SkipSoftDelete performs a genuine hard DELETE.
	h.reset()
	if err := client.SocialSet.DeleteOneID("set_1").Exec(tenantctx.WithSkipSoftDelete(ctx)); err != nil {
		t.Fatalf("hard delete with SkipSoftDelete failed: %v", err)
	}
	stmts = h.snapshot()
	if len(stmts) != 1 || !strings.HasPrefix(strings.ToUpper(stmts[0].Query), "DELETE") {
		t.Fatalf("expected hard DELETE SQL with SkipSoftDelete, got %+v", stmts)
	}
}

// --- Capability 8: TransactionalAuditHook (in-tx, zero recursion, redaction, SkipAuditHook) ---

func TestTransactionalAuditHookInTxRedactionAndRecursionGuard(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)
	client.Use(hooks.TransactionalAuditHook(hooks.AuditConfig{
		Entities:        map[string]bool{ent.TypeCampaign: true, ent.TypeAuditLog: true, ent.TypeOutboxEvent: true},
		StrictRequireTx: true,
	}))

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID: "org_audit",
		UserID:         "user_audit",
		RequestID:      "req_123",
	})

	// 1. StrictRequireTx fails closed outside a transaction.
	_, err := client.Campaign.Create().SetOrganizationID("org_audit").SetName("Outside").SetObjective("O").Save(ctx)
	if !errors.Is(err, hooks.ErrAuditRequiresTx) {
		t.Fatalf("expected ErrAuditRequiresTx outside tx, got %v", err)
	}

	// 2. Inside a transaction: writes Campaign + AuditLog atomically, ZERO infinite recursion!
	h.reset()
	tx, err := client.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Campaign.Create().SetOrganizationID("org_audit").SetName("Inside").SetObjective("O").Save(ctx); err != nil {
		_ = tx.Rollback()
		t.Fatalf("in-tx create failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	stmts := h.snapshot()
	if len(stmts) != 2 {
		t.Fatalf("expected exactly 2 INSERTs (campaign + audit_log, zero recursion), got %d: %+v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[0].Query, `"campaign"`) || !strings.Contains(stmts[1].Query, `"audit_log"`) {
		t.Fatalf("expected campaign then audit_log INSERT, got %+v", stmts)
	}

	// 3. SkipAuditHook prevents double-auditing.
	h.reset()
	tx2, err := client.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Campaign.Create().SetOrganizationID("org_audit").SetName("Skipped").SetObjective("O").Save(tenantctx.WithSkipAuditHook(ctx)); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("skip-audit create failed: %v", err)
	}
	_ = tx2.Commit()
	if stmts := h.snapshot(); len(stmts) != 1 {
		t.Fatalf("expected only 1 INSERT with SkipAuditHook, got %d", len(stmts))
	}

	// 4. AuditExcluded entities (AuditLog, AuditOutbox, AuditDrainDelivery, OutboxEvent) NEVER recurse.
	for _, excluded := range []string{ent.TypeAuditLog, ent.TypeAuditOutbox, ent.TypeAuditDrainDelivery, ent.TypeOutboxEvent} {
		if !hooks.IsAuditExcludedEntity(excluded) {
			t.Fatalf("expected %s to be excluded from audit/outbox hooks", excluded)
		}
	}
}

// --- Capability 9: PostCommitHook (commit vs rollback vs panic) & EnqueueOutboxHook ---

func TestPostCommitAndEnqueueOutboxHooks(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)

	var postCommitCalls int
	client.Campaign.Use(hooks.PostCommitHook(func(_ context.Context, _ entgo.Mutation, _ entgo.Value) error {
		postCommitCalls++
		return nil
	}))
	client.Use(hooks.EnqueueOutboxHook(hooks.OutboxHookConfig{
		Entities:        map[string]bool{ent.TypeCampaign: true, ent.TypeOutboxEvent: true},
		StrictRequireTx: true,
	}))

	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:postcommit"})

	// 1. Rollback must NEVER invoke PostCommitHook callback!
	tx, err := client.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Campaign.Create().SetOrganizationID("org_1").SetName("Rollback").SetObjective("O").Save(ctx); err != nil {
		t.Fatal(err)
	}
	if postCommitCalls != 0 {
		t.Fatalf("PostCommitHook ran before Commit!")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if postCommitCalls != 0 {
		t.Fatalf("PostCommitHook ran after Rollback! calls=%d", postCommitCalls)
	}

	// 2. Commit invokes PostCommitHook strictly after Commit, and EnqueueOutboxHook wrote OutboxEvent in-tx with zero recursion.
	h.reset()
	tx2, err := client.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.Campaign.Create().SetOrganizationID("org_1").SetName("Commit").SetObjective("O").Save(ctx); err != nil {
		t.Fatal(err)
	}
	if postCommitCalls != 0 {
		t.Fatalf("PostCommitHook ran before tx2.Commit!")
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	if postCommitCalls != 1 {
		t.Fatalf("expected PostCommitHook to run once after Commit, got %d", postCommitCalls)
	}
	stmts := h.snapshot()
	if len(stmts) != 2 || !strings.Contains(stmts[1].Query, `"outbox_event"`) {
		t.Fatalf("expected campaign + outbox_event INSERTs, got %+v", stmts)
	}
}

// --- Capability 10: Sensitive-field redaction & SSRF URL validation ---

func TestOutboundURLHookAndRedaction(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:ssrf"})

	// Bad URLs rejected (SSRF, HTTP, credentials, fragment, private IP).
	badURLs := []string{
		"http://hooks.example.com/ingest",
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://localhost/hook",
		"https://internal.local/hook",
		"https://user:pass@hooks.example.com/hook",
		"https://hooks.example.com/hook#frag",
		"https://0x7f000001/hook",
	}
	for _, u := range badURLs {
		if _, err := client.AuditDrain.Create().
			SetOrganizationID("org_1").SetName("D").SetEndpoint(u).SetEncryptedSigningSecret("sealed").Save(ctx); err == nil {
			t.Fatalf("AuditDrain accepted unsafe URL %q", u)
		}
		if _, err := client.WebhookSubscription.Create().
			SetOrganizationID("org_1").SetName("W").SetURL(u).SetEvents([]string{"draft.published"}).SetEncryptedSecret("sealed").Save(ctx); err == nil {
			t.Fatalf("WebhookSubscription accepted unsafe URL %q", u)
		}
	}

	// Empty encrypted secrets rejected.
	if _, err := client.AuditDrain.Create().
		SetOrganizationID("org_1").SetName("D").SetEndpoint("https://logs.example.com/ingest").SetEncryptedSigningSecret("   ").Save(ctx); err == nil {
		t.Fatalf("AuditDrain accepted empty signing secret")
	}
	if _, err := client.WebhookSubscription.Create().
		SetOrganizationID("org_1").SetName("W").SetURL("https://hooks.example.com/shots").SetEvents([]string{"draft.published"}).SetEncryptedSecret("").Save(ctx); err == nil {
		t.Fatalf("WebhookSubscription accepted empty secret")
	}

	// Valid public HTTPS endpoints succeed.
	if _, err := client.AuditDrain.Create().
		SetOrganizationID("org_1").SetName("D").SetEndpoint("https://logs.example.com/ingest").SetEncryptedSigningSecret("iv.tag.cipher").Save(ctx); err != nil {
		t.Fatalf("AuditDrain valid create failed: %v", err)
	}
	if _, err := client.WebhookSubscription.Create().
		SetOrganizationID("org_1").SetName("W").SetURL("https://hooks.example.test/shots").SetEvents([]string{"draft.published"}).SetEncryptedSecret("iv.tag.cipher").Save(ctx); err != nil {
		t.Fatalf("WebhookSubscription valid create failed: %v", err)
	}

	// RedactMap redacts nested sensitive fields and raw bytes.
	redacted := hooks.RedactMap(map[string]any{
		"name":                   "SIEM",
		"encryptedSigningSecret": "raw-secret",
		"nested": map[string]any{
			"api_key": "sk_live_123",
			"safe":    "ok",
		},
		"raw": []byte("secret-bytes"),
	})
	if redacted["name"] != "SIEM" || redacted["encryptedSigningSecret"] != hooks.RedactedPlaceholder || redacted["raw"] != hooks.RedactedPlaceholder {
		t.Fatalf("unexpected redaction result: %+v", redacted)
	}
	nested := redacted["nested"].(map[string]any)
	if nested["api_key"] != hooks.RedactedPlaceholder || nested["safe"] != "ok" {
		t.Fatalf("unexpected nested redaction: %+v", nested)
	}
}

// --- Compatibility: Existing ad-hoc fault-injection hooks & ReadOnlyMutationHook & Concurrency ---

func TestFaultInjectionCompatibilityAndReadOnlyHook(t *testing.T) {
	h := &stubSQLHarness{}
	client := newStubClient(t, h)

	injectedErr := errors.New("injected fault")
	client.Campaign.Use(func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			return nil, injectedErr
		})
	})

	_, err := client.Campaign.Create().SetOrganizationID("org_1").SetName("C").SetObjective("O").Save(context.Background())
	if !errors.Is(err, injectedErr) {
		t.Fatalf("expected ad-hoc fault-injection hook error, got %v", err)
	}

	// ReadOnlyMutationHook blocks writes when context carries WithReadOnlyMutations.
	roClient := newStubClient(t, h)
	roCtx := hooks.WithReadOnlyMutations(context.Background(), "PUBLISHING_PAUSED")
	_, err = roClient.Campaign.Create().SetOrganizationID("org_1").SetName("C").SetObjective("O").Save(roCtx)
	if !errors.Is(err, hooks.ErrReadOnlyMode) {
		t.Fatalf("expected ErrReadOnlyMode, got %v", err)
	}

	// Concurrent mutations under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_race"})
			if _, err := roClient.Campaign.Create().SetOrganizationID("org_race").SetName("Race").SetObjective("O").Save(ctx); err != nil {
				t.Errorf("concurrent create failed: %v", err)
			}
		}()
	}
	wg.Wait()
}
