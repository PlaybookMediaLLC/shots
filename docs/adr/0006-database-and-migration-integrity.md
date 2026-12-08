# ADR-0006: Database and Migration Integrity

- **Status:** Accepted
- **Date:** 2026-12-06

## Architectural Law

1. Go Ent schemas (`server/ent/schema/`, `server/internal/social/ent/schema/`) and reviewed SQL migrations (`server/platformmigrations/sql/`, `server/internal/social/migrations/`) are the sole database authorities.
2. Runtime `Schema.Create` is strictly forbidden.
3. New SQL migrations must obey zero-downtime safety rules: `CONCURRENTLY` + `IF NOT EXISTS` on existing-table indexes with `-- +migrate no-transaction`, `DEFAULT` on new `NOT NULL` columns, explicit `-- allow-destructive: <reason>` comments on destructive DDL, and repeat-apply idempotency.
4. Migrations must preserve existing data and critical PostgreSQL `CHECK`, `UNIQUE`, and foreign-key constraints.

## Why It Exists

Unreviewed DDL, table-locking index builds, missing defaults, or silent Ent-vs-SQL drift cause production outages, data corruption, and rolling-deploy failures.

## What Violates It

- Calling `client.Schema.Create(...)` anywhere in `server/cmd/` or `server/internal/`.
- Adding a SQL migration with `CREATE INDEX` (without `CONCURRENTLY`), `ADD COLUMN ... NOT NULL` (without `DEFAULT`), or `DROP TABLE`/`DROP COLUMN`/`TRUNCATE` without `-- allow-destructive: <reason>`.
- Dropping required integrity constraints (credit non-negativity, idempotency unique keys, billing event uniqueness).
- Committing Ent schema changes without running `make -C server generate` and adding a matching SQL migration.

## Mechanical Enforcement

- `server/internal/httpapi/guardrails_test.go` (bans `Schema.Create`).
- `server/platformmigrations/migrations_test.go` (SQL safety linter + fresh & repeat-apply idempotency).
- `server/platformmigrations/schema_conformance_test.go` (real-Postgres schema constraint, data preservation, and historical-to-current migration verification).
- `server/Makefile` (`make check` verifies generated Ent code is current).

## Enforcement Tests

- `server/platformmigrations/migrations_test.go` (includes negative SQL controls).
- `server/platformmigrations/schema_conformance_test.go`.
- `server/internal/httpapi/guardrails_test.go` (`TestServerStaticGuardrailsNegativeControls`).

## Authorized Change Process

Destructive DDL requires an explicit per-statement `-- allow-destructive: <reason>` comment, a data-migration/backfill test, and CODEOWNER review.
