// Package entmigrate provides reusable Atlas DiffHook and ApplyHook builders,
// offline SQL plan rendering helpers, and pure-Go atlas.sum integrity checks
// aligned with ADR-0006 (zero-downtime PostgreSQL migrations).
package entmigrate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"ariga.io/atlas/sql/migrate"
	"ariga.io/atlas/sql/postgres"
	"ariga.io/atlas/sql/schema"
	"entgo.io/ent/dialect"
	entschema "entgo.io/ent/dialect/sql/schema"
)

// internalMigrationTables are bookkeeping tables managed by migration runners
// in the shared public schema. They must never be created, modified, or dropped
// by Ent/Atlas schema diffs.
var internalMigrationTables = map[string]bool{
	"_screenshot_studio_go_migrations": true,
	"_social_migrations":               true,
	"_prisma_migrations":               true,
	"_postiz_go_migrations":            true,
	"atlas_schema_revisions":           true,
}

// IsInternalMigrationTable reports whether name is a reserved migration
// bookkeeping table in the shared public schema.
func IsInternalMigrationTable(name string) bool {
	return internalMigrationTables[name]
}

// OwnedTableSet builds an ownership map from Ent-generated table definitions
// (for example, ent/migrate.Tables).
func OwnedTableSet(tables ...*entschema.Table) map[string]bool {
	owned := make(map[string]bool, len(tables))
	for _, t := range tables {
		if t == nil || t.Name == "" {
			continue
		}
		owned[t.Name] = true
	}
	return owned
}

// OwnedTableNames builds an ownership map from explicit table names.
func OwnedTableNames(names ...string) map[string]bool {
	owned := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" {
			continue
		}
		owned[name] = true
	}
	return owned
}

// FilterOwnedTablesDiffHook isolates an Ent schema diff to the tables in
// ownedTables, excluding foreign tables (such as legacy social tables in the
// shared public schema) and all internal migration bookkeeping tables.
//
// Input schemas are shallow-cloned so callers' schema values are never mutated.
// Passing an empty ownedTables map fails closed with an error during Diff.
func FilterOwnedTablesDiffHook(ownedTables map[string]bool) entschema.DiffHook {
	allowed := make(map[string]bool, len(ownedTables))
	for name, ok := range ownedTables {
		if ok && name != "" && !IsInternalMigrationTable(name) {
			allowed[name] = true
		}
	}

	isOwned := func(t *schema.Table) bool {
		return t != nil && allowed[t.Name] && !IsInternalMigrationTable(t.Name)
	}

	filterSchema := func(s *schema.Schema) *schema.Schema {
		if s == nil {
			return nil
		}
		clone := *s
		filtered := make([]*schema.Table, 0, len(s.Tables))
		for _, t := range s.Tables {
			if isOwned(t) {
				filtered = append(filtered, t)
			}
		}
		clone.Tables = filtered
		return &clone
	}

	return func(next entschema.Differ) entschema.Differ {
		return entschema.DiffFunc(func(current, desired *schema.Schema) ([]schema.Change, error) {
			if len(allowed) == 0 {
				return nil, errors.New("entmigrate: FilterOwnedTablesDiffHook requires at least one owned table")
			}
			changes, err := next.Diff(filterSchema(current), filterSchema(desired))
			if err != nil {
				return nil, err
			}
			out := make([]schema.Change, 0, len(changes))
			for _, ch := range changes {
				switch c := ch.(type) {
				case *schema.AddTable:
					if isOwned(c.T) {
						out = append(out, c)
					}
				case *schema.DropTable:
					if isOwned(c.T) {
						out = append(out, c)
					}
				case *schema.ModifyTable:
					if isOwned(c.T) {
						out = append(out, c)
					}
				case *schema.RenameTable:
					if isOwned(c.From) || isOwned(c.To) {
						out = append(out, c)
					}
				default:
					out = append(out, ch)
				}
			}
			return out, nil
		})
	}
}

// RenameColumnDiffHook converts a paired DropColumn(from) + AddColumn(to) on
// table into a single RenameColumn change. It fails closed if the rename
// specification is invalid or if the diff does not contain a matching pair
// (preventing silent destructive drops from typos).
func RenameColumnDiffHook(table, from, to string) entschema.DiffHook {
	return func(next entschema.Differ) entschema.Differ {
		return entschema.DiffFunc(func(current, desired *schema.Schema) ([]schema.Change, error) {
			if strings.TrimSpace(table) == "" || strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
				return nil, fmt.Errorf("entmigrate: RenameColumnDiffHook requires non-empty table (%q), from (%q), and to (%q)", table, from, to)
			}
			if from == to {
				return nil, fmt.Errorf("entmigrate: RenameColumnDiffHook for %q requires distinct from and to column names (%q)", table, from)
			}
			changes, err := next.Diff(current, desired)
			if err != nil {
				return nil, err
			}

			out := make([]schema.Change, len(changes))
			copy(out, changes)

			foundTable := false
			for i, ch := range out {
				mod, ok := ch.(*schema.ModifyTable)
				if !ok || mod.T == nil || mod.T.Name != table {
					continue
				}
				foundTable = true

				dropIdx, addIdx := -1, -1
				var dropCol, addCol *schema.Column
				for j, sub := range mod.Changes {
					switch sc := sub.(type) {
					case *schema.DropColumn:
						if sc.C != nil && sc.C.Name == from {
							dropIdx = j
							dropCol = sc.C
						}
					case *schema.AddColumn:
						if sc.C != nil && sc.C.Name == to {
							addIdx = j
							addCol = sc.C
						}
					}
				}

				switch {
				case dropIdx == -1 && addIdx == -1:
					return nil, fmt.Errorf("entmigrate: rename %s.%s -> %s: neither DropColumn(%q) nor AddColumn(%q) present in diff", table, from, to, from, to)
				case dropIdx == -1:
					return nil, fmt.Errorf("entmigrate: rename %s.%s -> %s: found AddColumn(%q) without matching DropColumn(%q)", table, from, to, to, from)
				case addIdx == -1:
					return nil, fmt.Errorf("entmigrate: rename %s.%s -> %s: found DropColumn(%q) without matching AddColumn(%q)", table, from, to, from, to)
				}

				insertAt := min(dropIdx, addIdx)
				rewritten := make([]schema.Change, 0, len(mod.Changes)-1)
				for j, sub := range mod.Changes {
					if j == insertAt {
						rewritten = append(rewritten, &schema.RenameColumn{From: dropCol, To: addCol})
					}
					if j == dropIdx || j == addIdx {
						continue
					}
					rewritten = append(rewritten, sub)
				}
				modCopy := *mod
				modCopy.Changes = rewritten
				out[i] = &modCopy
				break
			}

			if !foundTable {
				return nil, fmt.Errorf("entmigrate: rename %s.%s -> %s: table %q has no ModifyTable change in diff", table, from, to, table)
			}
			return out, nil
		})
	}
}

// ZeroDowntimeOption configures ZeroDowntimeGuardDiffHook.
type ZeroDowntimeOption func(*zeroDowntimeConfig)

type zeroDowntimeConfig struct {
	allowDestructive bool
	reason           string
}

// WithAllowDestructive opts into destructive changes (DROP TABLE, DROP COLUMN,
// or ALTER COLUMN ... SET NOT NULL) when accompanied by a non-empty justification.
func WithAllowDestructive(reason string) ZeroDowntimeOption {
	return func(cfg *zeroDowntimeConfig) {
		trimmed := strings.TrimSpace(reason)
		if trimmed != "" {
			cfg.allowDestructive = true
			cfg.reason = trimmed
		}
	}
}

// ZeroDowntimeError reports one or more ADR-0006 zero-downtime DDL violations
// detected in a migration diff.
type ZeroDowntimeError struct {
	Violations []string
}

func (e *ZeroDowntimeError) Error() string {
	return fmt.Sprintf("entmigrate: ADR-0006 zero-downtime DDL violations (%d):\n  - %s", len(e.Violations), strings.Join(e.Violations, "\n  - "))
}

// ZeroDowntimeGuardDiffHook validates a schema diff against ADR-0006 rules:
//   - CREATE INDEX and DROP INDEX on existing tables must use CONCURRENTLY.
//   - ADD COLUMN ... NOT NULL on existing tables must provide a DEFAULT.
//   - DROP TABLE, DROP COLUMN, and ALTER COLUMN ... SET NOT NULL require an
//     explicit WithAllowDestructive("<reason>") opt-in.
//
// Newly created tables (present as AddTable in the same diff) are exempt from
// existing-table index and NOT NULL restrictions because they hold no rows yet.
func ZeroDowntimeGuardDiffHook(opts ...ZeroDowntimeOption) entschema.DiffHook {
	var cfg zeroDowntimeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next entschema.Differ) entschema.Differ {
		return entschema.DiffFunc(func(current, desired *schema.Schema) ([]schema.Change, error) {
			changes, err := next.Diff(current, desired)
			if err != nil {
				return nil, err
			}

			newTables := make(map[string]bool)
			for _, ch := range changes {
				if add, ok := ch.(*schema.AddTable); ok && add.T != nil {
					newTables[strings.ToLower(add.T.Name)] = true
				}
			}

			var violations []string
			for _, ch := range changes {
				switch c := ch.(type) {
				case *schema.DropTable:
					if !cfg.allowDestructive {
						name := "<unknown>"
						if c.T != nil {
							name = c.T.Name
						}
						violations = append(violations, fmt.Sprintf("DROP TABLE %q is destructive; justify with WithAllowDestructive", name))
					}
				case *schema.ModifyTable:
					if c.T == nil {
						continue
					}
					tableName := c.T.Name
					isNewTable := newTables[strings.ToLower(tableName)]
					for _, sub := range c.Changes {
						switch sc := sub.(type) {
						case *schema.AddIndex:
							if !isNewTable && !hasConcurrentlyClause(sc.Extra) {
								idxName := "<unnamed>"
								if sc.I != nil && sc.I.Name != "" {
									idxName = sc.I.Name
								}
								violations = append(violations, fmt.Sprintf("CREATE INDEX %q on existing table %q must use CONCURRENTLY", idxName, tableName))
							}
						case *schema.DropIndex:
							if !isNewTable && !hasConcurrentlyClause(sc.Extra) {
								idxName := "<unnamed>"
								if sc.I != nil && sc.I.Name != "" {
									idxName = sc.I.Name
								}
								violations = append(violations, fmt.Sprintf("DROP INDEX %q on existing table %q must use CONCURRENTLY", idxName, tableName))
							}
						case *schema.AddColumn:
							if !isNewTable && sc.C != nil && sc.C.Type != nil && !sc.C.Type.Null && sc.C.Default == nil {
								violations = append(violations, fmt.Sprintf("ADD COLUMN %q.%q NOT NULL without DEFAULT violates ADR-0006", tableName, sc.C.Name))
							}
						case *schema.ModifyColumn:
							if !isNewTable && !cfg.allowDestructive &&
								sc.Change.Is(schema.ChangeNull) &&
								sc.From != nil && sc.To != nil &&
								sc.From.Type != nil && sc.To.Type != nil &&
								sc.From.Type.Null && !sc.To.Type.Null {
								violations = append(violations, fmt.Sprintf("ALTER COLUMN %q.%q SET NOT NULL acquires AccessExclusive lock; use a NOT VALID CHECK constraint or WithAllowDestructive", tableName, sc.To.Name))
							}
						case *schema.DropColumn:
							if !cfg.allowDestructive {
								colName := "<unknown>"
								if sc.C != nil {
									colName = sc.C.Name
								}
								violations = append(violations, fmt.Sprintf("DROP COLUMN %q.%q is destructive; justify with WithAllowDestructive", tableName, colName))
							}
						}
					}
				}
			}

			if len(violations) > 0 {
				return nil, &ZeroDowntimeError{Violations: violations}
			}
			return changes, nil
		})
	}
}

func hasConcurrentlyClause(clauses []schema.Clause) bool {
	for _, cl := range clauses {
		switch cl.(type) {
		case *postgres.Concurrently, postgres.Concurrently:
			return true
		}
	}
	return false
}

// PlanWriterApplyHook returns an Ent ApplyHook that renders the planned SQL to
// w without executing any DDL against the database (offline dry-run review).
func PlanWriterApplyHook(w io.Writer) entschema.ApplyHook {
	return func(_ entschema.Applier) entschema.Applier {
		return entschema.ApplyFunc(func(ctx context.Context, _ dialect.ExecQuerier, plan *migrate.Plan) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return WritePlan(w, plan)
		})
	}
}

// WritePlan renders a migrate.Plan as reviewable SQL statements into w,
// preserving file-level directives (separated from SQL by a blank line as
// required by Atlas) and per-change comments.
func WritePlan(w io.Writer, plan *migrate.Plan) error {
	if w == nil {
		return errors.New("entmigrate: nil plan writer")
	}
	if plan == nil {
		return errors.New("entmigrate: nil migration plan")
	}
	var buf bytes.Buffer
	delimiter := plan.Delimiter
	if delimiter == "" {
		delimiter = ";"
	}
	if len(plan.Directives) > 0 {
		for _, d := range plan.Directives {
			line := strings.TrimSpace(d)
			if line == "" {
				continue
			}
			if !strings.HasPrefix(line, "--") {
				line = "-- " + line
			}
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		if buf.Len() > 0 {
			buf.WriteByte('\n')
		}
	}
	for _, ch := range plan.Changes {
		if ch == nil {
			continue
		}
		if comment := strings.TrimSpace(ch.Comment); comment != "" {
			for _, line := range strings.Split(comment, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "--") {
					buf.WriteString(trimmed)
				} else {
					buf.WriteString("-- ")
					buf.WriteString(trimmed)
				}
				buf.WriteByte('\n')
			}
		}
		cmd := strings.TrimSpace(ch.Cmd)
		if cmd == "" {
			continue
		}
		buf.WriteString(cmd)
		if !strings.HasSuffix(cmd, delimiter) {
			buf.WriteString(delimiter)
		}
		buf.WriteByte('\n')
	}
	_, err := io.Copy(w, &buf)
	return err
}

// FormatPlanSQL renders plan to a SQL string via WritePlan.
func FormatPlanSQL(plan *migrate.Plan) (string, error) {
	var buf bytes.Buffer
	if err := WritePlan(&buf, plan); err != nil {
		return "", err
	}
	return buf.String(), nil
}
