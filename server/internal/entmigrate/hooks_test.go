package entmigrate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"ariga.io/atlas/sql/migrate"
	"ariga.io/atlas/sql/postgres"
	"ariga.io/atlas/sql/schema"
	"entgo.io/ent/dialect"
	entschema "entgo.io/ent/dialect/sql/schema"
)

func TestFilterOwnedTablesDiffHook(t *testing.T) {
	t.Parallel()

	owned := OwnedTableNames("user", "organization")

	current := schema.New("public").AddTables(
		schema.NewTable("user"),
		schema.NewTable("Integration"), // legacy social table in shared public schema
		schema.NewTable("_screenshot_studio_go_migrations"),
		schema.NewTable("_social_migrations"),
		schema.NewTable("_prisma_migrations"),
		schema.NewTable("atlas_schema_revisions"),
	)
	desired := schema.New("public").AddTables(
		schema.NewTable("user"),
		schema.NewTable("organization"),
		schema.NewTable("_screenshot_studio_go_migrations"), // even if accidentally present
	)

	var seenCurrent, seenDesired []string
	inner := entschema.DiffFunc(func(cur, des *schema.Schema) ([]schema.Change, error) {
		for _, tbl := range cur.Tables {
			seenCurrent = append(seenCurrent, tbl.Name)
		}
		for _, tbl := range des.Tables {
			seenDesired = append(seenDesired, tbl.Name)
		}
		// Synthesize a rogue drop for an unowned social table + migration table
		// to verify output filtering also blocks unowned changes.
		return []schema.Change{
			&schema.AddTable{T: schema.NewTable("organization")},
			&schema.DropTable{T: schema.NewTable("Integration")},
			&schema.DropTable{T: schema.NewTable("_screenshot_studio_go_migrations")},
			&schema.ModifyTable{T: schema.NewTable("Post")},
		}, nil
	})

	changes, err := FilterOwnedTablesDiffHook(owned)(inner).Diff(current, desired)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(seenCurrent) != 1 || seenCurrent[0] != "user" {
		t.Fatalf("expected current tables [user], got %v", seenCurrent)
	}
	if len(seenDesired) != 2 || seenDesired[0] != "user" || seenDesired[1] != "organization" {
		t.Fatalf("expected desired tables [user organization], got %v", seenDesired)
	}
	if len(changes) != 1 {
		t.Fatalf("expected 1 filtered change (AddTable organization), got %d: %#v", len(changes), changes)
	}
	add, ok := changes[0].(*schema.AddTable)
	if !ok || add.T.Name != "organization" {
		t.Fatalf("expected AddTable organization, got %#v", changes[0])
	}
	// Verify caller's original Schema slices were not mutated.
	if len(current.Tables) != 6 {
		t.Fatalf("caller current.Tables was mutated: got %d tables", len(current.Tables))
	}
	if len(desired.Tables) != 3 {
		t.Fatalf("caller desired.Tables was mutated: got %d tables", len(desired.Tables))
	}

	// Negative control: empty ownedTables fails closed.
	if _, err := FilterOwnedTablesDiffHook(nil)(inner).Diff(current, desired); err == nil {
		t.Fatal("expected empty ownedTables map to fail closed")
	}
	// Negative control: map containing only internal migration tables fails closed.
	onlyInternal := OwnedTableNames("_screenshot_studio_go_migrations", "_social_migrations", "_prisma_migrations")
	if _, err := FilterOwnedTablesDiffHook(onlyInternal)(inner).Diff(current, desired); err == nil {
		t.Fatal("expected ownedTables with only internal migration tables to fail closed")
	}

	// OwnedTableSet helper builds map from Ent table definitions.
	entSet := OwnedTableSet(&entschema.Table{Name: "release"}, nil, &entschema.Table{Name: ""})
	if len(entSet) != 1 || !entSet["release"] {
		t.Fatalf("unexpected OwnedTableSet result: %#v", entSet)
	}
}

func TestRenameColumnDiffHook(t *testing.T) {
	t.Parallel()

	oldCol := schema.NewStringColumn("legacy_slug", "text")
	newCol := schema.NewStringColumn("public_slug", "text")
	extraCol := schema.NewNullStringColumn("notes", "text")
	tbl := schema.NewTable("social_set")

	t.Run("positive: paired drop and add converted to RenameColumn preserving sibling changes", func(t *testing.T) {
		inner := entschema.DiffFunc(func(_, _ *schema.Schema) ([]schema.Change, error) {
			return []schema.Change{
				&schema.ModifyTable{
					T: tbl,
					Changes: []schema.Change{
						&schema.AddColumn{C: extraCol},
						&schema.DropColumn{C: oldCol},
						&schema.AddColumn{C: newCol},
					},
				},
			}, nil
		})

		got, err := RenameColumnDiffHook("social_set", "legacy_slug", "public_slug")(inner).Diff(nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("expected 1 ModifyTable change, got %d", len(got))
		}
		mod, ok := got[0].(*schema.ModifyTable)
		if !ok || len(mod.Changes) != 2 {
			t.Fatalf("expected 2 table changes after rename rewrite, got %#v", got[0])
		}
		if add, ok := mod.Changes[0].(*schema.AddColumn); !ok || add.C.Name != "notes" {
			t.Fatalf("expected sibling AddColumn(notes) preserved at index 0, got %#v", mod.Changes[0])
		}
		ren, ok := mod.Changes[1].(*schema.RenameColumn)
		if !ok || ren.From.Name != "legacy_slug" || ren.To.Name != "public_slug" {
			t.Fatalf("expected RenameColumn(legacy_slug -> public_slug), got %#v", mod.Changes[1])
		}
	})

	t.Run("negative: invalid inputs fail closed", func(t *testing.T) {
		noop := entschema.DiffFunc(func(_, _ *schema.Schema) ([]schema.Change, error) { return nil, nil })
		for _, tc := range []struct {
			table, from, to string
		}{
			{"", "a", "b"},
			{"social_set", "", "b"},
			{"social_set", "a", ""},
			{"social_set", "same", "same"},
		} {
			if _, err := RenameColumnDiffHook(tc.table, tc.from, tc.to)(noop).Diff(nil, nil); err == nil {
				t.Fatalf("expected error for (%q, %q, %q)", tc.table, tc.from, tc.to)
			}
		}
	})

	t.Run("negative: unpaired drop or add or missing table rejected", func(t *testing.T) {
		cases := []struct {
			name    string
			changes []schema.Change
		}{
			{
				name:    "table not in diff",
				changes: []schema.Change{&schema.ModifyTable{T: schema.NewTable("other")}},
			},
			{
				name: "only DropColumn present",
				changes: []schema.Change{
					&schema.ModifyTable{T: tbl, Changes: []schema.Change{&schema.DropColumn{C: oldCol}}},
				},
			},
			{
				name: "only AddColumn present",
				changes: []schema.Change{
					&schema.ModifyTable{T: tbl, Changes: []schema.Change{&schema.AddColumn{C: newCol}}},
				},
			},
			{
				name: "neither column present",
				changes: []schema.Change{
					&schema.ModifyTable{T: tbl, Changes: []schema.Change{&schema.AddColumn{C: extraCol}}},
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				inner := entschema.DiffFunc(func(_, _ *schema.Schema) ([]schema.Change, error) {
					return tc.changes, nil
				})
				if _, err := RenameColumnDiffHook("social_set", "legacy_slug", "public_slug")(inner).Diff(nil, nil); err == nil {
					t.Fatalf("expected error for case %q", tc.name)
				}
			})
		}
	})
}

func TestZeroDowntimeGuardDiffHook(t *testing.T) {
	t.Parallel()

	existingTable := schema.NewTable("asset")
	newTable := schema.NewTable("brand_new_widget")

	notNullNoDefault := schema.NewStringColumn("tag", "text")
	notNullWithDefault := schema.NewStringColumn("tag", "text").SetDefault(&schema.Literal{V: "''"})
	nullableCol := schema.NewNullStringColumn("tag", "text")
	idx := schema.NewIndex("asset_tag_idx")

	run := func(changes []schema.Change, opts ...ZeroDowntimeOption) error {
		inner := entschema.DiffFunc(func(_, _ *schema.Schema) ([]schema.Change, error) {
			return changes, nil
		})
		_, err := ZeroDowntimeGuardDiffHook(opts...)(inner).Diff(nil, nil)
		return err
	}

	// Positive controls: safe zero-downtime plans pass.
	positiveCases := []struct {
		name    string
		changes []schema.Change
		opts    []ZeroDowntimeOption
	}{
		{
			name: "concurrent add and drop index on existing table",
			changes: []schema.Change{
				&schema.ModifyTable{
					T: existingTable,
					Changes: []schema.Change{
						&schema.AddIndex{I: idx, Extra: []schema.Clause{&postgres.Concurrently{}}},
						&schema.DropIndex{I: idx, Extra: []schema.Clause{postgres.Concurrently{}}},
					},
				},
			},
		},
		{
			name: "add nullable column and add NOT NULL column with DEFAULT",
			changes: []schema.Change{
				&schema.ModifyTable{
					T: existingTable,
					Changes: []schema.Change{
						&schema.AddColumn{C: nullableCol},
						&schema.AddColumn{C: notNullWithDefault},
					},
				},
			},
		},
		{
			name: "non-concurrent index and NOT NULL column on brand-new table in same diff",
			changes: []schema.Change{
				&schema.AddTable{T: newTable},
				&schema.ModifyTable{
					T: newTable,
					Changes: []schema.Change{
						&schema.AddIndex{I: schema.NewIndex("brand_new_widget_idx")},
						&schema.AddColumn{C: notNullNoDefault},
					},
				},
			},
		},
		{
			name: "destructive drops allowed with explicit non-empty reason",
			changes: []schema.Change{
				&schema.DropTable{T: schema.NewTable("legacy_tmp")},
				&schema.ModifyTable{
					T: existingTable,
					Changes: []schema.Change{
						&schema.DropColumn{C: nullableCol},
						&schema.ModifyColumn{From: nullableCol, To: notNullNoDefault, Change: schema.ChangeNull},
					},
				},
			},
			opts: []ZeroDowntimeOption{WithAllowDestructive("legacy column removed after v2.90 release")},
		},
	}

	for _, tc := range positiveCases {
		t.Run("positive/"+tc.name, func(t *testing.T) {
			if err := run(tc.changes, tc.opts...); err != nil {
				t.Fatalf("expected plan to pass, got error: %v", err)
			}
		})
	}

	// Negative controls: ADR-0006 violations must be rejected with *ZeroDowntimeError.
	negativeCases := []struct {
		name       string
		changes    []schema.Change
		opts       []ZeroDowntimeOption
		wantSubstr string
	}{
		{
			name: "non-concurrent AddIndex on existing table",
			changes: []schema.Change{
				&schema.ModifyTable{T: existingTable, Changes: []schema.Change{&schema.AddIndex{I: idx}}},
			},
			wantSubstr: "must use CONCURRENTLY",
		},
		{
			name: "non-concurrent DropIndex on existing table",
			changes: []schema.Change{
				&schema.ModifyTable{T: existingTable, Changes: []schema.Change{&schema.DropIndex{I: idx}}},
			},
			wantSubstr: "DROP INDEX",
		},
		{
			name: "AddColumn NOT NULL without DEFAULT on existing table",
			changes: []schema.Change{
				&schema.ModifyTable{T: existingTable, Changes: []schema.Change{&schema.AddColumn{C: notNullNoDefault}}},
			},
			wantSubstr: "NOT NULL without DEFAULT",
		},
		{
			name: "ModifyColumn SET NOT NULL without opt-in",
			changes: []schema.Change{
				&schema.ModifyTable{
					T: existingTable,
					Changes: []schema.Change{
						&schema.ModifyColumn{From: nullableCol, To: notNullNoDefault, Change: schema.ChangeNull},
					},
				},
			},
			wantSubstr: "SET NOT NULL",
		},
		{
			name: "DropColumn without opt-in",
			changes: []schema.Change{
				&schema.ModifyTable{T: existingTable, Changes: []schema.Change{&schema.DropColumn{C: nullableCol}}},
			},
			wantSubstr: "DROP COLUMN",
		},
		{
			name:       "DropTable without opt-in",
			changes:    []schema.Change{&schema.DropTable{T: existingTable}},
			wantSubstr: "DROP TABLE",
		},
		{
			name:       "DropTable with blank opt-in reason still rejected",
			changes:    []schema.Change{&schema.DropTable{T: existingTable}},
			opts:       []ZeroDowntimeOption{WithAllowDestructive("   ")},
			wantSubstr: "DROP TABLE",
		},
	}

	for _, tc := range negativeCases {
		t.Run("negative/"+tc.name, func(t *testing.T) {
			err := run(tc.changes, tc.opts...)
			if err == nil {
				t.Fatalf("expected ADR-0006 violation containing %q, got nil", tc.wantSubstr)
			}
			var zdErr *ZeroDowntimeError
			if !errors.As(err, &zdErr) {
				t.Fatalf("expected *ZeroDowntimeError, got %T: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantSubstr, err.Error())
			}
		})
	}
}

func TestPlanWriterApplyHook(t *testing.T) {
	t.Parallel()

	calledNext := false
	next := entschema.ApplyFunc(func(_ context.Context, _ dialect.ExecQuerier, _ *migrate.Plan) error {
		calledNext = true
		return errors.New("must not execute DDL in dry-run")
	})

	plan := &migrate.Plan{
		Directives: []string{"-- +migrate no-transaction", "atlas:txmode none"},
		Changes: []*migrate.Change{
			{
				Comment: "Build hot lookup index concurrently",
				Cmd:     `CREATE INDEX CONCURRENTLY IF NOT EXISTS "asset_org_idx" ON "asset" ("organizationId")`,
			},
			{
				Cmd: `DROP INDEX CONCURRENTLY IF EXISTS "asset_old_idx";`,
			},
		},
	}

	var buf bytes.Buffer
	if err := PlanWriterApplyHook(&buf)(next).Apply(context.Background(), nil, plan); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calledNext {
		t.Fatal("PlanWriterApplyHook must not invoke next.Apply")
	}

	want := strings.Join([]string{
		"-- +migrate no-transaction",
		"-- atlas:txmode none",
		"",
		"-- Build hot lookup index concurrently",
		`CREATE INDEX CONCURRENTLY IF NOT EXISTS "asset_org_idx" ON "asset" ("organizationId");`,
		`DROP INDEX CONCURRENTLY IF EXISTS "asset_old_idx";`,
		"",
	}, "\n")
	if buf.String() != want {
		t.Fatalf("rendered SQL mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), want)
	}

	// FormatPlanSQL helper returns identical output.
	formatted, err := FormatPlanSQL(plan)
	if err != nil || formatted != want {
		t.Fatalf("FormatPlanSQL mismatch: err=%v got=%q", err, formatted)
	}

	// Negative controls: nil writer, nil plan, cancelled context.
	if err := PlanWriterApplyHook(nil)(next).Apply(context.Background(), nil, plan); err == nil {
		t.Fatal("expected error for nil writer")
	}
	if err := PlanWriterApplyHook(&buf)(next).Apply(context.Background(), nil, nil); err == nil {
		t.Fatal("expected error for nil plan")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := PlanWriterApplyHook(&buf)(next).Apply(cancelled, nil, plan); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestChecksumHelpers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	migPath := filepath.Join(dir, "20261214120000_init.sql")
	if err := os.WriteFile(migPath, []byte("CREATE TABLE IF NOT EXISTS demo (id text PRIMARY KEY);\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing atlas.sum fails validation.
	if err := VerifyDirChecksum(dir); !errors.Is(err, migrate.ErrChecksumNotFound) {
		t.Fatalf("expected ErrChecksumNotFound before writing atlas.sum, got %v", err)
	}

	// WriteDirChecksum produces a valid atlas.sum that VerifyDirChecksum accepts.
	written, err := WriteDirChecksum(dir)
	if err != nil {
		t.Fatalf("WriteDirChecksum failed: %v", err)
	}
	computed, err := HashDir(dir)
	if err != nil {
		t.Fatalf("HashDir failed: %v", err)
	}
	if written.Sum() != computed.Sum() {
		t.Fatalf("written sum %q != computed sum %q", written.Sum(), computed.Sum())
	}
	if err := VerifyDirChecksum(dir); err != nil {
		t.Fatalf("VerifyDirChecksum failed on valid dir: %v", err)
	}

	// VerifyFSChecksum works on in-memory fs.FS too.
	sumBytes, err := os.ReadFile(filepath.Join(dir, migrate.HashFileName))
	if err != nil {
		t.Fatal(err)
	}
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatal(err)
	}
	memFS := fstest.MapFS{
		"sql/20261214120000_init.sql": {Data: sqlBytes},
		"sql/atlas.sum":               {Data: sumBytes},
	}
	if err := VerifyFSChecksum(memFS, "sql"); err != nil {
		t.Fatalf("VerifyFSChecksum failed on valid MapFS: %v", err)
	}

	// Negative control: mutating SQL without updating atlas.sum fails with ErrChecksumMismatch.
	if err := os.WriteFile(migPath, []byte("CREATE TABLE IF NOT EXISTS demo (id text PRIMARY KEY, extra text);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDirChecksum(dir); !errors.Is(err, migrate.ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch after modifying SQL, got %v", err)
	}
}
