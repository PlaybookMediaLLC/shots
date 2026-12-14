---
name: add-tenant-schema
description: Add or change a Shots Go Ent data model and reviewed PostgreSQL migration. Use for tenant tables, lifecycle state, indexes, relations, migrations, lineage, retention fields, idempotency records, audit records, R2 metadata, or schema review.
---

# Add or Change a Shots Tenant Schema (Go Ent + SQL)

Go, Ent (`server/ent/schema/`), and reviewed PostgreSQL migrations (`server/platformmigrations/sql/`) own all product schemas. The web app never touches the database directly.

## Workflow

1. Check `server/ent/schema/` and `server/platformmigrations/sql/` for existing models and conventions (`server/README.md`).
2. Add or update the Ent schema under `server/ent/schema/` with explicit `organizationId` foreign keys, typed `field.Enum(...)` states, non-negative/domain bounds, and `entmeta` annotations as needed (`server/ent/entc.go` enforces `ShotsGuardrailsExtension` and keeps EntGQL default-deny — never opt auth, session, OAuth, API-key, billing-secret, or social schemas into GraphQL).
3. Generate or author a reviewed, zero-downtime SQL migration in `server/platformmigrations/sql/<YYYYMMDDHHMMSS>_<name>.sql`:
   - Prefer `make -C server migrate-diff NAME=<slug> DEV_URL=<clean-pg16-url>` (uses `ent/migrate/main.go` with `ModeReplay`, `FilterOwnedTablesDiffHook`, `RenameColumnDiffHook`, and `ZeroDowntimeGuardDiffHook`) or `make -C server migrate-inspect` for an offline/dry-run SQL preview.
   - For data backfills, use `make -C server migrate-data-new NAME=<slug>` (manual SQL stub) or `make -C server migrate-data-gen FUNC=<generator>` (typed `ent/migrate/migratedata` generator).
   - Keep all zero-downtime DDL rules intact:
     - Use `CREATE INDEX CONCURRENTLY IF NOT EXISTS` with both `-- +migrate no-transaction` (line 1) and `-- atlas:txmode none` on existing tables.
     - Add `NOT NULL` columns with a `DEFAULT`, and add `CHECK`/`FOREIGN KEY` constraints with `NOT VALID` + `VALIDATE CONSTRAINT` where appropriate.
     - Include `CHECK` constraints (`>= 0`, valid ranges) and unique idempotency keys directly in SQL.
4. Keep `atlas.sum` current and verify migration integrity:
   - Run `make -C server migrate-hash` (pure Go, updates both `platformmigrations/sql/atlas.sum` and `internal/social/migrations/atlas.sum`).
   - Run `make -C server migrate-validate` (pass `ATLAS=$(go env GOPATH)/bin/atlas` if MongoDB `atlascli` is earlier on `PATH`, and `DEV_URL=...` to replay SQL against Postgres 16).
   - Run `make -C server migrate-lint DEV_URL=...` and `make -C server migrate-drift DEV_URL=...` against a clean PostgreSQL 16 database.
   - For non-trivial backfills or state upgrades, add a deterministic upgrade test in `server/platformmigrations/` using `ApplyUpTo` / `RunDataMigrationTest` (`platformmigrations/upgrade_harness_test.go`).
5. If the new table is tenant-owned, add it to `server/internal/maintenance/workspaces.go` workspace purge lists (verified by `verification/smt/verify-policies.py`).
6. Run `make -C server generate` and verify `git diff --exit-code -- server/ent server/internal/social/ent server/internal/graphql server/platformmigrations/sql/atlas.sum server/internal/social/migrations/atlas.sum`.
7. Run `make check-queries` (`server/platformmigrations` safety linter, fresh/repeat idempotency, upgrade tests, drift check, and `schema_conformance_test.go`) and `make -C server check`.
