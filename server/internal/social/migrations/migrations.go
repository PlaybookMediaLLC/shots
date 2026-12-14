// Package migrations holds the social schema DDL. 0001_init.sql is generated
// from the original app's Prisma schema (prisma migrate diff --from-empty), so
// a database created here is identical to one the original app created, and an
// existing database of the original app is used as-is. Apply records applied
// files in "_social_migrations" and skips 0001 when the original app already
// created the tables.
package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed *.sql
var files embed.FS

// Files exposes the embedded social migration scripts for safety linting.
func Files() embed.FS { return files }

const (
	noTransactionDirective = "-- +migrate no-transaction"
	atlasNoTxDirective     = "-- atlas:txmode none"
)

// IsNoTransaction reports whether a SQL migration declares that it must execute
// outside a transaction block (for example, CREATE/DROP INDEX CONCURRENTLY).
// It scans leading comment lines (before the first SQL statement) for either
// `-- +migrate no-transaction` or `-- atlas:txmode none`.
func IsNoTransaction(script string) bool {
	rest := strings.TrimPrefix(script, "\uFEFF")
	for len(rest) > 0 {
		line, next, hasNewline := strings.Cut(rest, "\n")
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			if !strings.HasPrefix(trimmed, "--") {
				return false
			}
			if trimmed == noTransactionDirective || trimmed == atlasNoTxDirective {
				return true
			}
		}
		if !hasNewline {
			break
		}
		rest = next
	}
	return false
}

func matchDollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return s[:i+1], true
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return "", false
		}
	}
	return "", false
}

// ScanSQLSkip checks whether sqlText[i:] starts a single-quoted literal,
// dollar-quoted literal, line comment (`--`), or nested block comment
// (`/* */`). If so, it returns the index immediately after the token and the
// replacement string to emit when stripping comments/strings.
func ScanSQLSkip(sqlText string, i int) (end int, replacement string, ok bool) {
	n := len(sqlText)
	if sqlText[i] == '\'' {
		j := i + 1
		for j < n {
			if sqlText[j] == '\'' {
				if j+1 < n && sqlText[j+1] == '\'' {
					j += 2
					continue
				}
				j++
				break
			}
			j++
		}
		return j, "''", true
	}
	if sqlText[i] == '$' {
		if tag, matched := matchDollarTag(sqlText[i:]); matched {
			j := i + len(tag)
			if closeIdx := strings.Index(sqlText[j:], tag); closeIdx >= 0 {
				j += closeIdx + len(tag)
			} else {
				j = n
			}
			return j, "''", true
		}
	}
	if sqlText[i] == '-' && i+1 < n && sqlText[i+1] == '-' {
		j := i + 2
		for j < n && sqlText[j] != '\n' {
			j++
		}
		return j, "", true
	}
	if sqlText[i] == '/' && i+1 < n && sqlText[i+1] == '*' {
		depth := 1
		j := i + 2
		for j < n && depth > 0 {
			if sqlText[j] == '/' && j+1 < n && sqlText[j+1] == '*' {
				depth++
				j += 2
				continue
			}
			if sqlText[j] == '*' && j+1 < n && sqlText[j+1] == '/' {
				depth--
				j += 2
				continue
			}
			j++
		}
		return j, " ", true
	}
	return i, "", false
}

// SplitStatements splits a SQL script on top-level semicolons outside string
// literals, dollar-quoted blocks, and comments, returning non-empty statements
// stripped of comment-only segments.
func SplitStatements(script string) []string {
	var out []string
	start := 0
	emit := func(raw string) {
		var code strings.Builder
		for i := 0; i < len(raw); {
			if next, repl, ok := ScanSQLSkip(raw, i); ok {
				code.WriteString(repl)
				i = next
				continue
			}
			code.WriteByte(raw[i])
			i++
		}
		if strings.TrimSpace(code.String()) != "" {
			out = append(out, strings.TrimSpace(raw))
		}
	}
	for i := 0; i < len(script); {
		if script[i] == '"' {
			j := i + 1
			for j < len(script) {
				if script[j] == '"' {
					if j+1 < len(script) && script[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			i = j
			continue
		}
		if next, _, ok := ScanSQLSkip(script, i); ok {
			i = next
			continue
		}
		if script[i] == ';' {
			emit(script[start:i])
			start = i + 1
		}
		i++
	}
	if start < len(script) {
		emit(script[start:])
	}
	return out
}

func Apply(ctx context.Context, db *sql.DB) error {
	// cutover: keep the applied state recorded under the legacy table name.
	// Delete once every database has run this release.
	if _, err := db.ExecContext(ctx, `DO $$ BEGIN
		IF to_regclass('public."_postiz_go_migrations"') IS NOT NULL THEN
			ALTER TABLE "_postiz_go_migrations" RENAME TO "_social_migrations";
			ALTER TABLE "_social_migrations" RENAME CONSTRAINT "_postiz_go_migrations_pkey" TO "_social_migrations_pkey";
		END IF;
	END $$`); err != nil {
		return fmt.Errorf("rename migrations table: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "_social_migrations" (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}
	entries, err := files.ReadDir(".")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := applyOne(ctx, db, name); err != nil {
			return err
		}
	}
	return nil
}

func applyOne(ctx context.Context, db *sql.DB, name string) error {
	scriptBytes, err := files.ReadFile(name)
	if err != nil {
		return err
	}
	script := string(scriptBytes)
	if IsNoTransaction(script) {
		return applyOneNoTx(ctx, db, name, script)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('screenshot-studio-social-migrations'))`); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM "_social_migrations" WHERE name = $1)`, name).Scan(&done); err != nil {
		return err
	}
	if done {
		return tx.Commit()
	}
	if name == "0001_init.sql" {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regclass('public."Organization"') IS NOT NULL`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			if _, err := tx.ExecContext(ctx, `INSERT INTO "_social_migrations" (name) VALUES ($1)`, name); err != nil {
				return err
			}
			return tx.Commit()
		}
	}
	if _, err := tx.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("apply %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO "_social_migrations" (name) VALUES ($1)`, name); err != nil {
		return err
	}
	return tx.Commit()
}

// applyOneNoTx runs DDL that PostgreSQL forbids inside a transaction block
// (such as CREATE/DROP INDEX CONCURRENTLY) under a session advisory lock on a
// dedicated connection, executing each statement independently.
func applyOneNoTx(ctx context.Context, db *sql.DB, name, script string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtext('screenshot-studio-social-migrations'))`); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtext('screenshot-studio-social-migrations'))`)
	}()
	var done bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM "_social_migrations" WHERE name = $1)`, name).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	for _, stmt := range SplitStatements(script) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply %s: %w", name, err)
		}
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO "_social_migrations" (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, name)
	return err
}
