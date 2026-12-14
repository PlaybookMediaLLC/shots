package dbtest

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func TestMain(m *testing.M) {
	code := m.Run()
	_ = CleanupTemplates()
	_ = CloseSharedPools()
	os.Exit(code)
}

func TestValidateTestDatabaseURLSafety(t *testing.T) {
	t.Parallel()

	valid := []struct {
		name   string
		rawURL string
		wantDB string
	}{
		{
			name:   "postgres URI with test database",
			rawURL: "postgres://postgres:postgres@127.0.0.1:5432/shots_test?sslmode=disable",
			wantDB: "shots_test",
		},
		{
			name:   "postgresql URI with uppercase TEST",
			rawURL: "postgresql://localhost:5432/Platform_TEST_DB",
			wantDB: "Platform_TEST_DB",
		},
		{
			name:   "libpq key-value format",
			rawURL: "host=127.0.0.1 port=5432 dbname=publishing_test user=postgres sslmode=disable",
			wantDB: "publishing_test",
		},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ValidateTestDatabaseURL(tc.rawURL)
			if err != nil {
				t.Fatalf("ValidateTestDatabaseURL(%q) unexpected error: %v", tc.rawURL, err)
			}
			if got != tc.wantDB {
				t.Fatalf("ValidateTestDatabaseURL(%q) = %q, want %q", tc.rawURL, got, tc.wantDB)
			}
		})
	}

	invalid := []struct {
		name   string
		rawURL string
	}{
		{name: "empty string", rawURL: ""},
		{name: "whitespace only", rawURL: "   "},
		{name: "malformed URI", rawURL: "postgres://[::1]:badport/shots_test"},
		{name: "missing database name", rawURL: "postgres://postgres:postgres@127.0.0.1:5432/"},
		{name: "production database name", rawURL: "postgres://postgres:postgres@127.0.0.1:5432/shots_prod"},
		{name: "test in host but production database", rawURL: "postgres://testuser@test-host.internal:5432/production?application_name=test"},
		{name: "libpq production database", rawURL: "host=test-host.local port=5432 dbname=shots_production user=test"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ValidateTestDatabaseURL(tc.rawURL)
			if err == nil {
				t.Fatalf("ValidateTestDatabaseURL(%q) = %q, expected safety error", tc.rawURL, got)
			}
		})
	}
}

func TestIdentifierSanitizationAndSQLBuilders(t *testing.T) {
	t.Parallel()

	if got := SanitizeIdentifierPart(`My--Fancy; DROP TABLE "users";`, 24); got != "my_fancy_drop_table_user" {
		t.Fatalf("SanitizeIdentifierPart unexpected result: %q", got)
	}
	if got := SanitizeIdentifierPart("___UPPER__123___", 32); got != "upper_123" {
		t.Fatalf("SanitizeIdentifierPart unexpected result: %q", got)
	}
	if got := SanitizeIdentifierPart("abc", 0); got != "" {
		t.Fatalf("expected empty string for maxLen=0, got %q", got)
	}

	for _, bad := range []string{"", "1starts_with_digit", "_leading_underscore", "HasUpper", "has-dash", "has space", "bad;sql", strings.Repeat("a", 64)} {
		if err := ValidatePGIdentifier(bad); err == nil {
			t.Fatalf("ValidatePGIdentifier(%q) expected error, got nil", bad)
		}
	}
	if err := ValidatePGIdentifier(strings.Repeat("a", 63)); err != nil {
		t.Fatalf("ValidatePGIdentifier(63 chars) unexpected error: %v", err)
	}

	tplDefault, err := buildTemplateDBName("", 4242, "abcdef012345")
	if err != nil {
		t.Fatalf("buildTemplateDBName default: %v", err)
	}
	if tplDefault != "shots_tpl_4242_abcdef012345" {
		t.Fatalf("unexpected default template name: %q", tplDefault)
	}

	tplDirty, err := buildTemplateDBName("Suite/Alpha; DROP DATABASE x;--"+strings.Repeat("z", 50), 999999, "deadbeefcafe")
	if err != nil {
		t.Fatalf("buildTemplateDBName dirty namespace: %v", err)
	}
	if len(tplDirty) > maxPGIdentifierLen {
		t.Fatalf("template name exceeded 63 bytes: %d (%q)", len(tplDirty), tplDirty)
	}
	if err := ValidatePGIdentifier(tplDirty); err != nil {
		t.Fatalf("template name failed validation: %v", err)
	}

	cloneName, err := buildCloneDBName("123Custom!Prefix", 42, 7, "a1b2c3d4")
	if err != nil {
		t.Fatalf("buildCloneDBName: %v", err)
	}
	if !strings.Contains(cloneName, "test") {
		t.Fatalf("clone name %q must always contain \"test\"", cloneName)
	}
	if len(cloneName) > maxPGIdentifierLen {
		t.Fatalf("clone name exceeded 63 bytes: %d (%q)", len(cloneName), cloneName)
	}

	rewrittenURI, err := ReplaceDatabaseInURL("postgres://u:p@127.0.0.1:5432/shots_test?sslmode=disable&search_path=public", "shots_test_clone_1")
	if err != nil {
		t.Fatalf("ReplaceDatabaseInURL URI: %v", err)
	}
	if rewrittenURI != "postgres://u:p@127.0.0.1:5432/shots_test_clone_1?sslmode=disable&search_path=public" {
		t.Fatalf("unexpected rewritten URI: %q", rewrittenURI)
	}

	rewrittenKV, err := ReplaceDatabaseInURL("host=127.0.0.1 port=5432 dbname=shots_test user=postgres", "shots_test_clone_2")
	if err != nil {
		t.Fatalf("ReplaceDatabaseInURL libpq: %v", err)
	}
	dbName, err := ValidateTestDatabaseURL(rewrittenKV)
	if err != nil || dbName != "shots_test_clone_2" {
		t.Fatalf("unexpected rewritten libpq DSN %q (db=%q err=%v)", rewrittenKV, dbName, err)
	}

	if _, err := ReplaceDatabaseInURL("postgres://localhost/shots_test", "Bad;Ident"); err == nil {
		t.Fatal("expected error when rewriting to invalid identifier")
	}

	createSQL, err := buildCreateDatabaseSQL("shots_test_1", "shots_tpl_1")
	if err != nil {
		t.Fatalf("buildCreateDatabaseSQL: %v", err)
	}
	if createSQL != `CREATE DATABASE "shots_test_1" TEMPLATE "shots_tpl_1"` {
		t.Fatalf("unexpected create SQL: %q", createSQL)
	}

	dropSQL, err := buildDropDatabaseSQL("shots_test_1")
	if err != nil {
		t.Fatalf("buildDropDatabaseSQL: %v", err)
	}
	if dropSQL != `DROP DATABASE IF EXISTS "shots_test_1" WITH (FORCE)` {
		t.Fatalf("unexpected drop SQL: %q", dropSQL)
	}
}

func TestFailureLogBufferSilentOnPassAndFlushesOnFailOrAlways(t *testing.T) {
	t.Parallel()

	buf := NewFailureLogBuffer(10)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				buf.Log("driver.Query:", fmt.Sprintf("SELECT %d, %d", id, i))
			}
		}(g)
	}
	wg.Wait()

	if got := buf.Len(); got != 10 {
		t.Fatalf("expected buffer capped at 10 lines, got %d", got)
	}

	// Passing test without verbose flag emits nothing.
	var emitted []string
	buf.FlushTo(func(msg string) { emitted = append(emitted, msg) }, false, false)
	if len(emitted) != 0 {
		t.Fatalf("passing test must not flush SQL logs, got %v", emitted)
	}

	// Failing test flushes all buffered SQL lines and truncation footer.
	buf.FlushTo(func(msg string) { emitted = append(emitted, msg) }, true, false)
	if len(emitted) != 1 {
		t.Fatalf("expected 1 flushed log block on failure, got %d", len(emitted))
	}
	if !strings.Contains(emitted[0], "driver.Query:") {
		t.Fatalf("expected SQL query entries in flushed output, got:\n%s", emitted[0])
	}
	if !strings.Contains(emitted[0], "10 additional SQL log lines truncated") {
		t.Fatalf("expected truncation footer in flushed output, got:\n%s", emitted[0])
	}

	// Verbose/always mode flushes even when test passed.
	emitted = nil
	buf.FlushTo(func(msg string) { emitted = append(emitted, msg) }, false, true)
	if len(emitted) != 1 {
		t.Fatalf("expected 1 flushed log block when always=true, got %d", len(emitted))
	}

	buf.Reset()
	if buf.Len() != 0 {
		t.Fatalf("expected empty buffer after Reset, got %d", buf.Len())
	}
	emitted = nil
	buf.FlushTo(func(msg string) { emitted = append(emitted, msg) }, true, true)
	if len(emitted) != 0 {
		t.Fatalf("empty buffer must not emit output, got %v", emitted)
	}
}

func TestSharedPoolRegistryConcurrentReuseAndFailureEviction(t *testing.T) {
	t.Parallel()

	var opens atomic.Int32
	var failNext atomic.Bool
	failNext.Store(true)

	reg := newSharedPoolRegistry(func(_ context.Context, _ string, _ sharedPoolConfig) (*database.Database, error) {
		if failNext.Swap(false) {
			return nil, errors.New("transient connection error")
		}
		opens.Add(1)
		time.Sleep(5 * time.Millisecond)
		return &database.Database{}, nil
	})

	const dsnA = "postgres://postgres:postgres@127.0.0.1:5432/shots_test_a?sslmode=disable"
	const dsnB = "postgres://postgres:postgres@127.0.0.1:5432/shots_test_b?sslmode=disable"

	// Non-test DSN is rejected before calling opener.
	if _, err := reg.getOrOpen(context.Background(), "postgres://postgres:postgres@127.0.0.1:5432/shots_prod", sharedPoolConfig{}); err == nil {
		t.Fatal("expected safety error for non-test DSN")
	}

	// First attempt fails and must be evicted so subsequent calls recover.
	if _, err := reg.getOrOpen(context.Background(), dsnA, sharedPoolConfig{}); err == nil {
		t.Fatal("expected transient opener error")
	}

	const workers = 16
	results := make([]*database.Database, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = reg.getOrOpen(context.Background(), dsnA, sharedPoolConfig{})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d unexpected error: %v", i, err)
		}
		if results[i] == nil || results[i] != results[0] {
			t.Fatalf("worker %d got distinct pool pointer %p, want shared %p", i, results[i], results[0])
		}
	}
	if got := opens.Load(); got != 1 {
		t.Fatalf("expected exactly 1 pool open for shared DSN, got %d", got)
	}

	// Distinct DSN opens its own shared pool.
	dbB, err := reg.getOrOpen(context.Background(), dsnB, sharedPoolConfig{})
	if err != nil {
		t.Fatalf("open dsnB: %v", err)
	}
	if dbB == results[0] {
		t.Fatal("distinct DSNs must not alias the same pool")
	}
	if got := opens.Load(); got != 2 {
		t.Fatalf("expected 2 total opens across 2 DSNs, got %d", got)
	}
}

type fakeTemplateBackend struct {
	mu               sync.Mutex
	createCalls      int
	failFirstCreate  bool
	templatesCreated []string
	clonesCreated    []string
	droppedDBs       []string
	adminClosed      int
	inFlightByTpl    map[string]int
	maxInFlightByTpl map[string]int
}

func newFakeTemplateBackend() *fakeTemplateBackend {
	return &fakeTemplateBackend{
		inFlightByTpl:    make(map[string]int),
		maxInFlightByTpl: make(map[string]int),
	}
}

func (f *fakeTemplateBackend) createTemplate(_ context.Context, _, templateDB string, _ func(context.Context, *stdsql.DB) error) error {
	time.Sleep(5 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failFirstCreate {
		f.failFirstCreate = false
		return errors.New("simulated template migration failure")
	}
	f.createCalls++
	f.templatesCreated = append(f.templatesCreated, templateDB)
	return nil
}

func (f *fakeTemplateBackend) cloneDatabase(_ context.Context, _, cloneDB, templateDB string) error {
	f.mu.Lock()
	f.inFlightByTpl[templateDB]++
	if f.inFlightByTpl[templateDB] > f.maxInFlightByTpl[templateDB] {
		f.maxInFlightByTpl[templateDB] = f.inFlightByTpl[templateDB]
	}
	f.clonesCreated = append(f.clonesCreated, cloneDB)
	f.mu.Unlock()

	time.Sleep(2 * time.Millisecond)

	f.mu.Lock()
	f.inFlightByTpl[templateDB]--
	f.mu.Unlock()
	return nil
}

func (f *fakeTemplateBackend) dropDatabase(_ context.Context, _, dbName string) error {
	f.mu.Lock()
	f.droppedDBs = append(f.droppedDBs, dbName)
	f.mu.Unlock()
	return nil
}

func (f *fakeTemplateBackend) openCloned(_ context.Context, _ string, _ database.PoolConfig) (*database.Database, error) {
	return &database.Database{}, nil
}

func (f *fakeTemplateBackend) closeAdminPools() error {
	f.mu.Lock()
	f.adminClosed++
	f.mu.Unlock()
	return nil
}

func TestTemplateRegistryConcurrentSingleflightNamespaceAndCleanup(t *testing.T) {
	t.Parallel()

	backend := newFakeTemplateBackend()
	backend.failFirstCreate = true
	reg := newTemplateRegistry(backend)

	const baseURL = "postgres://postgres:postgres@127.0.0.1:5432/shots_test?sslmode=disable"
	cfg := templateConfig{
		poolConfig:  defaultTestPoolConfig(),
		clonePrefix: "shots_test",
	}

	// Non-test URL rejected immediately.
	if _, _, err := reg.openClone(context.Background(), "postgres://postgres:postgres@127.0.0.1:5432/prod_db", cfg); err == nil {
		t.Fatal("expected non-test base URL to be rejected")
	}

	// Simulated template creation failure evicts entry so retry succeeds.
	if _, _, err := reg.openClone(context.Background(), baseURL, cfg); err == nil {
		t.Fatal("expected simulated template failure")
	}

	const parallelTests = 12
	cloneNames := make([]string, parallelTests)
	errs := make([]error, parallelTests)
	var wg sync.WaitGroup
	wg.Add(parallelTests)
	for i := 0; i < parallelTests; i++ {
		go func(idx int) {
			defer wg.Done()
			_, cloneNames[idx], errs[idx] = reg.openClone(context.Background(), baseURL, cfg)
		}(i)
	}
	wg.Wait()

	seen := make(map[string]bool, parallelTests)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("parallel openClone %d failed: %v", i, err)
		}
		if !strings.Contains(cloneNames[i], "test") {
			t.Fatalf("clone name %q must contain \"test\"", cloneNames[i])
		}
		if seen[cloneNames[i]] {
			t.Fatalf("duplicate clone name generated: %q", cloneNames[i])
		}
		seen[cloneNames[i]] = true
	}

	// Separate namespace creates a distinct template.
	nsCfg := cfg
	nsCfg.namespace = "custom_seed"
	if _, _, err := reg.openClone(context.Background(), baseURL, nsCfg); err != nil {
		t.Fatalf("openClone custom namespace: %v", err)
	}

	backend.mu.Lock()
	if backend.createCalls != 2 {
		t.Fatalf("expected exactly 2 template creations (default + custom_seed), got %d", backend.createCalls)
	}
	for tpl, maxInFlight := range backend.maxInFlightByTpl {
		if maxInFlight > 1 {
			t.Fatalf("template %q experienced %d concurrent CREATE DATABASE TEMPLATE calls (must be serialized to avoid PG 55006)", tpl, maxInFlight)
		}
	}
	backend.mu.Unlock()

	// CleanupTemplates drops both templates and closes admin pools; second call is idempotent.
	if err := reg.cleanupTemplates(); err != nil {
		t.Fatalf("cleanupTemplates: %v", err)
	}
	if err := reg.cleanupTemplates(); err != nil {
		t.Fatalf("second cleanupTemplates: %v", err)
	}

	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.droppedDBs) != 2 {
		t.Fatalf("expected 2 template databases dropped, got %d: %v", len(backend.droppedDBs), backend.droppedDBs)
	}
}

func TestOpenTemplateClonedParallelIsolation(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("PUBLISHING_TEST_DATABASE_URL"))
	if baseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}

	for i := 0; i < 3; i++ {
		idx := i
		t.Run(fmt.Sprintf("worker_%d", idx), func(t *testing.T) {
			t.Parallel()
			db := OpenTemplateCloned(t, baseURL, WithNamespace("pgtest_parallel"))
			client, rec := NewTestClient(t, db)
			ctx := tenantctx.WithSystemViewer(t.Context(), tenantctx.SystemViewer{
				Reason: "dbtest:pgtest_parallel",
				Source: "pgtest_test",
			})

			var dbName string
			if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
				t.Fatalf("current_database(): %v", err)
			}
			if !strings.Contains(dbName, "test") {
				t.Fatalf("cloned database %q does not contain \"test\"", dbName)
			}

			orgID := fmt.Sprintf("org_pgtest_clone_%d", idx)
			if _, err := client.Organization.Create().
				SetID(orgID).
				SetName(fmt.Sprintf("Clone Worker %d", idx)).
				SetSlug(orgID).
				SetCreatedAt(time.Now().UTC()).
				Save(ctx); err != nil {
				t.Fatalf("create organization in cloned DB: %v", err)
			}

			count, err := client.Organization.Query().Count(ctx)
			if err != nil {
				t.Fatalf("count organizations: %v", err)
			}
			if count != 1 {
				t.Fatalf("expected isolated database with 1 organization, got %d", count)
			}
			if rec.Count() < 2 {
				t.Fatalf("expected QueryRecorder to record insert + count queries, got %d", rec.Count())
			}
		})
	}
}

func TestOpenSharedPoolLiveReuse(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("PUBLISHING_TEST_DATABASE_URL"))
	if baseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}

	db1 := OpenSharedPool(t, baseURL)
	db2 := OpenSharedPool(t, baseURL)
	if db1 != db2 {
		t.Fatalf("expected OpenSharedPool to reuse identical *database.Database (%p != %p)", db1, db2)
	}
	var currentDB string
	if err := db1.SQL.QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&currentDB); err != nil {
		t.Fatalf("ping shared pool: %v", err)
	}
	if !strings.Contains(strings.ToLower(currentDB), "test") {
		t.Fatalf("shared pool opened non-test database %q", currentDB)
	}
}

func TestWithRollbackTxIsolatesEntAndNestedTransactions(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("PUBLISHING_TEST_DATABASE_URL"))
	if baseURL == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}

	db := OpenTemplateCloned(t, baseURL, WithNamespace("pgtest_rollback"))
	const (
		outerOrgID     = "org_rollback_outer"
		committedSpID  = "org_rollback_savepoint_committed"
		rolledBackSpID = "org_rollback_savepoint_aborted"
	)

	WithRollbackTx(t, db, func(ctx context.Context, client *ent.Client, tx *stdsql.Tx) {
		ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
			Reason: "dbtest:pgtest_rollback",
			Source: "pgtest_test",
		})
		if _, err := client.Organization.Create().
			SetID(outerOrgID).
			SetName("Outer").
			SetSlug(outerOrgID).
			SetCreatedAt(time.Now().UTC()).
			Save(ctx); err != nil {
			t.Fatalf("create outer org: %v", err)
		}

		// Nested Ent transaction committed via SAVEPOINT remains visible inside outer tx.
		innerCommit, err := client.Tx(ctx)
		if err != nil {
			t.Fatalf("start nested commit tx: %v", err)
		}
		if _, err := innerCommit.Organization.Create().
			SetID(committedSpID).
			SetName("Committed Savepoint").
			SetSlug(committedSpID).
			SetCreatedAt(time.Now().UTC()).
			Save(ctx); err != nil {
			t.Fatalf("create savepoint org: %v", err)
		}
		if err := innerCommit.Commit(); err != nil {
			t.Fatalf("commit savepoint tx: %v", err)
		}

		// Nested Ent transaction rolled back via SAVEPOINT discards only its writes.
		innerRollback, err := client.Tx(ctx)
		if err != nil {
			t.Fatalf("start nested rollback tx: %v", err)
		}
		if _, err := innerRollback.Organization.Create().
			SetID(rolledBackSpID).
			SetName("Rolled Back Savepoint").
			SetSlug(rolledBackSpID).
			SetCreatedAt(time.Now().UTC()).
			Save(ctx); err != nil {
			t.Fatalf("create rolled-back savepoint org: %v", err)
		}
		if err := innerRollback.Rollback(); err != nil {
			t.Fatalf("rollback savepoint tx: %v", err)
		}

		// Raw *stdsql.Tx shares the exact same transaction snapshot.
		var visibleCount int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM organization WHERE id IN ($1, $2, $3)`, outerOrgID, committedSpID, rolledBackSpID).Scan(&visibleCount); err != nil {
			t.Fatalf("count inside tx: %v", err)
		}
		if visibleCount != 2 {
			t.Fatalf("expected 2 visible rows inside tx (outer + committed savepoint), got %d", visibleCount)
		}
	})

	// After WithRollbackTx returns, every write (including committed savepoints) must be rolled back.
	verifyCtx := tenantctx.WithSystemViewer(t.Context(), tenantctx.SystemViewer{
		Reason: "dbtest:pgtest_rollback_verify",
		Source: "pgtest_test",
	})
	persisted, err := db.Client.Organization.Query().
		Where(organization.IDIn(outerOrgID, committedSpID, rolledBackSpID)).
		Count(verifyCtx)
	if err != nil {
		t.Fatalf("verify rollback count: %v", err)
	}
	if persisted != 0 {
		t.Fatalf("WithRollbackTx leaked %d committed row(s)", persisted)
	}
}
