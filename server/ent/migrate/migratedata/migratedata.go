// Package migratedata provides Ent-backed deterministic PostgreSQL data
// migration generators targeting server/platformmigrations/sql.
//
// Each generator executes typed Ent mutations against a schema.WriteDriver
// backed by schema.DirWriter, emitting a timestamped migration file matching
// `^\d{14}_[a-z0-9_]+\.sql$` and updating atlas.sum automatically.
package migratedata

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"text/template"
	"time"

	"ariga.io/atlas/sql/migrate"
	"entgo.io/ent/dialect"
	entschema "entgo.io/ent/dialect/sql/schema"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/userautomationemaillog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entmigrate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// DefaultDir is the canonical product SQL migration directory relative to server/.
const DefaultDir = "platformmigrations/sql"

// ReferenceGeneratorName is the built-in reference data-migration generator
// used to validate the DirWriter + WriteDriver pipeline end-to-end.
const ReferenceGeneratorName = "reference_backfill_email_log_status"

var (
	slugPattern    = regexp.MustCompile(`^[a-z0-9_]+$`)
	versionPattern = regexp.MustCompile(`^\d{14}$`)
)

// GeneratorFunc emits one or more SQL changes through client (backed by
// schema.NewWriteDriver) and commits each logical step via w.Change("...").
type GeneratorFunc func(ctx context.Context, client *ent.Client, w *entschema.DirWriter) error

// Generator describes a named data-migration generator runnable via
// `go run ./ent/migrate/main.go data-gen <name>`.
type Generator struct {
	Name          string
	MigrationSlug string
	Description   string
	Run           GeneratorFunc
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Generator{}
)

func init() {
	MustRegister(Generator{
		Name:          ReferenceGeneratorName,
		MigrationSlug: ReferenceGeneratorName,
		Description:   "Reference idempotent backfill setting blank user_automation_email_log.status rows to SENT",
		Run:           referenceBackfillEmailLogStatus,
	})
}

func referenceBackfillEmailLogStatus(ctx context.Context, client *ent.Client, w *entschema.DirWriter) error {
	if _, err := client.UserAutomationEmailLog.Update().
		Where(userautomationemaillog.StatusEQ("")).
		SetStatus("SENT").
		Save(ctx); err != nil {
		return err
	}
	w.Change("Backfill blank user_automation_email_log status values to SENT")
	return nil
}

// MustRegister registers a named generator and panics on invalid or duplicate names.
func MustRegister(g Generator) {
	if err := Register(g); err != nil {
		panic(err)
	}
}

// Register registers a named generator for lookup by RunNamed.
func Register(g Generator) error {
	if !slugPattern.MatchString(g.Name) {
		return fmt.Errorf("migratedata: invalid generator name %q (must match %s)", g.Name, slugPattern.String())
	}
	slug := g.MigrationSlug
	if slug == "" {
		slug = g.Name
	}
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("migratedata: invalid migration slug %q (must match %s)", slug, slugPattern.String())
	}
	if g.Run == nil {
		return fmt.Errorf("migratedata: generator %q has nil Run func", g.Name)
	}
	g.MigrationSlug = slug
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[g.Name]; exists {
		return fmt.Errorf("migratedata: duplicate generator %q", g.Name)
	}
	registry[g.Name] = g
	return nil
}

// Lookup returns a registered generator by name.
func Lookup(name string) (Generator, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	g, ok := registry[name]
	return g, ok
}

// List returns all registered generators sorted by name.
func List() []Generator {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Generator, 0, len(registry))
	for _, g := range registry {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Options configures a single data-migration generation run.
type Options struct {
	// DirPath is the target migration directory (defaults to DefaultDir).
	DirPath string
	// Name is the snake_case migration slug (must match ^[a-z0-9_]+$).
	Name string
	// Version is an optional 14-digit UTC timestamp (YYYYMMDDHHMMSS).
	// When empty, time.Now().UTC().Format("20060102150405") is used.
	Version string
	// Run emits Ent mutations into the PostgreSQL WriteDriver.
	Run GeneratorFunc
}

// Generate runs opts.Run against an Ent client wired to schema.DirWriter +
// schema.NewWriteDriver(dialect.Postgres, w), writes `<version>_<name>.sql` to
// opts.DirPath, updates atlas.sum, and validates checksum integrity.
func Generate(ctx context.Context, opts Options) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dirPath := opts.DirPath
	if dirPath == "" {
		dirPath = DefaultDir
	}
	if !slugPattern.MatchString(opts.Name) {
		return "", fmt.Errorf("migratedata: invalid migration name %q (must match %s)", opts.Name, slugPattern.String())
	}
	version, err := resolveVersion(opts.Version)
	if err != nil {
		return "", err
	}
	if opts.Run == nil {
		return "", errors.New("migratedata: nil generator function")
	}

	dir, err := migrate.NewLocalDir(dirPath)
	if err != nil {
		return "", fmt.Errorf("migratedata: open migration dir %q: %w", dirPath, err)
	}
	formatter, err := versionedFormatter(version)
	if err != nil {
		return "", err
	}

	writer := &entschema.DirWriter{
		Dir:       dir,
		Formatter: formatter,
	}
	drv := entschema.NewWriteDriver(dialect.Postgres, writer)
	client := ent.NewClient(ent.Driver(drv))
	runCtx := tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason: "migratedata:" + opts.Name,
		Source: "migratedata",
	})

	if err := opts.Run(runCtx, client, writer); err != nil {
		return "", fmt.Errorf("migratedata: execute generator %q: %w", opts.Name, err)
	}
	if err := writer.Flush(opts.Name); err != nil {
		return "", fmt.Errorf("migratedata: flush migration %q: %w", opts.Name, err)
	}
	if err := entmigrate.VerifyDirChecksum(dirPath); err != nil {
		return "", fmt.Errorf("migratedata: verify checksum after flush: %w", err)
	}
	return fmt.Sprintf("%s_%s.sql", version, opts.Name), nil
}

// RunNamed looks up a registered generator by name and executes Generate into
// dirPath (defaulting to DefaultDir).
func RunNamed(ctx context.Context, dirPath, generatorName, version string) (string, error) {
	gen, ok := Lookup(generatorName)
	if !ok {
		return "", fmt.Errorf("migratedata: unknown generator %q", generatorName)
	}
	return Generate(ctx, Options{
		DirPath: dirPath,
		Name:    gen.MigrationSlug,
		Version: version,
		Run:     gen.Run,
	})
}

// WriteManualStub creates a new timestamped manual data-migration SQL file in
// dirPath matching `^\d{14}_[a-z0-9_]+\.sql$` and updates atlas.sum.
func WriteManualStub(dirPath, name, version string) (string, error) {
	if dirPath == "" {
		dirPath = DefaultDir
	}
	if !slugPattern.MatchString(name) {
		return "", fmt.Errorf("migratedata: invalid migration name %q (must match %s)", name, slugPattern.String())
	}
	ver, err := resolveVersion(version)
	if err != nil {
		return "", err
	}
	filename := fmt.Sprintf("%s_%s.sql", ver, name)
	target := filepath.Join(dirPath, filename)
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("migratedata: migration file %q already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	stub := strings.Join([]string{
		fmt.Sprintf("-- Manual data migration: %s", name),
		"-- ADR-0006 checklist:",
		"--   1. Must be safe for rolling deploys and repeat-apply idempotency.",
		"--   2. For CONCURRENTLY index DDL, add both `-- +migrate no-transaction` and",
		"--      `-- atlas:txmode none` at the top followed by a blank line.",
		"--   3. Add a companion upgrade test in server/platformmigrations/ using RunDataMigrationTest.",
		"",
		"SELECT 1;",
		"",
	}, "\n")

	if err := os.WriteFile(target, []byte(stub), 0o644); err != nil {
		return "", fmt.Errorf("migratedata: write stub %q: %w", target, err)
	}
	if _, err := entmigrate.WriteDirChecksum(dirPath); err != nil {
		return "", fmt.Errorf("migratedata: update atlas.sum: %w", err)
	}
	if err := entmigrate.VerifyDirChecksum(dirPath); err != nil {
		return "", fmt.Errorf("migratedata: verify atlas.sum: %w", err)
	}
	return filename, nil
}

func resolveVersion(version string) (string, error) {
	if version == "" {
		return time.Now().UTC().Format("20060102150405"), nil
	}
	if !versionPattern.MatchString(version) {
		return "", fmt.Errorf("migratedata: invalid version %q (must be 14 UTC digits YYYYMMDDHHMMSS)", version)
	}
	return version, nil
}

func versionedFormatter(version string) (migrate.Formatter, error) {
	funcs := template.FuncMap{
		"fixedVersion": func() string { return version },
		"upperFirst": func(s string) string {
			if s == "" {
				return ""
			}
			return strings.ToUpper(s[:1]) + s[1:]
		},
	}
	nameTmpl, err := template.New("name").Funcs(funcs).Parse(`{{ fixedVersion }}_{{ .Name }}.sql`)
	if err != nil {
		return nil, err
	}
	contentTmpl, err := template.New("content").Funcs(funcs).Parse(
		`{{ range .Changes }}{{ with .Comment }}{{ printf "-- %s\n" (upperFirst .) }}{{ end }}{{ printf "%s%s\n" .Cmd (or $.Delimiter ";") }}{{ end }}`,
	)
	if err != nil {
		return nil, err
	}
	return migrate.TemplateFormatter{{N: nameTmpl, C: contentTmpl}}, nil
}
