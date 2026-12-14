package interceptors_test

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

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/interceptors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type recordedQuery struct {
	Query string
	Args  []sqldriver.NamedValue
}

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

type stubQueryHarness struct {
	mu           sync.Mutex
	queries      []recordedQuery
	queryHandler func(query string, args []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error)
}

func (h *stubQueryHarness) snapshot() []recordedQuery {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]recordedQuery, len(h.queries))
	copy(out, h.queries)
	return out
}

func (h *stubQueryHarness) reset() {
	h.mu.Lock()
	h.queries = nil
	h.mu.Unlock()
}

type stubConnector struct{ h *stubQueryHarness }

func (c *stubConnector) Connect(context.Context) (sqldriver.Conn, error) {
	return &stubConn{h: c.h}, nil
}
func (c *stubConnector) Driver() sqldriver.Driver { return nil }

type stubConn struct{ h *stubQueryHarness }

func (c *stubConn) Prepare(string) (sqldriver.Stmt, error) { return nil, errors.New("unused") }
func (c *stubConn) Close() error                           { return nil }
func (c *stubConn) Begin() (sqldriver.Tx, error)           { return nil, errors.New("unused") }
func (c *stubConn) QueryContext(_ context.Context, query string, args []sqldriver.NamedValue) (sqldriver.Rows, error) {
	c.h.mu.Lock()
	c.h.queries = append(c.h.queries, recordedQuery{Query: query, Args: args})
	fn := c.h.queryHandler
	c.h.mu.Unlock()
	if fn != nil {
		cols, rows, err := fn(query, args)
		if err != nil {
			return nil, err
		}
		return &stubRows{cols: cols, data: rows}, nil
	}
	if strings.Contains(strings.ToUpper(query), "COUNT(") {
		return &stubRows{cols: []string{"count"}, data: [][]sqldriver.Value{{int64(3)}}}, nil
	}
	return &stubRows{cols: []string{"id"}, data: nil}, nil
}

func newStubClient(t *testing.T, h *stubQueryHarness, opts ...interceptors.Option) *ent.Client {
	t.Helper()
	db := stdsql.OpenDB(&stubConnector{h: h})
	t.Cleanup(func() { _ = db.Close() })
	drv := entsql.OpenDB(dialect.Postgres, db)
	client := ent.NewClient(ent.Driver(drv))
	client.Intercept(interceptors.DefaultInterceptors(opts...)...)
	return client
}

// --- Interceptor 1: SoftDeleteInterceptor ---

func TestSoftDeleteInterceptorFiltersAndHonorsIncludeSoftDeleted(t *testing.T) {
	h := &stubQueryHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:softdelete"})

	// SocialSet query appends `"deletedAt" IS NULL`.
	h.reset()
	if _, err := client.SocialSet.Query().All(ctx); err != nil {
		t.Fatalf("SocialSet query failed: %v", err)
	}
	qs := h.snapshot()
	if len(qs) != 1 || !strings.Contains(qs[0].Query, `"deletedAt" IS NULL`) {
		t.Fatalf("expected deletedAt IS NULL on SocialSet query, got %+v", qs)
	}

	// DocSyncItem query appends `"deleted_at" IS NULL` (snake_case).
	h.reset()
	if _, err := client.DocSyncItem.Query().All(ctx); err != nil {
		t.Fatalf("DocSyncItem query failed: %v", err)
	}
	qs = h.snapshot()
	if len(qs) != 1 || !strings.Contains(qs[0].Query, `"deleted_at" IS NULL`) {
		t.Fatalf("expected deleted_at IS NULL on DocSyncItem query, got %+v", qs)
	}

	// IncludeSoftDeleted bypasses deleted_at filter.
	h.reset()
	if _, err := client.SocialSet.Query().All(tenantctx.WithIncludeSoftDeleted(ctx)); err != nil {
		t.Fatalf("IncludeSoftDeleted query failed: %v", err)
	}
	qs = h.snapshot()
	if len(qs) != 1 || strings.Contains(qs[0].Query, `"deletedAt" IS NULL`) {
		t.Fatalf("IncludeSoftDeleted should omit deletedAt filter, got %+v", qs)
	}

	// ScheduledPost is NOT filtered by default (deleted_at tracks remote platform deletion).
	h.reset()
	if _, err := client.ScheduledPost.Query().All(ctx); err != nil {
		t.Fatalf("ScheduledPost query failed: %v", err)
	}
	qs = h.snapshot()
	if len(qs) != 1 || strings.Contains(qs[0].Query, `"deletedAt" IS NULL`) {
		t.Fatalf("ScheduledPost should not be filtered by SoftDeleteInterceptor, got %+v", qs)
	}
}

// --- Interceptor 2: DefaultLimitInterceptor ---

func TestDefaultLimitInterceptorCapsUnboundedAllWithoutBreakingOtherOps(t *testing.T) {
	h := &stubQueryHarness{}
	client := newStubClient(t, h)
	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:default-limit"})

	// 1. Unbounded All() gets LIMIT 500.
	h.reset()
	if _, err := client.Campaign.Query().All(ctx); err != nil {
		t.Fatalf("unbounded All failed: %v", err)
	}
	if q := h.snapshot()[0].Query; !strings.Contains(q, "LIMIT 500") {
		t.Fatalf("expected LIMIT 500 on unbounded All(), got: %s", q)
	}

	// 2. Explicit Limit(25) is preserved.
	h.reset()
	if _, err := client.Campaign.Query().Limit(25).All(ctx); err != nil {
		t.Fatalf("bounded All failed: %v", err)
	}
	if q := h.snapshot()[0].Query; !strings.Contains(q, "LIMIT 25") || strings.Contains(q, "LIMIT 500") {
		t.Fatalf("expected explicit LIMIT 25 preserved, got: %s", q)
	}

	// 3. AllowUnboundedQuery bypasses default limit.
	h.reset()
	if _, err := client.Campaign.Query().All(tenantctx.WithAllowUnboundedQuery(ctx)); err != nil {
		t.Fatalf("AllowUnboundedQuery All failed: %v", err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT") {
		t.Fatalf("expected no LIMIT with AllowUnboundedQuery, got: %s", q)
	}

	// 4. NEVER interferes with Count, Exist, Only, First, IDs, Aggregate, or GroupBy!
	h.reset()
	if _, err := client.Campaign.Query().Count(ctx); err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") {
		t.Fatalf("Count must never receive LIMIT 500: %s", q)
	}

	h.reset()
	if _, err := client.Campaign.Query().Exist(ctx); err != nil {
		t.Fatalf("Exist failed: %v", err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") || !strings.Contains(q, "LIMIT 1") {
		t.Fatalf("Exist must use LIMIT 1, never LIMIT 500: %s", q)
	}

	h.reset()
	_, _ = client.Campaign.Query().Only(ctx)
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") || !strings.Contains(q, "LIMIT 2") {
		t.Fatalf("Only must use LIMIT 2, never LIMIT 500: %s", q)
	}

	h.reset()
	_, _ = client.Campaign.Query().First(ctx)
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") || !strings.Contains(q, "LIMIT 1") {
		t.Fatalf("First must use LIMIT 1, never LIMIT 500: %s", q)
	}

	h.reset()
	if _, err := client.Campaign.Query().IDs(ctx); err != nil {
		t.Fatalf("IDs failed: %v", err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") {
		t.Fatalf("IDs must not receive LIMIT 500: %s", q)
	}

	h.reset()
	var aggOut []struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}
	h.queryHandler = func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		return []string{"status", "count"}, nil, nil
	}
	if err := client.Campaign.Query().GroupBy(campaign.FieldStatus).Aggregate(ent.Count()).Scan(ctx, &aggOut); err != nil {
		t.Fatalf("GroupBy/Aggregate failed: %v", err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, "LIMIT 500") {
		t.Fatalf("GroupBy/Aggregate must never receive LIMIT 500: %s", q)
	}
}

// --- Interceptor 3: ObservabilityInterceptor (OTel span, slow-query warn, QueryCounter N+1) ---

func TestObservabilityInterceptorSpanSlowWarnAndQueryCounter(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	h := &stubQueryHarness{
		queryHandler: func(string, []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
			time.Sleep(10 * time.Millisecond)
			return []string{"id"}, nil, nil
		},
	}
	client := newStubClient(t, h,
		interceptors.WithTracer(tp.Tracer("test")),
		interceptors.WithLogger(logger),
		interceptors.WithSlowQueryThreshold(5*time.Millisecond),
		interceptors.WithNPlusOneWarnThreshold(2),
	)

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_obs"})
	ctx, counter := interceptors.WithQueryCounter(ctx, nil)
	secretFilter := "TOP_SECRET_QUERY_PARAM_999"

	for i := 0; i < 3; i++ {
		if _, err := client.Campaign.Query().Where(campaign.Name(secretFilter)).All(ctx); err != nil {
			t.Fatalf("query %d failed: %v", i, err)
		}
	}

	if counter.Total() != 3 {
		t.Fatalf("expected QueryCounter total=3, got %d", counter.Total())
	}
	byEntity := counter.SnapshotByEntity()
	if byEntity["Campaign"] != 3 {
		t.Fatalf("expected Campaign count=3, got %+v", byEntity)
	}

	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("expected 3 query spans, got %d", len(spans))
	}
	if spans[0].Name != "ent.query.platform.Campaign.All" {
		t.Fatalf("unexpected query span name: %q", spans[0].Name)
	}

	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "slow ent query") {
		t.Fatalf("expected slow-query warning, got: %s", logOutput)
	}
	if !strings.Contains(logOutput, "possible N+1") {
		t.Fatalf("expected N+1 query count warning, got: %s", logOutput)
	}
	if strings.Contains(logOutput, secretFilter) {
		t.Fatalf("slow-query log leaked SQL parameter PII! log=%s", logOutput)
	}
}

// --- Interceptor 4: TenantTraversalInterceptor (root, traversal, eager load, singleton, Apikey, global) ---

func TestTenantTraversalInterceptorRootTraversalEagerLoadAndShapes(t *testing.T) {
	h := &stubQueryHarness{}
	client := newStubClient(t, h)

	ctxOrg := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_iso"})

	// 1. Standard org-scoped query adds `"organizationId" = $...`.
	h.reset()
	if _, err := client.Campaign.Query().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	qs := h.snapshot()
	if len(qs) != 1 || !strings.Contains(qs[0].Query, `"organizationId" =`) {
		t.Fatalf("expected organizationId filter on Campaign query, got %+v", qs)
	}

	// 2. Graph traversal (ChannelConnection -> QueryScheduledPosts) filters BOTH hops!
	h.reset()
	if _, err := client.ChannelConnection.Query().QueryScheduledPosts().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	qs = h.snapshot()
	if len(qs) != 1 || strings.Count(qs[0].Query, `"organizationId" =`) < 2 {
		t.Fatalf("expected organizationId filter on BOTH traversal hops, got: %s", qs[0].Query)
	}

	// 3. Eager load (ScheduledPost -> WithChannelConnection) filters BOTH root and eager-loaded edge!
	h.reset()
	h.queryHandler = func(query string, _ []sqldriver.NamedValue) ([]string, [][]sqldriver.Value, error) {
		if strings.Contains(query, `"scheduled_post"`) {
			return []string{"id", "organizationId", "channelConnectionId", "scheduledFor", "status", "caption", "idempotencyKey", "xLinksStrippedCount", "createdAt", "updatedAt"},
				[][]sqldriver.Value{{"sp_1", "org_iso", "conn_1", time.Now().UTC(), "SCHEDULED", "hi", "idem", int64(0), time.Now().UTC(), time.Now().UTC()}}, nil
		}
		return []string{"id"}, nil, nil
	}
	if _, err := client.ScheduledPost.Query().WithChannelConnection().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	qs = h.snapshot()
	if len(qs) != 2 {
		t.Fatalf("expected 2 queries (root + eager load), got %d: %+v", len(qs), qs)
	}
	if !strings.Contains(qs[0].Query, `"organizationId" =`) || !strings.Contains(qs[1].Query, `"organizationId" =`) {
		t.Fatalf("expected organizationId filter on both root and eager load, got %+v", qs)
	}

	// 4. Singleton (WorkspaceSettings) and Apikey (referenceId) and Global (User).
	h.queryHandler = nil
	h.reset()
	if _, err := client.WorkspaceSettings.Query().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	if q := h.snapshot()[0].Query; !strings.Contains(q, `"organizationId" =`) {
		t.Fatalf("expected singleton organizationId filter, got %s", q)
	}

	h.reset()
	if _, err := client.Apikey.Query().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	if q := h.snapshot()[0].Query; !strings.Contains(q, `"referenceId" =`) {
		t.Fatalf("expected Apikey referenceId filter, got %s", q)
	}

	h.reset()
	if _, err := client.User.Query().All(ctxOrg); err != nil {
		t.Fatal(err)
	}
	if q := h.snapshot()[0].Query; strings.Contains(q, `"organizationId"`) {
		t.Fatalf("global User query must not receive organizationId filter: %s", q)
	}

	// 5. TenantViewer with empty OrganizationID fails closed on tenant-scoped entities!
	emptyViewerCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{})
	if _, err := client.Campaign.Query().All(emptyViewerCtx); !errors.Is(err, interceptors.ErrMissingTenantOrganizationID) {
		t.Fatalf("expected ErrMissingTenantOrganizationID for empty org TenantViewer, got %v", err)
	}

	// 6. SystemViewer passes through.
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "maintenance:test"})
	if _, err := client.Campaign.Query().All(sysCtx); err != nil {
		t.Fatalf("SystemViewer query should pass through, got %v", err)
	}
}

// --- Interceptor 5: ReadOnlyGuardInterceptor + Concurrency ---

func TestReadOnlyGuardInterceptorAndConcurrency(t *testing.T) {
	h := &stubQueryHarness{}
	paused := false
	client := newStubClient(t, h, interceptors.WithReadOnlyGuardConfig(interceptors.ReadOnlyGuardConfig{
		IsBlocked: func(_ context.Context, _, _ string) (string, bool) {
			if paused {
				return "MAINTENANCE_PAUSED", true
			}
			return "", false
		},
		AllowEntities:        map[string]bool{ent.TypeWorkspaceSettings: true},
		AllowDiagnosticPaths: true,
	}))

	ctx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:readonly-guard"})

	// Normal mode succeeds.
	if _, err := client.Campaign.Query().All(ctx); err != nil {
		t.Fatalf("normal query failed: %v", err)
	}

	// Context maintenance guard blocks Campaign, allows allowlisted WorkspaceSettings, allows diagnostic path.
	guardCtx := interceptors.WithMaintenanceGuard(ctx, "restore in progress")
	if _, err := client.Campaign.Query().All(guardCtx); !errors.Is(err, interceptors.ErrMaintenanceBlocked) {
		t.Fatalf("expected ErrMaintenanceBlocked under maintenance guard, got %v", err)
	}
	if _, err := client.WorkspaceSettings.Query().All(guardCtx); err != nil {
		t.Fatalf("allowlisted entity should bypass maintenance guard: %v", err)
	}
	if _, err := client.Campaign.Query().All(interceptors.WithReadOnlyDiagnosticPath(guardCtx)); err != nil {
		t.Fatalf("diagnostic path should bypass maintenance guard when enabled: %v", err)
	}

	// Dynamic pause flag blocks Campaign.
	paused = true
	if _, err := client.Campaign.Query().All(ctx); !errors.Is(err, interceptors.ErrMaintenanceBlocked) {
		t.Fatalf("expected ErrMaintenanceBlocked when dynamic pause active, got %v", err)
	}
	paused = false

	// Concurrent queries under -race with shared QueryCounter.
	raceCtx, counter := interceptors.WithQueryCounter(tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{OrganizationID: "org_r"}), nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := client.Campaign.Query().All(raceCtx); err != nil {
				t.Errorf("concurrent query failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if counter.Total() != 8 {
		t.Fatalf("expected 8 concurrent queries counted, got %d", counter.Total())
	}
}
