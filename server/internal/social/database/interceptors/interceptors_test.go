package interceptors_test

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/interceptors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/post"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type recordedSQL struct {
	query string
	args  []any
}

type mockRows struct {
	cols   []string
	data   [][]any
	cursor int
}

func (r *mockRows) Close() error                               { return nil }
func (r *mockRows) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }
func (r *mockRows) Columns() ([]string, error)                 { return r.cols, nil }
func (r *mockRows) Err() error                                 { return nil }
func (r *mockRows) NextResultSet() bool                        { return false }
func (r *mockRows) Next() bool {
	if r.cursor >= len(r.data) {
		return false
	}
	r.cursor++
	return true
}

func (r *mockRows) Scan(dest ...any) error {
	row := r.data[r.cursor-1]
	for i := range dest {
		if i >= len(row) {
			break
		}
		switch d := dest[i].(type) {
		case *stdsql.NullString:
			if s, ok := row[i].(string); ok {
				d.String = s
				d.Valid = true
			}
		case *stdsql.NullInt64:
			if n, ok := row[i].(int64); ok {
				d.Int64 = n
				d.Valid = true
			}
		case *int:
			if n, ok := row[i].(int); ok {
				*d = n
			}
		case *string:
			if s, ok := row[i].(string); ok {
				*d = s
			}
		}
	}
	return nil
}

type mockDriver struct {
	mu           sync.Mutex
	queries      []recordedSQL
	queryHandler func(query string, args []any) (*mockRows, error)
}

func (d *mockDriver) Dialect() string                        { return dialect.Postgres }
func (d *mockDriver) Close() error                           { return nil }
func (d *mockDriver) Tx(context.Context) (dialect.Tx, error) { return nil, nil }
func (d *mockDriver) Exec(_ context.Context, _ string, _, _ any) error {
	return nil
}

func (d *mockDriver) Query(_ context.Context, query string, args, v any) error {
	d.mu.Lock()
	argSlice, _ := args.([]any)
	d.queries = append(d.queries, recordedSQL{query: query, args: append([]any(nil), argSlice...)})
	handler := d.queryHandler
	d.mu.Unlock()

	rows := &mockRows{}
	if handler != nil {
		var err error
		rows, err = handler(query, argSlice)
		if err != nil {
			return err
		}
	}
	if target, ok := v.(*entsql.Rows); ok {
		target.ColumnScanner = rows
	}
	return nil
}

func newTestClient(drv dialect.Driver, ics ...ent.Interceptor) *ent.Client {
	c := ent.NewClient(ent.Driver(drv))
	if len(ics) > 0 {
		c.Intercept(ics...)
	}
	return c
}

func sysCtx() context.Context {
	return tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: "test:social-interceptors",
		Source: "interceptors_test",
	})
}

func TestSoftDeleteInterceptorFiltersRootTraversalsAndEagerLoads(t *testing.T) {
	t.Parallel()

	t.Run("appends deletedAt IS NULL on root query and respects IncludeSoftDeleted", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, interceptors.SoftDeleteInterceptor())

		if _, err := client.Post.Query().All(sysCtx()); err != nil {
			t.Fatalf("query failed: %v", err)
		}
		if len(drv.queries) != 1 || !strings.Contains(drv.queries[0].query, `"deletedAt" IS NULL`) {
			t.Fatalf("expected deletedAt IS NULL filter on Post query, got: %+v", drv.queries)
		}

		// WithIncludeSoftDeleted bypasses deletedAt IS NULL.
		ctx := tenantctx.WithIncludeSoftDeleted(sysCtx())
		if _, err := client.Post.Query().All(ctx); err != nil {
			t.Fatalf("include soft-deleted query failed: %v", err)
		}
		if strings.Contains(drv.queries[1].query, `"deletedAt" IS NULL`) {
			t.Fatalf("expected WithIncludeSoftDeleted to omit deletedAt filter, got: %s", drv.queries[1].query)
		}
	})

	t.Run("applies to every hop of graph traversal and eager loads", func(t *testing.T) {
		drv := &mockDriver{
			queryHandler: func(query string, _ []any) (*mockRows, error) {
				if strings.Contains(query, `FROM "Post"`) {
					return &mockRows{
						cols: []string{"id", "organizationId", "integrationId"},
						data: [][]any{{"post_1", "soc_1", "int_1"}},
					}, nil
				}
				return &mockRows{}, nil
			},
		}
		client := newTestClient(drv, interceptors.SoftDeleteInterceptor())

		// Graph traversal: Organization -> Integration -> Posts (all three soft-deletable).
		if _, err := client.Organization.Query().QueryIntegration().QueryPosts().All(sysCtx()); err != nil {
			t.Fatalf("traversal query failed: %v", err)
		}
		if len(drv.queries) != 1 {
			t.Fatalf("expected 1 SQL query for traversal, got %d", len(drv.queries))
		}
		if count := strings.Count(drv.queries[0].query, `"deletedAt" IS NULL`); count < 3 {
			t.Fatalf("expected deletedAt IS NULL on all 3 traversal hops, got count=%d in SQL: %s", count, drv.queries[0].query)
		}

		// Eager load: Post -> WithIntegration().
		drv.queries = nil
		if _, err := client.Post.Query().WithIntegration().All(sysCtx()); err != nil {
			t.Fatalf("eager-load query failed: %v", err)
		}
		if len(drv.queries) < 2 {
			t.Fatalf("expected 2 SQL queries (root Post + eager Integration), got %d", len(drv.queries))
		}
		for i, q := range drv.queries {
			if !strings.Contains(q.query, `"deletedAt" IS NULL`) {
				t.Errorf("query[%d] missing deletedAt IS NULL filter: %s", i, q.query)
			}
		}
	})

	t.Run("does not append deletedAt filter on entities without deletedAt column", func(t *testing.T) {
		drv := &mockDriver{}
		client := newTestClient(drv, interceptors.SoftDeleteInterceptor())

		if _, err := client.Credits.Query().All(sysCtx()); err != nil {
			t.Fatalf("credits query failed: %v", err)
		}
		if strings.Contains(drv.queries[0].query, `"deletedAt"`) {
			t.Fatalf("unexpected deletedAt filter on Credits (no deletedAt column): %s", drv.queries[0].query)
		}
	})
}

func TestDefaultLimitInterceptorCapsOnlyUnboundedAllQueries(t *testing.T) {
	t.Parallel()

	drv := &mockDriver{
		queryHandler: func(query string, _ []any) (*mockRows, error) {
			if strings.Contains(query, "COUNT(") {
				return &mockRows{cols: []string{"count"}, data: [][]any{{int64(3)}}}, nil
			}
			if strings.Contains(query, `LIMIT 1`) || strings.Contains(query, `LIMIT 2`) {
				return &mockRows{cols: []string{"id"}, data: [][]any{{"post_1"}}}, nil
			}
			return &mockRows{}, nil
		},
	}
	client := newTestClient(drv, interceptors.DefaultLimitInterceptor())

	// 1. Unbounded All -> capped at LIMIT 500.
	if _, err := client.Post.Query().All(sysCtx()); err != nil {
		t.Fatalf("unbounded All failed: %v", err)
	}
	if !strings.Contains(drv.queries[0].query, "LIMIT 500") {
		t.Errorf("expected LIMIT 500 on unbounded All, got: %s", drv.queries[0].query)
	}

	// 2. Explicit Limit(25) -> preserved.
	if _, err := client.Post.Query().Limit(25).All(sysCtx()); err != nil {
		t.Fatalf("explicit limit All failed: %v", err)
	}
	if !strings.Contains(drv.queries[1].query, "LIMIT 25") {
		t.Errorf("expected LIMIT 25 to be preserved, got: %s", drv.queries[1].query)
	}

	// 3. AllowUnboundedQuery -> no LIMIT injected.
	unboundedCtx := tenantctx.WithAllowUnboundedQuery(sysCtx())
	if _, err := client.Post.Query().All(unboundedCtx); err != nil {
		t.Fatalf("AllowUnboundedQuery All failed: %v", err)
	}
	if strings.Contains(drv.queries[2].query, "LIMIT") {
		t.Errorf("expected no LIMIT with AllowUnboundedQuery, got: %s", drv.queries[2].query)
	}

	// 4. Count -> NEVER gets LIMIT 500.
	if _, err := client.Post.Query().Count(sysCtx()); err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if strings.Contains(drv.queries[3].query, "LIMIT 500") {
		t.Errorf("Count must never be capped with LIMIT 500: %s", drv.queries[3].query)
	}

	// 5. Exist -> keeps LIMIT 1, never LIMIT 500.
	if _, err := client.Post.Query().Exist(sysCtx()); err != nil {
		t.Fatalf("Exist failed: %v", err)
	}
	if strings.Contains(drv.queries[4].query, "LIMIT 500") || !strings.Contains(drv.queries[4].query, "LIMIT 1") {
		t.Errorf("Exist must use LIMIT 1, got: %s", drv.queries[4].query)
	}

	// 6. Only -> keeps LIMIT 2, never LIMIT 500.
	if _, err := client.Post.Query().Only(sysCtx()); err != nil {
		t.Fatalf("Only failed: %v", err)
	}
	if strings.Contains(drv.queries[5].query, "LIMIT 500") || !strings.Contains(drv.queries[5].query, "LIMIT 2") {
		t.Errorf("Only must use LIMIT 2, got: %s", drv.queries[5].query)
	}

	// 7. First -> keeps LIMIT 1, never LIMIT 500.
	if _, err := client.Post.Query().First(sysCtx()); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	if strings.Contains(drv.queries[6].query, "LIMIT 500") || !strings.Contains(drv.queries[6].query, "LIMIT 1") {
		t.Errorf("First must use LIMIT 1, got: %s", drv.queries[6].query)
	}

	// 8. GroupBy / Aggregate -> NEVER gets LIMIT 500.
	var agg []struct {
		State string `json:"state"`
		Count int    `json:"count"`
	}
	if err := client.Post.Query().GroupBy(post.FieldState).Aggregate(ent.Count()).Scan(sysCtx(), &agg); err != nil {
		t.Fatalf("GroupBy Aggregate failed: %v", err)
	}
	if strings.Contains(drv.queries[7].query, "LIMIT 500") {
		t.Errorf("Aggregate must never be capped with LIMIT 500: %s", drv.queries[7].query)
	}
}

func TestObservabilityInterceptorTracingSlowQueryAndNPlusOneCounter(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	calls := 0
	clock := func() time.Time {
		calls++
		// Make the first query slow (300ms), subsequent queries fast (5ms).
		if calls == 1 {
			return base
		}
		if calls == 2 {
			return base.Add(300 * time.Millisecond)
		}
		return base.Add(time.Duration(calls) * 5 * time.Millisecond)
	}

	drv := &mockDriver{}
	client := newTestClient(drv, interceptors.ObservabilityInterceptor(
		interceptors.WithObservabilityTracer(tp.Tracer("test")),
		interceptors.WithObservabilityLogger(logger),
		interceptors.WithObservabilityClock(clock),
		interceptors.WithObservabilitySlowThreshold(250*time.Millisecond),
		interceptors.WithObservabilityQueryCountWarn(3),
	))

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_1",
		SocialOrganizationID: "soc_1",
		RequestID:            "req_q_1",
	})
	ctx, counter := interceptors.WithQueryCounter(ctx)

	for range 4 {
		if _, err := client.Post.Query().Where(post.Content("sensitive-user-draft-pii")).Limit(10).All(ctx); err != nil {
			t.Fatalf("query failed: %v", err)
		}
	}

	if counter.Count() != 4 || interceptors.QueryCountFromContext(ctx) != 4 {
		t.Fatalf("expected query count 4, got counter=%d ctx=%d", counter.Count(), interceptors.QueryCountFromContext(ctx))
	}

	spans := exporter.GetSpans()
	if len(spans) != 4 {
		t.Fatalf("expected 4 spans, got %d", len(spans))
	}
	if spans[0].Name != "ent.query.social.Post.All" {
		t.Errorf("span name = %q, want ent.query.social.Post.All", spans[0].Name)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "slow social ent query") {
		t.Errorf("expected slow-query warning log, got: %s", logged)
	}
	if count := strings.Count(logged, "potential N+1"); count != 1 {
		t.Errorf("expected exactly 1 N+1 warning once threshold exceeded, got %d in: %s", count, logged)
	}
	if strings.Contains(logged, "sensitive-user-draft-pii") {
		t.Fatalf("query parameter PII leaked into observability log: %s", logged)
	}
}

func TestTenantTraversalInterceptorFiltersOrgIDShortOrgIDAndTraversals(t *testing.T) {
	t.Parallel()

	drv := &mockDriver{
		queryHandler: func(query string, _ []any) (*mockRows, error) {
			if strings.Contains(query, `FROM "Post"`) {
				return &mockRows{
					cols: []string{"id", "organizationId", "integrationId"},
					data: [][]any{{"post_1", "soc_A", "int_1"}},
				}, nil
			}
			return &mockRows{}, nil
		},
	}
	client := newTestClient(drv, interceptors.TenantTraversalInterceptor())

	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_A",
		SocialOrganizationID: "soc_A",
	})

	// 1. organization_id table (Integration).
	if _, err := client.Integration.Query().All(ctxA); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(drv.queries[0].query, `"organizationId" = $1`) || len(drv.queries[0].args) == 0 || drv.queries[0].args[0] != "soc_A" {
		t.Errorf("expected organizationId = soc_A filter, got sql=%s args=%v", drv.queries[0].query, drv.queries[0].args)
	}

	// 2. org_id table (Tags).
	if _, err := client.Tags.Query().All(ctxA); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(drv.queries[1].query, `"orgId" = $1`) || len(drv.queries[1].args) == 0 || drv.queries[1].args[0] != "soc_A" {
		t.Errorf("expected orgId = soc_A filter on Tags, got sql=%s args=%v", drv.queries[1].query, drv.queries[1].args)
	}

	// 3. Organization table itself filters on id = SocialOrganizationID.
	if _, err := client.Organization.Query().All(ctxA); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(drv.queries[2].query, `"id" = $1`) || len(drv.queries[2].args) == 0 || drv.queries[2].args[0] != "soc_A" {
		t.Errorf("expected id = soc_A filter on Organization, got sql=%s args=%v", drv.queries[2].query, drv.queries[2].args)
	}

	// 4. Graph traversal + eager load (Post -> WithIntegration) scopes BOTH root and eager query.
	drv.queries = nil
	if _, err := client.Post.Query().WithIntegration().All(ctxA); err != nil {
		t.Fatal(err)
	}
	if len(drv.queries) < 2 {
		t.Fatalf("expected 2 queries (Post + eager Integration), got %d", len(drv.queries))
	}
	for i, q := range drv.queries {
		if !strings.Contains(q.query, `"organizationId" =`) {
			t.Errorf("eager query[%d] missing tenant organizationId predicate: %s", i, q.query)
		}
	}

	// 5. SystemViewer bypasses tenant filter.
	drv.queries = nil
	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "social:token-refresh"})
	if _, err := client.Integration.Query().All(sysCtx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(drv.queries[0].query, "WHERE") {
		t.Errorf("SystemViewer should not be constrained by tenant WHERE filter: %s", drv.queries[0].query)
	}

	// 6. TenantViewer with empty SocialOrganizationID (even with platform OrganizationID set) fails closed (#34).
	drv.queries = nil
	emptySocialCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_A",
		SocialOrganizationID: "",
	})
	if _, err := client.Integration.Query().All(emptySocialCtx); !errors.Is(err, tenantctx.ErrMissingSocialOrganizationID) {
		t.Fatalf("expected ErrMissingSocialOrganizationID for empty SocialOrganizationID, got %v", err)
	}
	if len(drv.queries) != 0 {
		t.Fatalf("expected zero SQL queries on empty SocialOrganizationID, got %d", len(drv.queries))
	}
}

func TestReadOnlyGuardInterceptorEnforcesMaintenanceAndDiagnosticPaths(t *testing.T) {
	t.Parallel()

	paused := false
	drv := &mockDriver{}
	client := newTestClient(drv, interceptors.ReadOnlyGuardInterceptor(
		interceptors.WithGuardMaintenanceChecker(func(context.Context) (bool, string) {
			if paused {
				return true, "MAINTENANCE_PAUSED"
			}
			return false, ""
		}),
	))

	// Normal mode succeeds.
	if _, err := client.Organization.Query().All(sysCtx()); err != nil {
		t.Fatalf("expected query to succeed in normal mode, got %v", err)
	}

	// Context maintenance pause blocks query.
	pausedCtx := interceptors.WithMaintenancePaused(sysCtx(), "PUBLISHING_PAUSED")
	if _, err := client.Organization.Query().All(pausedCtx); !errors.Is(err, interceptors.ErrMaintenancePaused) {
		t.Fatalf("expected ErrMaintenancePaused, got %v", err)
	}

	// Read-only diagnostic path bypasses maintenance pause for safe inspection.
	diagCtx := interceptors.WithReadOnlyDiagnostic(pausedCtx)
	if _, err := client.Organization.Query().All(diagCtx); err != nil {
		t.Fatalf("expected read-only diagnostic query to succeed during pause, got %v", err)
	}

	// Dynamic client-level maintenance checker blocks query.
	paused = true
	if _, err := client.Organization.Query().All(sysCtx()); !errors.Is(err, interceptors.ErrMaintenancePaused) {
		t.Fatalf("expected ErrMaintenancePaused from client checker, got %v", err)
	}

	// AllowReadsInMaintenance permits queries even while paused.
	allowClient := newTestClient(&mockDriver{}, interceptors.ReadOnlyGuardInterceptor(
		interceptors.WithGuardMaintenanceChecker(func(context.Context) (bool, string) { return true, "MAINTENANCE_PAUSED" }),
		interceptors.WithGuardAllowReadsInMaintenance(true),
	))
	if _, err := allowClient.Organization.Query().All(sysCtx()); err != nil {
		t.Fatalf("expected query to succeed with AllowReadsInMaintenance, got %v", err)
	}
}
