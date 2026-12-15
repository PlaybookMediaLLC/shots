//go:build ignore

// Command migrate manages Ent-backed PostgreSQL schema diffs, offline plan
// inspection, schema drift detection, and typed data-migration generation for
// server/platformmigrations/sql (ADR-0006).
//
// Usage (from server/):
//
//	go run ./ent/migrate/main.go --help
//	go run ./ent/migrate/main.go diff <name> --dev-url postgres://...
//	go run ./ent/migrate/main.go inspect [--dev-url postgres://...]
//	go run ./ent/migrate/main.go plan    [--dev-url postgres://...]
//	go run ./ent/migrate/main.go drift   --dev-url postgres://...
//	go run ./ent/migrate/main.go data-new <name>
//	go run ./ent/migrate/main.go data-gen <func>
//	go run ./ent/migrate/main.go hash
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	atlasmigrate "ariga.io/atlas/sql/migrate"
	"ariga.io/atlas/sql/postgres"
	atlasschema "ariga.io/atlas/sql/schema"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	entschema "entgo.io/ent/dialect/sql/schema"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	entmigratepkg "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/migrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/migrate/migratedata"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entmigrate"
	socialmigrate "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/migrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/platformmigrations"
)

var migrationSlugPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// sqlOnlyTableAllowlist documents PostgreSQL tables intentionally managed only
// in SQL migrations (Better Auth tables, SQL-only projections/leases, and
// legacy social/Mastra tables) without a corresponding Go Ent schema.
// Every entry is explicit (no wildcards) so any unclassified new SQL table
// fails drift detection.
var sqlOnlyTableAllowlist = map[string]string{
	// Better Auth tables managed by web auth layer & SQL migrations.
	"account":      "Better Auth account table",
	"scimProvider": "Better Auth SCIM provider table",
	"ssoProvider":  "Better Auth SSO provider table",
	"twoFactor":    "Better Auth 2FA table",
	"verification": "Better Auth verification token table",

	// Product SQL-only tables / projections (queried via raw SQL).
	"platform_founder_hub_change": "Founder Hub SQL-only change log projection",
	"platform_referral_claim":     "Referral claim SQL-only table",
	"platform_referral_link":      "Referral link SQL-only table",

	// Legacy social adapter SQL-only tables (internal/social/migrations/).
	"Mentions":               "Legacy social Prisma table (0001_init.sql)",
	"SocialMediaAgencyNiche": "Legacy social Prisma table (0001_init.sql)",
	"SocialRefreshLease":     "Social token refresh lease table (0004_refresh_lease_and_indexes.sql)",

	// Legacy social Mastra tables (internal/social/migrations/0001_init.sql).
	"mastra_agent_versions":             "Legacy social Mastra table (0001_init.sql)",
	"mastra_agents":                     "Legacy social Mastra table (0001_init.sql)",
	"mastra_ai_spans":                   "Legacy social Mastra table (0001_init.sql)",
	"mastra_background_tasks":           "Legacy social Mastra table (0001_init.sql)",
	"mastra_channel_config":             "Legacy social Mastra table (0001_init.sql)",
	"mastra_channel_installations":      "Legacy social Mastra table (0001_init.sql)",
	"mastra_dataset_items":              "Legacy social Mastra table (0001_init.sql)",
	"mastra_dataset_versions":           "Legacy social Mastra table (0001_init.sql)",
	"mastra_datasets":                   "Legacy social Mastra table (0001_init.sql)",
	"mastra_evals":                      "Legacy social Mastra table (0001_init.sql)",
	"mastra_experiment_results":         "Legacy social Mastra table (0001_init.sql)",
	"mastra_experiments":                "Legacy social Mastra table (0001_init.sql)",
	"mastra_favorites":                  "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_activity":         "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_cursors":          "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_mentions":         "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_nodes":            "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_records":          "Legacy social Mastra table (0001_init.sql)",
	"mastra_knowledge_semantic_outbox":  "Legacy social Mastra table (0001_init.sql)",
	"mastra_mcp_client_versions":        "Legacy social Mastra table (0001_init.sql)",
	"mastra_mcp_clients":                "Legacy social Mastra table (0001_init.sql)",
	"mastra_mcp_server_versions":        "Legacy social Mastra table (0001_init.sql)",
	"mastra_mcp_servers":                "Legacy social Mastra table (0001_init.sql)",
	"mastra_messages":                   "Legacy social Mastra table (0001_init.sql)",
	"mastra_notifications":              "Legacy social Mastra table (0001_init.sql)",
	"mastra_observational_memory":       "Legacy social Mastra table (0001_init.sql)",
	"mastra_prompt_block_versions":      "Legacy social Mastra table (0001_init.sql)",
	"mastra_prompt_blocks":              "Legacy social Mastra table (0001_init.sql)",
	"mastra_resources":                  "Legacy social Mastra table (0001_init.sql)",
	"mastra_schedule_triggers":          "Legacy social Mastra table (0001_init.sql)",
	"mastra_schedules":                  "Legacy social Mastra table (0001_init.sql)",
	"mastra_scorer_definition_versions": "Legacy social Mastra table (0001_init.sql)",
	"mastra_scorer_definitions":         "Legacy social Mastra table (0001_init.sql)",
	"mastra_scorers":                    "Legacy social Mastra table (0001_init.sql)",
	"mastra_skill_blobs":                "Legacy social Mastra table (0001_init.sql)",
	"mastra_skill_versions":             "Legacy social Mastra table (0001_init.sql)",
	"mastra_skills":                     "Legacy social Mastra table (0001_init.sql)",
	"mastra_thread_state":               "Legacy social Mastra table (0001_init.sql)",
	"mastra_threads":                    "Legacy social Mastra table (0001_init.sql)",
	"mastra_tool_provider_connections":  "Legacy social Mastra table (0001_init.sql)",
	"mastra_traces":                     "Legacy social Mastra table (0001_init.sql)",
	"mastra_workflow_definitions":       "Legacy social Mastra table (0001_init.sql)",
	"mastra_workflow_snapshot":          "Legacy social Mastra table (0001_init.sql)",
	"mastra_workspace_versions":         "Legacy social Mastra table (0001_init.sql)",
	"mastra_workspaces":                 "Legacy social Mastra table (0001_init.sql)",
}

func init() {
	// ariga.io/atlas/sql/postgres opens connections using database/sql driver
	// name "postgres". Register pgx/v5/stdlib under "postgres" so migrate.NamedDiff
	// works natively without adding lib/pq to go.mod.
	if !slices.Contains(sql.Drivers(), "postgres") {
		sql.Register("postgres", stdlib.GetDefaultDriver())
	}
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "ent/migrate: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	case "diff":
		return runDiff(ctx, args[1:], stdout)
	case "inspect", "plan":
		return runPlan(ctx, args[0], args[1:], stdout)
	case "drift":
		return runDrift(ctx, args[1:], stdout)
	case "data-new":
		return runDataNew(args[1:], stdout)
	case "data-gen":
		return runDataGen(ctx, args[1:], stdout)
	case "hash":
		return runHash(args[1:], stdout)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: go run ./ent/migrate/main.go <subcommand> [flags]

Subcommands:
  diff <name>        Generate a versioned SQL migration (^\d{14}_[a-z0-9_]+\.sql$) via
                     Ent/Atlas ModeReplay + ADR-0006 hooks and update atlas.sum.
  inspect, plan      Offline dry-run SQL dump without writing files or executing DDL.
  drift              Replay platformmigrations/sql + social/migrations into a clean dev DB
                     and verify table/schema conformance against ent.OwnedTables().
  data-new <name>    Create a timestamped manual SQL data-migration stub + update atlas.sum.
  data-gen <func>    Run a registered ent/migrate/migratedata generator + update atlas.sum.
  hash               Recompute atlas.sum in pure Go (no atlas CLI required).

Environment:
  ATLAS_DEV_URL      Default PostgreSQL 16 dev database URL for diff/inspect/plan/drift.`)
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func parseRenameSpec(spec string) (table, from, to string, err error) {
	parts := strings.Split(spec, ":")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", fmt.Errorf("invalid --rename %q (expected table:from:to)", spec)
	}
	return parts[0], parts[1], parts[2], nil
}

func buildDiffHooks(renames []string, allowDestructive string, skipZeroDowntime bool) ([]entschema.DiffHook, error) {
	hooks := []entschema.DiffHook{
		entmigrate.FilterOwnedTablesDiffHook(ent.OwnedTables()),
	}
	for _, spec := range renames {
		table, from, to, err := parseRenameSpec(spec)
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, entmigrate.RenameColumnDiffHook(table, from, to))
	}
	if !skipZeroDowntime {
		var opts []entmigrate.ZeroDowntimeOption
		if strings.TrimSpace(allowDestructive) != "" {
			opts = append(opts, entmigrate.WithAllowDestructive(allowDestructive))
		}
		hooks = append(hooks, entmigrate.ZeroDowntimeGuardDiffHook(opts...))
	}
	return hooks, nil
}

func runDiff(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stdout)
	dirPath := fs.String("dir", migratedata.DefaultDir, "migration directory")
	devURL := fs.String("dev-url", os.Getenv("ATLAS_DEV_URL"), "clean PostgreSQL dev database URL for replay")
	allowDestructive := fs.String("allow-destructive", "", "non-empty ADR-0006 justification enabling destructive DDL")
	skipZeroDowntime := fs.Bool("skip-zero-downtime", false, "disable ADR-0006 ZeroDowntimeGuardDiffHook (emergency/local inspection only)")
	var renames stringSliceFlag
	fs.Var(&renames, "rename", "column rename specification table:from:to (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("diff requires exactly one migration name argument matching ^[a-z0-9_]+$")
	}
	name := fs.Arg(0)
	if !migrationSlugPattern.MatchString(name) {
		return fmt.Errorf("invalid migration name %q (must match %s)", name, migrationSlugPattern.String())
	}
	if strings.TrimSpace(*devURL) == "" {
		return errors.New("diff requires --dev-url or ATLAS_DEV_URL pointing to a clean PostgreSQL 16 database")
	}

	dir, err := atlasmigrate.NewLocalDir(*dirPath)
	if err != nil {
		return fmt.Errorf("open migration dir %q: %w", *dirPath, err)
	}
	diffHooks, err := buildDiffHooks(renames, *allowDestructive, *skipZeroDowntime)
	if err != nil {
		return err
	}

	opts := []entschema.MigrateOption{
		entschema.WithDir(dir),
		entschema.WithMigrationMode(entschema.ModeReplay),
		entschema.WithDialect(dialect.Postgres),
		entschema.WithFormatter(atlasmigrate.DefaultFormatter),
		entschema.WithDropColumn(strings.TrimSpace(*allowDestructive) != ""),
		entschema.WithDropIndex(true),
		entschema.WithDiffHook(diffHooks...),
	}
	if err := entmigratepkg.NamedDiff(ctx, *devURL, name, opts...); err != nil {
		return err
	}
	if _, err := entmigrate.WriteDirChecksum(*dirPath); err != nil {
		return fmt.Errorf("update atlas.sum: %w", err)
	}
	if err := entmigrate.VerifyDirChecksum(*dirPath); err != nil {
		return fmt.Errorf("verify atlas.sum: %w", err)
	}
	fmt.Fprintf(stdout, "diff %q written to %s and atlas.sum verified\n", name, *dirPath)
	return nil
}

func runPlan(ctx context.Context, cmdName string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.SetOutput(stdout)
	dirPath := fs.String("dir", migratedata.DefaultDir, "migration directory")
	devURL := fs.String("dev-url", os.Getenv("ATLAS_DEV_URL"), "optional PostgreSQL dev database URL (when empty, prints offline desired schema plan)")
	allowDestructive := fs.String("allow-destructive", "", "non-empty ADR-0006 justification enabling destructive DDL")
	skipZeroDowntime := fs.Bool("skip-zero-downtime", false, "disable ADR-0006 ZeroDowntimeGuardDiffHook")
	var renames stringSliceFlag
	fs.Var(&renames, "rename", "column rename specification table:from:to (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Truly offline mode when no dev database URL is supplied: render desired
	// Ent tables using postgres.DefaultPlan + entmigrate.WritePlan with zero DB I/O.
	if strings.TrimSpace(*devURL) == "" {
		return writeOfflineDesiredPlan(ctx, stdout)
	}

	diffHooks, err := buildDiffHooks(renames, *allowDestructive, *skipZeroDowntime)
	if err != nil {
		return err
	}

	db, err := sql.Open("pgx", *devURL)
	if err != nil {
		return fmt.Errorf("open dev database: %w", err)
	}
	defer db.Close()

	// Replay into an empty dev DB if it has no tables yet, or inspect directly.
	drv, err := postgres.Open(db)
	if err != nil {
		return fmt.Errorf("open postgres atlas driver: %w", err)
	}
	current, err := drv.InspectSchema(ctx, "public", nil)
	if err != nil {
		return fmt.Errorf("inspect current schema: %w", err)
	}
	if len(current.Tables) == 0 {
		dir, err := atlasmigrate.NewLocalDir(*dirPath)
		if err != nil {
			return fmt.Errorf("open migration dir %q: %w", *dirPath, err)
		}
		if err := atlasmigrate.Validate(dir); err != nil {
			return fmt.Errorf("validate migration dir %q: %w", *dirPath, err)
		}
		ex, err := atlasmigrate.NewExecutor(drv, dir, &atlasmigrate.NopRevisionReadWriter{})
		if err != nil {
			return err
		}
		if err := ex.ExecuteN(ctx, 0); err != nil && !errors.Is(err, atlasmigrate.ErrNoPendingFiles) {
			return fmt.Errorf("replay %s: %w", *dirPath, err)
		}
		current, err = drv.InspectSchema(ctx, "public", nil)
		if err != nil {
			return fmt.Errorf("inspect replayed schema: %w", err)
		}
	}

	desiredTables, err := entTablesToAtlas(entmigratepkg.Tables)
	if err != nil {
		return err
	}
	desired := atlasschema.New("public").AddTables(desiredTables...)

	var differ entschema.Differ = entschema.DiffFunc(func(cur, des *atlasschema.Schema) ([]atlasschema.Change, error) {
		return drv.SchemaDiff(cur, des)
	})
	for i := len(diffHooks) - 1; i >= 0; i-- {
		differ = diffHooks[i](differ)
	}
	changes, err := differ.Diff(current, desired)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Fprintln(stdout, "-- No schema changes detected.")
		return nil
	}
	plan, err := drv.PlanChanges(ctx, "dry_run_plan", changes)
	if err != nil {
		return fmt.Errorf("plan changes: %w", err)
	}
	applier := entmigrate.PlanWriterApplyHook(stdout)(nil)
	return applier.Apply(ctx, entsql.OpenDB(dialect.Postgres, db), plan)
}

func writeOfflineDesiredPlan(ctx context.Context, stdout io.Writer) error {
	desiredTables, err := entTablesToAtlas(entmigratepkg.Tables)
	if err != nil {
		return err
	}
	changes := make([]atlasschema.Change, 0, len(desiredTables))
	for _, tbl := range desiredTables {
		changes = append(changes, &atlasschema.AddTable{T: tbl})
	}
	plan, err := postgres.DefaultPlan.PlanChanges(ctx, "offline_desired_schema", changes)
	if err != nil {
		return fmt.Errorf("offline plan desired schema: %w", err)
	}
	fmt.Fprintf(stdout, "-- Offline desired PostgreSQL schema plan (%d Ent-owned tables)\n", len(desiredTables))
	applier := entmigrate.PlanWriterApplyHook(stdout)(nil)
	return applier.Apply(ctx, nil, plan)
}

func runDrift(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("drift", flag.ContinueOnError)
	fs.SetOutput(stdout)
	devURL := fs.String("dev-url", os.Getenv("ATLAS_DEV_URL"), "clean PostgreSQL 16 dev database URL")
	strictColumns := fs.Bool("strict-columns", false, "also fail on column/index-level differences between SQL and Ent")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*devURL) == "" {
		return errors.New("drift requires --dev-url or ATLAS_DEV_URL pointing to a clean PostgreSQL 16 database")
	}

	db, err := sql.Open("pgx", *devURL)
	if err != nil {
		return fmt.Errorf("open dev database: %w", err)
	}
	defer db.Close()

	drv, err := postgres.Open(db)
	if err != nil {
		return fmt.Errorf("open postgres atlas driver: %w", err)
	}
	initial, err := drv.InspectSchema(ctx, "public", nil)
	if err != nil {
		return fmt.Errorf("inspect initial dev schema: %w", err)
	}
	if len(initial.Tables) > 0 {
		return fmt.Errorf("drift requires a clean dev database (found existing table %q)", initial.Tables[0].Name)
	}

	// Replay both platformmigrations/sql/ and internal/social/migrations/.
	if err := platformmigrations.Apply(ctx, db); err != nil {
		return fmt.Errorf("replay platform + social migrations: %w", err)
	}

	replayed, err := drv.InspectSchema(ctx, "public", nil)
	if err != nil {
		return fmt.Errorf("inspect replayed schema: %w", err)
	}

	owned := ent.OwnedTables()
	socialOwned := entmigrate.OwnedTableSet(socialmigrate.Tables...)
	replayedTables := make(map[string]bool, len(replayed.Tables))
	for _, tbl := range replayed.Tables {
		replayedTables[tbl.Name] = true
	}

	var missingFromSQL []string
	for name := range owned {
		if !replayedTables[name] {
			missingFromSQL = append(missingFromSQL, name)
		}
	}
	sort.Strings(missingFromSQL)

	var unexpectedInSQL []string
	var allowlistedPresent []string
	for name := range replayedTables {
		if owned[name] || socialOwned[name] || entmigrate.IsInternalMigrationTable(name) {
			continue
		}
		if _, allowed := sqlOnlyTableAllowlist[name]; allowed {
			allowlistedPresent = append(allowlistedPresent, name)
			continue
		}
		unexpectedInSQL = append(unexpectedInSQL, name)
	}
	sort.Strings(unexpectedInSQL)
	sort.Strings(allowlistedPresent)

	// Compute column/index diff on owned tables using FilterOwnedTablesDiffHook.
	desiredTables, err := entTablesToAtlas(entmigratepkg.Tables)
	if err != nil {
		return err
	}
	desired := atlasschema.New("public").AddTables(desiredTables...)
	differ := entmigrate.FilterOwnedTablesDiffHook(owned)(entschema.DiffFunc(func(cur, des *atlasschema.Schema) ([]atlasschema.Change, error) {
		return drv.SchemaDiff(cur, des)
	}))
	ownedChanges, err := differ.Diff(replayed, desired)
	if err != nil {
		return fmt.Errorf("diff owned tables: %w", err)
	}

	fmt.Fprintf(stdout, "Drift summary: ent_owned=%d social_owned=%d sql_replayed=%d allowlisted_sql_only=%d owned_table_diffs=%d\n",
		len(owned), len(socialOwned), len(replayedTables), len(allowlistedPresent), len(ownedChanges))

	var problems []string
	if len(missingFromSQL) > 0 {
		problems = append(problems, fmt.Sprintf("Ent-owned tables missing from SQL migrations (%d): %s", len(missingFromSQL), strings.Join(missingFromSQL, ", ")))
	}
	if len(unexpectedInSQL) > 0 {
		problems = append(problems, fmt.Sprintf("Unclassified SQL tables not in ent.OwnedTables()/social/allowlist (%d): %s", len(unexpectedInSQL), strings.Join(unexpectedInSQL, ", ")))
	}
	if *strictColumns && len(ownedChanges) > 0 {
		problems = append(problems, fmt.Sprintf("Column/index drift detected across %d owned table changes (run `inspect` for SQL details)", len(ownedChanges)))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	fmt.Fprintln(stdout, "Drift check PASS: all Ent-owned tables exist and all replayed SQL tables are accounted for.")
	return nil
}

func runDataNew(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("data-new", flag.ContinueOnError)
	fs.SetOutput(stdout)
	dirPath := fs.String("dir", migratedata.DefaultDir, "migration directory")
	version := fs.String("version", "", "optional 14-digit UTC timestamp (YYYYMMDDHHMMSS)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("data-new requires exactly one migration name argument matching ^[a-z0-9_]+$")
	}
	filename, err := migratedata.WriteManualStub(*dirPath, fs.Arg(0), *version)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "created %s/%s and updated atlas.sum\n", *dirPath, filename)
	return nil
}

func runDataGen(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("data-gen", flag.ContinueOnError)
	fs.SetOutput(stdout)
	dirPath := fs.String("dir", migratedata.DefaultDir, "migration directory")
	version := fs.String("version", "", "optional 14-digit UTC timestamp (YYYYMMDDHHMMSS)")
	listOnly := fs.Bool("list", false, "list registered data-migration generators")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *listOnly {
		for _, g := range migratedata.List() {
			fmt.Fprintf(stdout, "%s\t%s\n", g.Name, g.Description)
		}
		return nil
	}
	if fs.NArg() != 1 {
		return errors.New("data-gen requires a generator name (or pass --list)")
	}
	filename, err := migratedata.RunNamed(ctx, *dirPath, fs.Arg(0), *version)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "generated %s/%s and updated atlas.sum\n", *dirPath, filename)
	return nil
}

func runHash(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("hash", flag.ContinueOnError)
	fs.SetOutput(stdout)
	dirPath := fs.String("dir", migratedata.DefaultDir, "migration directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sum, err := entmigrate.WriteDirChecksum(*dirPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "updated %s/atlas.sum (%s)\n", *dirPath, sum.Sum())
	return nil
}

// entTablesToAtlas converts Ent's generated []*entschema.Table slice into Atlas
// []*atlasschema.Table values for offline planning and drift comparison.
func entTablesToAtlas(entTables []*entschema.Table) ([]*atlasschema.Table, error) {
	out := make([]*atlasschema.Table, 0, len(entTables))
	byName := make(map[string]*atlasschema.Table, len(entTables))
	for _, et := range entTables {
		t := atlasschema.NewTable(et.Name)
		for _, ec := range et.Columns {
			col := atlasschema.NewColumn(ec.Name).SetNull(ec.Nullable)
			col.SetType(entColumnType(ec))
			t.AddColumns(col)
		}
		if len(et.PrimaryKey) > 0 {
			pkCols := make([]*atlasschema.Column, 0, len(et.PrimaryKey))
			for _, pk := range et.PrimaryKey {
				if c, ok := t.Column(pk.Name); ok {
					pkCols = append(pkCols, c)
				}
			}
			if len(pkCols) > 0 {
				t.SetPrimaryKey(atlasschema.NewPrimaryKey(pkCols...))
			}
		}
		for _, ei := range et.Indexes {
			idx := atlasschema.NewIndex(ei.Name).SetUnique(ei.Unique)
			for _, ic := range ei.Columns {
				if c, ok := t.Column(ic.Name); ok {
					idx.AddColumns(c)
				}
			}
			if len(idx.Parts) > 0 {
				t.AddIndexes(idx)
			}
		}
		out = append(out, t)
		byName[t.Name] = t
	}
	return out, nil
}

func entColumnType(c *entschema.Column) atlasschema.Type {
	if c.SchemaType != nil {
		if raw, ok := c.SchemaType[dialect.Postgres]; ok && raw != "" {
			if parsed, err := postgres.ParseType(raw); err == nil {
				if _, isUnsupported := parsed.(*atlasschema.UnsupportedType); !isUnsupported {
					return parsed
				}
			}
			// Custom Postgres enum/domain types not registered in an offline schema.
			return &atlasschema.StringType{T: raw}
		}
	}
	switch c.Type.String() {
	case "bool":
		return &atlasschema.BoolType{T: "boolean"}
	case "time.Time":
		return &atlasschema.TimeType{T: "timestamptz"}
	case "json.RawMessage":
		return &atlasschema.JSONType{T: "jsonb"}
	case "uuid.UUID":
		return &postgres.UUIDType{T: "uuid"}
	case "[]byte":
		return &atlasschema.BinaryType{T: "bytea"}
	case "int8", "int16":
		return &atlasschema.IntegerType{T: "smallint"}
	case "int32":
		return &atlasschema.IntegerType{T: "integer"}
	case "int", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
		return &atlasschema.IntegerType{T: "bigint"}
	case "float32":
		return &atlasschema.FloatType{T: "real"}
	case "float64":
		return &atlasschema.FloatType{T: "double precision"}
	default:
		return &atlasschema.StringType{T: "text"}
	}
}
