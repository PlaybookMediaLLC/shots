package platformmigrations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	socialmigrations "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/migrations"
)

// ApplyUpTo applies all embedded product SQL migrations strictly before
// stopBeforeFile (lexicographically, supporting both exact filenames and
// 14-digit timestamp prefixes). It creates the platform migration tracking
// table if needed and fails if stopBeforeFile does not match any migration.
func ApplyUpTo(ctx context.Context, db *sql.DB, stopBeforeFile string) error {
	if strings.TrimSpace(stopBeforeFile) == "" {
		return errors.New("platformmigrations: ApplyUpTo requires non-empty stopBeforeFile")
	}
	names, err := sortedProductMigrationNames()
	if err != nil {
		return err
	}
	cutoffIdx := -1
	for i, name := range names {
		if name >= stopBeforeFile {
			cutoffIdx = i
			break
		}
	}
	if cutoffIdx == -1 {
		return fmt.Errorf("platformmigrations: ApplyUpTo stopBeforeFile %q did not match any embedded migration", stopBeforeFile)
	}
	if db == nil {
		return errors.New("platformmigrations: ApplyUpTo requires non-nil *sql.DB")
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+migrationTable+` (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create platform migration table: %w", err)
	}
	for _, name := range names[:cutoffIdx] {
		if err := applyOne(ctx, db, name); err != nil {
			return err
		}
	}
	return nil
}

func sortedProductMigrationNames() ([]string, error) {
	entries, err := files.ReadDir("sql")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// DataMigrationTestSpec describes a pre-upgrade → seed → upgrade → replay → verify
// data-migration test run inside a fresh, disposable PostgreSQL database.
type DataMigrationTestSpec struct {
	// SpecificEnvVar is an optional per-test database URL environment variable.
	// When unset, RunDataMigrationTest falls back to PLATFORM_MIGRATION_TEST_DATABASE_URL
	// and provisions an isolated disposable database for this test.
	SpecificEnvVar string
	// StopBeforeFile stops pre-upgrade migration replay immediately before the
	// first file whose name is >= StopBeforeFile.
	StopBeforeFile string
	// ApplySocialBeforeSeed applies socialmigrations.Apply before running Seed.
	ApplySocialBeforeSeed bool
	// Seed populates representative pre-upgrade state before Apply runs.
	Seed func(t *testing.T, ctx context.Context, db *sql.DB)
	// Verify asserts post-upgrade data preservation, constraints, and invariants.
	Verify func(t *testing.T, ctx context.Context, db *sql.DB)
	// ReplayCount controls how many times Apply runs after Seed (defaults to 2
	// so idempotent migration replay is always exercised).
	ReplayCount int
}

// RunDataMigrationTest provisions a disposable PostgreSQL database, applies all
// product migrations prior to spec.StopBeforeFile, runs spec.Seed, executes
// Apply spec.ReplayCount times (default 2), and runs spec.Verify.
func RunDataMigrationTest(t *testing.T, spec DataMigrationTestSpec) {
	t.Helper()
	if spec.StopBeforeFile == "" {
		t.Fatal("RunDataMigrationTest requires StopBeforeFile")
	}
	db := openUpgradeTestDB(t, spec.SpecificEnvVar)
	ctx := context.Background()

	if err := ApplyUpTo(ctx, db.SQL, spec.StopBeforeFile); err != nil {
		t.Fatalf("ApplyUpTo(%q): %v", spec.StopBeforeFile, err)
	}
	if spec.ApplySocialBeforeSeed {
		if err := socialmigrations.Apply(ctx, db.SQL); err != nil {
			t.Fatalf("socialmigrations.Apply before seed: %v", err)
		}
	}
	if spec.Seed != nil {
		spec.Seed(t, ctx, db.SQL)
	}

	replays := spec.ReplayCount
	if replays <= 0 {
		replays = 2
	}
	for i := range replays {
		if err := Apply(ctx, db.SQL); err != nil {
			t.Fatalf("Apply (pass %d/%d): %v", i+1, replays, err)
		}
	}
	if spec.Verify != nil {
		spec.Verify(t, ctx, db.SQL)
	}
}

// openUpgradeTestDB opens the test database configured by specificEnvVar if set.
// Otherwise, if PLATFORM_MIGRATION_TEST_DATABASE_URL is set, it provisions an
// isolated disposable database (named `pmig_<slug>_<rand>_test`) and registers
// t.Cleanup to drop it with FORCE. If neither env var is set, the test skips.
func openUpgradeTestDB(t *testing.T, specificEnvVar string) *database.Database {
	t.Helper()
	ctx := context.Background()
	if specificEnvVar != "" {
		if specific := os.Getenv(specificEnvVar); specific != "" {
			if _, err := validateTestDatabaseURL(specific); err != nil {
				t.Fatalf("refusing non-test %s: %v", specificEnvVar, err)
			}
			db, err := database.Open(ctx, specific)
			if err != nil {
				t.Fatalf("open %s: %v", specificEnvVar, err)
			}
			var currentDB string
			if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&currentDB); err != nil || !strings.Contains(strings.ToLower(currentDB), "test") {
				_ = db.Close()
				t.Fatalf("refusing non-test database %q from %s: %v", currentDB, specificEnvVar, err)
			}
			t.Cleanup(func() { _ = db.Close() })
			return db
		}
	}
	base := os.Getenv("PLATFORM_MIGRATION_TEST_DATABASE_URL")
	if base == "" {
		if specificEnvVar != "" {
			t.Skipf("set %s or PLATFORM_MIGRATION_TEST_DATABASE_URL to run upgrade test", specificEnvVar)
		}
		t.Skip("PLATFORM_MIGRATION_TEST_DATABASE_URL is not set")
	}
	return openDisposablePlatformTestDB(t, base)
}

func openDisposablePlatformTestDB(t *testing.T, baseURL string) *database.Database {
	t.Helper()
	parsed, err := validateTestDatabaseURL(baseURL)
	if err != nil {
		t.Fatalf("invalid test database URL: %v", err)
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, baseURL)
	if err != nil {
		t.Fatalf("open admin test database: %v", err)
	}
	var currentDB string
	if err := admin.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&currentDB); err != nil || !strings.Contains(currentDB, "test") {
		_ = admin.Close()
		t.Fatalf("refusing non-test admin database %q: %v", currentDB, err)
	}

	dbName, err := disposableDBName(t.Name())
	if err != nil {
		_ = admin.Close()
		t.Fatalf("generate disposable DB name: %v", err)
	}
	if _, err := admin.SQL.ExecContext(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		_ = admin.Close()
		t.Fatalf("create disposable database %s: %v", dbName, err)
	}

	cloneURL := *parsed
	cloneURL.Path = "/" + dbName
	db, err := database.Open(ctx, cloneURL.String())
	if err != nil {
		_, _ = admin.SQL.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+dbName+`" WITH (FORCE)`)
		_ = admin.Close()
		t.Fatalf("open disposable database %s: %v", dbName, err)
	}

	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+dbName+`" WITH (FORCE)`)
		_ = admin.Close()
	})
	return db
}

func validateTestDatabaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName == "" || !strings.Contains(strings.ToLower(dbName), "test") {
		return nil, fmt.Errorf("database %q must contain %q", dbName, "test")
	}
	return u, nil
}

// disposableDBName constructs a PostgreSQL-safe identifier (<= 63 chars,
// lowercase ASCII [a-z0-9_], ending in "_test") for per-test disposable DBs.
func disposableDBName(testName string) (string, error) {
	var slug strings.Builder
	for i := 0; i < len(testName) && slug.Len() < 24; i++ {
		c := testName[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			slug.WriteByte(c)
		case c >= 'A' && c <= 'Z':
			slug.WriteByte(c + ('a' - 'A'))
		default:
			if slug.Len() > 0 && slug.String()[slug.Len()-1] != '_' {
				slug.WriteByte('_')
			}
		}
	}
	cleanSlug := strings.Trim(slug.String(), "_")
	if cleanSlug == "" {
		cleanSlug = "mig"
	}
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("pmig_%s_%s_test", cleanSlug, hex.EncodeToString(raw[:])), nil
}

func TestUpgradeHarnessHelpers(t *testing.T) {
	// validateTestDatabaseURL accepts test DB names and rejects production DB names.
	if _, err := validateTestDatabaseURL("postgres://postgres:postgres@127.0.0.1:5432/shots_test?sslmode=disable"); err != nil {
		t.Fatalf("expected test DB URL to pass, got %v", err)
	}
	for _, bad := range []string{
		"postgres://postgres:postgres@127.0.0.1:5432/shots_prod?sslmode=disable",
		"postgres://postgres:postgres@127.0.0.1:5432/",
		"://not-a-url",
	} {
		if _, err := validateTestDatabaseURL(bad); err == nil {
			t.Fatalf("expected non-test URL %q to be rejected", bad)
		}
	}

	// disposableDBName always produces valid <= 63 char identifiers ending in _test.
	name, err := disposableDBName("TestVeryLongUpgradeNameWith/Subtest-12345678901234567890")
	if err != nil {
		t.Fatal(err)
	}
	if len(name) > 63 || !strings.HasSuffix(name, "_test") || !strings.HasPrefix(name, "pmig_") {
		t.Fatalf("invalid disposable DB name: %q (len=%d)", name, len(name))
	}

	// ApplyUpTo fails closed on empty or unmatched stopBeforeFile.
	if err := ApplyUpTo(context.Background(), nil, ""); err == nil {
		t.Fatal("expected ApplyUpTo to reject empty stopBeforeFile")
	}
	if err := ApplyUpTo(context.Background(), nil, "99999999999999_never_exists.sql"); err == nil {
		t.Fatal("expected ApplyUpTo to reject unmatched stopBeforeFile")
	}
}
