package platformmigrations

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entmigrate"
	socialmigrations "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/migrations"
)

// Migrations apply in file-name order, and a database first migrated by
// Prisma is adopted by matching these names against _prisma_migrations, so
// every file must keep the timestamped "<14 digits>_<name>.sql" form.
func TestEmbeddedMigrationsAreTimestampOrdered(t *testing.T) {
	entries, err := files.ReadDir("sql")
	if err != nil || len(entries) == 0 {
		t.Fatalf("embedded migrations=%d err=%v", len(entries), err)
	}
	pattern := regexp.MustCompile(`^\d{14}_[a-z0-9_]+\.sql$`)
	previous := ""
	for _, entry := range entries {
		if !pattern.MatchString(entry.Name()) || entry.Name() <= previous {
			t.Fatalf("migration %q is misnamed or out of order after %q", entry.Name(), previous)
		}
		previous = entry.Name()
	}
}

func TestNoTransactionMigrationStatementSplitting(t *testing.T) {
	scriptBytes, err := files.ReadFile("sql/20261127090000_performance_indexes.sql")
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptBytes)
	if !isNoTransaction(script) {
		t.Fatal("expected 20261127090000_performance_indexes.sql to declare no-transaction directive")
	}
	stmts := splitStatements(script)
	if len(stmts) != 23 {
		t.Fatalf("expected 23 statements in performance_indexes migration, got %d", len(stmts))
	}
	for _, stmt := range stmts {
		if strings.Contains(stmt, "SET LOCAL") {
			t.Fatalf("no-transaction migration must not contain SET LOCAL: %s", stmt)
		}
	}
	// Semicolons inside comments and string literals must not split statements.
	tricky := "-- +migrate no-transaction\n-- note: keep this; safe\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t (c) WHERE kind <> 'a;b';\n/* block ; comment */\nDROP INDEX CONCURRENTLY IF EXISTS idx_old;\n"
	got := splitStatements(tricky)
	if len(got) != 2 {
		t.Fatalf("expected 2 statements from tricky SQL, got %d: %#v", len(got), got)
	}
}

func TestDualNoTransactionDirectives(t *testing.T) {
	positive := []struct {
		name   string
		script string
	}{
		{"legacy line 1", "-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t(c);"},
		{"atlas line 1", "-- atlas:txmode none\n\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t(c);"},
		{"dual directives", "-- +migrate no-transaction\n-- atlas:txmode none\n\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t(c);"},
		{"comment before atlas directive", "-- header comment\n-- atlas:txmode none\n\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t(c);"},
		{"bom and crlf", "\uFEFF\r\n-- description\r\n-- atlas:txmode none\r\n\r\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON t(c);"},
	}
	for _, tc := range positive {
		if !isNoTransaction(tc.script) {
			t.Errorf("%s: expected IsNoTransaction=true", tc.name)
		}
	}

	negative := []struct {
		name   string
		script string
	}{
		{"plain ddl", "CREATE TABLE t (id text PRIMARY KEY);"},
		{"atlas directive after sql", "CREATE TABLE t (id text PRIMARY KEY);\n-- atlas:txmode none\n"},
		{"legacy directive after sql", "SELECT 1;\n-- +migrate no-transaction\n"},
		{"unrelated atlas directive", "-- atlas:txmode file\n\nSELECT 1;"},
	}
	for _, tc := range negative {
		if isNoTransaction(tc.script) {
			t.Errorf("%s: expected IsNoTransaction=false", tc.name)
		}
	}

	// Safety linter must accept -- atlas:txmode none for CONCURRENTLY and reject tx control under it.
	future := "20261214090000_dual_directive_test.sql"
	if got := lintMigrationSQL(future, "-- atlas:txmode none\n\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON \"asset\" (\"updatedAt\");"); len(got) != 0 {
		t.Fatalf("expected -- atlas:txmode none CONCURRENTLY migration to pass linter, got %v", got)
	}
	if got := lintMigrationSQL(future, "-- atlas:txmode none\n\nBEGIN;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON \"asset\" (\"updatedAt\");\nCOMMIT;"); len(got) == 0 {
		t.Fatal("expected transaction control under -- atlas:txmode none to fail linter")
	}

	// Every embedded no-transaction migration must declare Atlas's file-level
	// `-- atlas:txmode none` directive (separated from SQL by a blank line) so
	// both Go runners and Atlas CLI replay agree on transaction mode.
	checkDir := func(label string, readFile func(string) ([]byte, error), names []string) {
		t.Helper()
		for _, name := range names {
			raw, err := readFile(name)
			if err != nil {
				t.Fatalf("%s/%s: %v", label, name, err)
			}
			if !isNoTransaction(string(raw)) {
				continue
			}
			directives := migrate.NewLocalFile(name, raw).Directive("txmode")
			if !slices.Contains(directives, "none") {
				t.Errorf("%s/%s declares no-transaction but is missing file-level `-- atlas:txmode none` directive (separated from SQL by a blank line); got txmode=%v", label, name, directives)
			}
		}
	}

	productEntries, err := files.ReadDir("sql")
	if err != nil {
		t.Fatal(err)
	}
	var productNames []string
	for _, e := range productEntries {
		if strings.HasSuffix(e.Name(), ".sql") {
			productNames = append(productNames, e.Name())
		}
	}
	checkDir("platformmigrations/sql", func(name string) ([]byte, error) {
		return files.ReadFile("sql/" + name)
	}, productNames)

	socialFS := socialmigrations.Files()
	socialEntries, err := socialFS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var socialNames []string
	for _, e := range socialEntries {
		if strings.HasSuffix(e.Name(), ".sql") {
			socialNames = append(socialNames, e.Name())
		}
	}
	checkDir("internal/social/migrations", socialFS.ReadFile, socialNames)
}

func TestAtlasSumIntegrity(t *testing.T) {
	if err := entmigrate.VerifyDirChecksum("sql"); err != nil {
		t.Fatalf("platformmigrations/sql atlas.sum out of sync (regenerate with `atlas migrate hash --env local` or entmigrate.WriteDirChecksum): %v", err)
	}
	if err := entmigrate.VerifyDirChecksum("../internal/social/migrations"); err != nil {
		t.Fatalf("internal/social/migrations atlas.sum out of sync (regenerate with `atlas migrate hash --env social_local` or entmigrate.WriteDirChecksum): %v", err)
	}
}

// Historical migrations through 20261129120000 have already been reviewed and
// applied. Every new migration after this cutoff must satisfy zero-downtime DDL
// guardrails (concurrent indexes on existing tables, defaults on NOT NULL
// additions, and per-statement justification for destructive operations).
const strictMigrationCutoff = "20261129120000"

var (
	concurrentlyPattern          = regexp.MustCompile(`(?i)\bCONCURRENTLY\b`)
	txControlPattern             = regexp.MustCompile(`(?i)\b(BEGIN|COMMIT|ROLLBACK|SET\s+LOCAL)\b`)
	createTablePattern           = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:"?[a-zA-Z0-9_]+"?\.)?"?([a-zA-Z0-9_]+)"?`)
	createIndexOnPattern         = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+(CONCURRENTLY\s+)?(?:IF\s+NOT\s+EXISTS\s+)?(?:"?[a-zA-Z0-9_]+"?\s+)?ON\s+(?:ONLY\s+)?(?:"?[a-zA-Z0-9_]+"?\.)?"?([a-zA-Z0-9_]+)"?`)
	dropIndexPattern             = regexp.MustCompile(`(?i)\bDROP\s+INDEX\s+(CONCURRENTLY\s+)?(?:IF\s+EXISTS\s+)?(?:"?[a-zA-Z0-9_]+"?\.)?"?([a-zA-Z0-9_]+)"?`)
	addColumnStartPattern        = regexp.MustCompile(`(?i)\bADD\s+(?:COLUMN\s+)?`)
	alterSetNotNullPattern       = regexp.MustCompile(`(?i)\bALTER\s+(?:COLUMN\s+)?"?[a-zA-Z0-9_]+"?\s+SET\s+NOT\s+NULL\b`)
	alterTablePattern            = regexp.MustCompile(`(?i)\bALTER\s+TABLE\b`)
	tableConstraintPrefixPattern = regexp.MustCompile(`(?i)^(?:CONSTRAINT|PRIMARY|FOREIGN|UNIQUE|CHECK|EXCLUDE)\b`)
	ifNotExistsPattern           = regexp.MustCompile(`(?i)\bIF\s+NOT\s+EXISTS\b`)
	notNullPattern               = regexp.MustCompile(`(?i)\bNOT\s+NULL\b`)
	hasDefaultPattern            = regexp.MustCompile(`(?i)\bDEFAULT\b`)
	destructiveDDLPattern        = regexp.MustCompile(`(?i)\b(DROP\s+TABLE|DROP\s+COLUMN|TRUNCATE\s+TABLE|TRUNCATE\s+"?[a-zA-Z0-9_]+"?)\b`)
	allowDestructiveComment      = regexp.MustCompile(`(?i)--\s*allow-destructive:\s*\S+`)
)

func scanSQLSkip(sqlText string, i int) (int, string, bool) {
	return socialmigrations.ScanSQLSkip(sqlText, i)
}

func stripSQLCommentsAndStrings(sqlText string) string {
	var b strings.Builder
	b.Grow(len(sqlText))
	for i := 0; i < len(sqlText); {
		if next, repl, ok := scanSQLSkip(sqlText, i); ok {
			b.WriteString(repl)
			i = next
			continue
		}
		b.WriteByte(sqlText[i])
		i++
	}
	return b.String()
}

// extractAddColumnClauses returns every parenthesis-balanced `ADD [COLUMN] ...`
// clause in an `ALTER TABLE` statement, stopping only at top-level commas or
// semicolons so types like `numeric(10, 2) NOT NULL` are inspected intact.
func extractAddColumnClauses(stmt string) []string {
	if !alterTablePattern.MatchString(stmt) {
		return nil
	}
	var clauses []string
	matches := addColumnStartPattern.FindAllStringIndex(stmt, -1)
	for _, loc := range matches {
		rest := strings.TrimSpace(stmt[loc[1]:])
		// Skip table constraints (`ADD CONSTRAINT ...`, `ADD CHECK(...)`, etc.).
		if tableConstraintPrefixPattern.MatchString(rest) {
			continue
		}
		depth := 0
		end := len(stmt)
		for i := loc[1]; i < len(stmt); i++ {
			switch stmt[i] {
			case '(':
				depth++
			case ')':
				if depth > 0 {
					depth--
				}
			case ',', ';':
				if depth == 0 {
					end = i
					i = len(stmt) // break loop
				}
			}
		}
		clauses = append(clauses, strings.TrimSpace(stmt[loc[0]:end]))
	}
	return clauses
}

// splitRawStatements splits a SQL script on top-level semicolons outside string
// literals, dollar-quoted blocks, and comments while preserving leading comments
// on each returned statement so per-statement directives like
// `-- allow-destructive:` stay attached to the statement they justify.
func splitRawStatements(script string) []string {
	var out []string
	start := 0
	for i := 0; i < len(script); {
		if next, _, ok := scanSQLSkip(script, i); ok {
			i = next
			continue
		}
		if script[i] == ';' {
			if seg := strings.TrimSpace(script[start : i+1]); seg != "" {
				out = append(out, seg)
			}
			start = i + 1
		}
		i++
	}
	if seg := strings.TrimSpace(script[start:]); seg != "" {
		out = append(out, seg)
	}
	return out
}

func lintMigrationSQL(name, script string) []string {
	timestamp := ""
	if len(name) >= 14 {
		timestamp = name[:14]
	}
	return lintMigrationSQLStrict(name, script, timestamp > strictMigrationCutoff)
}

func lintMigrationSQLStrict(name, script string, strict bool) []string {
	var violations []string
	noTx := isNoTransaction(script)
	code := stripSQLCommentsAndStrings(script)

	// Universal rules (apply to every migration, past and future):
	if concurrentlyPattern.MatchString(code) && !noTx {
		violations = append(violations, name+": uses CONCURRENTLY without `-- +migrate no-transaction` on line 1 (PostgreSQL rejects CONCURRENTLY inside a transaction)")
	}
	if noTx && txControlPattern.MatchString(code) {
		violations = append(violations, name+": `-- +migrate no-transaction` migration must not use BEGIN/COMMIT/ROLLBACK/SET LOCAL")
	}

	if !strict {
		return violations
	}

	// Tables created in this same migration are empty, so non-concurrent indexes
	// on them do not block live traffic.
	newTables := map[string]bool{}
	for _, match := range createTablePattern.FindAllStringSubmatch(code, -1) {
		newTables[strings.ToLower(match[1])] = true
	}

	// Split the raw script so per-statement `-- allow-destructive:` comments
	// remain attached to the statement they justify.
	for _, rawStmt := range splitRawStatements(script) {
		stmt := stripSQLCommentsAndStrings(rawStmt)
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if match := createIndexOnPattern.FindStringSubmatch(stmt); match != nil {
			hasConcurrently := strings.TrimSpace(match[1]) != ""
			table := strings.ToLower(match[2])
			if !newTables[table] && !hasConcurrently {
				violations = append(violations, name+": CREATE INDEX on existing table "+table+" must use CONCURRENTLY (with `-- +migrate no-transaction`) to avoid write locks")
			}
			if !ifNotExistsPattern.MatchString(stmt) {
				violations = append(violations, name+": CREATE INDEX on "+table+" must include IF NOT EXISTS for idempotent retries")
			}
		}
		if match := dropIndexPattern.FindStringSubmatch(stmt); match != nil {
			hasConcurrently := strings.TrimSpace(match[1]) != ""
			if !hasConcurrently {
				violations = append(violations, name+": DROP INDEX "+match[2]+" must use CONCURRENTLY (with `-- +migrate no-transaction`) to avoid AccessExclusive locks")
			}
		}
		for _, clause := range extractAddColumnClauses(stmt) {
			if notNullPattern.MatchString(clause) && !hasDefaultPattern.MatchString(clause) {
				violations = append(violations, name+": ADD COLUMN ... NOT NULL without DEFAULT breaks rolling deploys and populated tables")
			}
		}
		if alterSetNotNullPattern.MatchString(stmt) && !allowDestructiveComment.MatchString(rawStmt) {
			violations = append(violations, name+": ALTER COLUMN ... SET NOT NULL acquires an AccessExclusive table scan lock; use a NOT VALID CHECK constraint or justify with `-- allow-destructive: <reason>`")
		}
		if destructiveDDLPattern.MatchString(stmt) && !allowDestructiveComment.MatchString(rawStmt) {
			violations = append(violations, name+": destructive DDL (DROP TABLE/DROP COLUMN/TRUNCATE) requires a `-- allow-destructive: <reason>` comment directly on that statement")
		}
	}
	return violations
}

func TestEmbeddedMigrationsPassSafetyLinter(t *testing.T) {
	entries, err := files.ReadDir("sql")
	if err != nil || len(entries) == 0 {
		t.Fatalf("embedded migrations=%d err=%v", len(entries), err)
	}
	var allViolations []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		raw, err := files.ReadFile("sql/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		allViolations = append(allViolations, lintMigrationSQL(entry.Name(), string(raw))...)
	}
	socialFS := socialmigrations.Files()
	socialEntries, err := socialFS.ReadDir(".")
	if err != nil || len(socialEntries) == 0 {
		t.Fatalf("embedded social migrations=%d err=%v", len(socialEntries), err)
	}
	for _, entry := range socialEntries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		raw, err := socialFS.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		strict := len(entry.Name()) >= 4 && entry.Name()[:4] > "0003"
		allViolations = append(allViolations, lintMigrationSQLStrict("social/"+entry.Name(), string(raw), strict)...)
	}
	if len(allViolations) > 0 {
		t.Fatalf("migration safety violations:\n  - %s", strings.Join(allViolations, "\n  - "))
	}
}

func TestMigrationSafetyLinterNegativeControls(t *testing.T) {
	future := "20261201090000_vibe_test.sql"

	// 1. CONCURRENTLY without no-transaction directive fails.
	if got := lintMigrationSQL(future, `CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON "asset" ("updatedAt");`); len(got) == 0 {
		t.Fatal("expected CONCURRENTLY without no-transaction directive to fail")
	}

	// 2. Non-concurrent index on an existing table fails (including quoted schema `"public"."asset"`).
	if got := lintMigrationSQL(future, `CREATE INDEX IF NOT EXISTS idx_a ON "asset" ("updatedAt");`); len(got) == 0 {
		t.Fatal("expected non-concurrent CREATE INDEX on existing table to fail")
	}
	if got := lintMigrationSQL(future, `CREATE INDEX IF NOT EXISTS idx_a ON "public"."asset" ("updatedAt");`); len(got) == 0 {
		t.Fatal("expected non-concurrent CREATE INDEX on schema-qualified existing table to fail")
	}

	// 3. CREATE INDEX without IF NOT EXISTS fails.
	if got := lintMigrationSQL(future, "-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY idx_a ON \"asset\" (\"updatedAt\");"); len(got) == 0 {
		t.Fatal("expected CREATE INDEX without IF NOT EXISTS to fail")
	}

	// 4. Non-concurrent DROP INDEX fails; concurrent DROP INDEX passes.
	if got := lintMigrationSQL(future, `DROP INDEX IF EXISTS idx_a;`); len(got) == 0 {
		t.Fatal("expected non-concurrent DROP INDEX to fail")
	}
	if got := lintMigrationSQL(future, "-- +migrate no-transaction\nDROP INDEX CONCURRENTLY IF EXISTS idx_a;"); len(got) != 0 {
		t.Fatalf("expected concurrent DROP INDEX to pass, got %v", got)
	}

	// 5. Index on a brand-new table created in the same migration is allowed (with IF NOT EXISTS).
	if got := lintMigrationSQL(future, `CREATE TABLE IF NOT EXISTS "public"."widget" (id text PRIMARY KEY); CREATE INDEX IF NOT EXISTS idx_widget ON "public"."widget" (id);`); len(got) != 0 {
		t.Fatalf("expected index on newly created table to pass, got %v", got)
	}

	// 6. Concurrent index on existing table WITH no-transaction and IF NOT EXISTS passes.
	if got := lintMigrationSQL(future, "-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON \"asset\" (\"updatedAt\");"); len(got) != 0 {
		t.Fatalf("expected valid concurrent index migration to pass, got %v", got)
	}

	// 7. ADD [COLUMN] NOT NULL without DEFAULT fails (including comma inside numeric(10, 2) and omitted COLUMN keyword); with DEFAULT passes (even DEFAULT 'a--b').
	for _, bad := range []string{
		`ALTER TABLE "asset" ADD COLUMN "tag" text NOT NULL;`,
		"ALTER\nTABLE \"asset\" ADD COLUMN \"tag\" text NOT NULL;",
		`ALTER TABLE "asset" ADD "tag" text NOT NULL;`,
		`ALTER TABLE "asset" ADD COLUMN "price" numeric(10, 2) NOT NULL;`,
		`ALTER TABLE "asset" ALTER COLUMN "tag" SET NOT NULL;`,
	} {
		if got := lintMigrationSQL(future, bad); len(got) == 0 {
			t.Fatalf("expected %q to fail", bad)
		}
	}
	for _, good := range []string{
		`ALTER TABLE "asset" ADD COLUMN IF NOT EXISTS "tag" text NOT NULL DEFAULT 'a--b';`,
		`ALTER TABLE "asset" ADD CHECK("tag" IS NOT NULL) NOT VALID;`,
		"ALTER TABLE \"asset\" ADD CONSTRAINT\n\"asset_tag_nn\" CHECK (\"tag\" IS NOT NULL) NOT VALID;",
	} {
		if got := lintMigrationSQL(future, good); len(got) != 0 {
			t.Fatalf("expected %q to pass, got %v", good, got)
		}
	}

	// 8. Destructive DDL (DROP COLUMN, DROP TABLE, TRUNCATE) requires a per-statement comment.
	for _, bad := range []string{
		`ALTER TABLE "asset" DROP COLUMN "legacy";`,
		`DROP TABLE "legacy";`,
		`TRUNCATE TABLE "legacy";`,
		"-- allow-destructive: justified first drop\nALTER TABLE \"asset\" DROP COLUMN \"a\";\nALTER TABLE \"asset\" DROP COLUMN \"b\";",
	} {
		if got := lintMigrationSQL(future, bad); len(got) == 0 {
			t.Fatalf("expected %q to fail", bad)
		}
	}
	if got := lintMigrationSQL(future, "-- allow-destructive: legacy column unused since v2.50\nALTER TABLE \"asset\" DROP COLUMN \"legacy\";"); len(got) != 0 {
		t.Fatalf("expected annotated DROP COLUMN to pass, got %v", got)
	}

	// 9. no-transaction with SET LOCAL, BEGIN, or COMMIT fails.
	for _, bad := range []string{
		"-- +migrate no-transaction\nSET LOCAL lock_timeout = '2s';\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON \"asset\" (\"updatedAt\");",
		"-- +migrate no-transaction\nBEGIN;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_a ON \"asset\" (\"updatedAt\");\nCOMMIT;",
	} {
		if got := lintMigrationSQL(future, bad); len(got) == 0 {
			t.Fatalf("expected transaction control in no-transaction migration %q to fail", bad)
		}
	}
}

func TestApplyFreshDatabaseAndIsIdempotent(t *testing.T) {
	url := os.Getenv("PLATFORM_MIGRATION_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PLATFORM_MIGRATION_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name); err != nil || !strings.Contains(name, "test") {
		t.Fatalf("refusing database %q: %v", name, err)
	}
	if err := Apply(ctx, db.SQL); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, db.SQL); err != nil {
		t.Fatalf("repeat migration failed: %v", err)
	}
	entries, err := files.ReadDir("sql")
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM "_screenshot_studio_go_migrations"`).Scan(&applied); err != nil || applied != len(entries) {
		t.Fatalf("applied migrations=%d err=%v", applied, err)
	}
}

func TestNavigationAttemptUpgradePreservesExistingJobs(t *testing.T) {
	uri := os.Getenv("PLATFORM_MIGRATION_TEST_DATABASE_URL")
	if uri == "" {
		t.Skip("PLATFORM_MIGRATION_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, uri)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name); err != nil || !strings.Contains(name, "test") {
		t.Fatal("upgrade requires a test database")
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// A temporary table shadows the real table without altering any existing job.
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE capture_job (id text PRIMARY KEY, attempts integer, phase text) ON COMMIT DROP;
		INSERT INTO capture_job VALUES ('waiting',7,'WAITING_DEPLOYMENT'),('done',1,'SUCCEEDED')`); err != nil {
		t.Fatal(err)
	}
	script, err := files.ReadFile("sql/20261114030000_capture_navigation_attempts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	var preserved int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM capture_job WHERE "navigationAttempts"=0 AND
		((id='waiting' AND attempts=7 AND phase='WAITING_DEPLOYMENT') OR (id='done' AND attempts=1 AND phase='SUCCEEDED'))`).Scan(&preserved); err != nil || preserved != 2 {
		t.Fatalf("existing jobs changed: count=%d err=%v", preserved, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO capture_job(id,attempts,phase) VALUES ('new',0,'QUEUED')`); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := tx.QueryRowContext(ctx, `SELECT "navigationAttempts" FROM capture_job WHERE id='new'`).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("new job counter=%d err=%v", attempts, err)
	}
}
