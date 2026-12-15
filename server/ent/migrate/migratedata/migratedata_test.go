package migratedata

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	entschema "entgo.io/ent/dialect/sql/schema"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/userautomationemaillog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entmigrate"
)

var expectedFilenamePattern = regexp.MustCompile(`^\d{14}_[a-z0-9_]+\.sql$`)

func TestReferenceGeneratorDeterministicSQLAndAtlasSum(t *testing.T) {
	t.Parallel()

	const version = "20261214153000"
	dirA := t.TempDir()
	dirB := t.TempDir()

	fileA, err := RunNamed(context.Background(), dirA, ReferenceGeneratorName, version)
	if err != nil {
		t.Fatalf("RunNamed(dirA): %v", err)
	}
	fileB, err := RunNamed(context.Background(), dirB, ReferenceGeneratorName, version)
	if err != nil {
		t.Fatalf("RunNamed(dirB): %v", err)
	}

	if fileA != fileB {
		t.Fatalf("non-deterministic filenames: %q vs %q", fileA, fileB)
	}
	if !expectedFilenamePattern.MatchString(fileA) {
		t.Fatalf("filename %q does not match %s", fileA, expectedFilenamePattern.String())
	}

	sqlA, err := os.ReadFile(filepath.Join(dirA, fileA))
	if err != nil {
		t.Fatal(err)
	}
	sqlB, err := os.ReadFile(filepath.Join(dirB, fileB))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sqlA, sqlB) {
		t.Fatalf("non-deterministic SQL output:\nA:\n%s\nB:\n%s", sqlA, sqlB)
	}

	sqlStr := string(sqlA)
	if !strings.Contains(sqlStr, `-- Backfill blank user_automation_email_log status values to SENT`) {
		t.Fatalf("expected change comment in generated SQL, got:\n%s", sqlStr)
	}
	if !strings.Contains(sqlStr, `UPDATE "user_automation_email_log" SET "status" = 'SENT'`) {
		t.Fatalf("expected PostgreSQL UPDATE statement in generated SQL, got:\n%s", sqlStr)
	}

	sumA, err := os.ReadFile(filepath.Join(dirA, "atlas.sum"))
	if err != nil {
		t.Fatal(err)
	}
	sumB, err := os.ReadFile(filepath.Join(dirB, "atlas.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sumA, sumB) {
		t.Fatalf("non-deterministic atlas.sum:\nA:\n%s\nB:\n%s", sumA, sumB)
	}
	if err := entmigrate.VerifyDirChecksum(dirA); err != nil {
		t.Fatalf("VerifyDirChecksum(dirA): %v", err)
	}
}

func TestWriteManualStubCreatesTimestampedFileAndValidSum(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	filename, err := WriteManualStub(dir, "backfill_release_notes", "20261214160000")
	if err != nil {
		t.Fatalf("WriteManualStub: %v", err)
	}
	if filename != "20261214160000_backfill_release_notes.sql" {
		t.Fatalf("unexpected filename: %q", filename)
	}
	if !expectedFilenamePattern.MatchString(filename) {
		t.Fatalf("filename %q does not match timestamp pattern", filename)
	}
	if err := entmigrate.VerifyDirChecksum(dir); err != nil {
		t.Fatalf("VerifyDirChecksum: %v", err)
	}
	// Duplicate creation fails closed.
	if _, err := WriteManualStub(dir, "backfill_release_notes", "20261214160000"); err == nil {
		t.Fatal("expected duplicate WriteManualStub to fail")
	}
}

func TestGenerateNegativeControls(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Invalid migration slug rejected.
	if _, err := Generate(context.Background(), Options{
		DirPath: dir,
		Name:    "Bad-Name!",
		Version: "20261214160000",
		Run:     referenceBackfillEmailLogStatus,
	}); err == nil {
		t.Fatal("expected invalid migration slug to fail")
	}

	// Invalid version rejected.
	if _, err := Generate(context.Background(), Options{
		DirPath: dir,
		Name:    "valid_name",
		Version: "2026",
		Run:     referenceBackfillEmailLogStatus,
	}); err == nil {
		t.Fatal("expected invalid version to fail")
	}

	// Unknown named generator rejected.
	if _, err := RunNamed(context.Background(), dir, "does_not_exist", "20261214160000"); err == nil {
		t.Fatal("expected unknown generator name to fail")
	}

	// Generator that writes SQL without calling w.Change(...) fails on Flush.
	if _, err := Generate(context.Background(), Options{
		DirPath: dir,
		Name:    "missing_change_call",
		Version: "20261214160000",
		Run: func(ctx context.Context, client *ent.Client, _ *entschema.DirWriter) error {
			_, err := client.UserAutomationEmailLog.Update().
				Where(userautomationemaillog.StatusEQ("")).
				SetStatus("SENT").
				Save(ctx)
			return err
		},
	}); err == nil {
		t.Fatal("expected missing w.Change(...) call to fail on Flush")
	}

	// List exposes at least the reference generator.
	if gens := List(); len(gens) == 0 {
		t.Fatal("expected at least one registered generator")
	}
}
