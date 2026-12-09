---
name: add-tenant-schema
description: Add or change a Shots Go Ent data model and reviewed PostgreSQL migration. Use for tenant tables, lifecycle state, indexes, relations, migrations, lineage, retention fields, idempotency records, audit records, R2 metadata, or schema review.
---

# Add or Change a Shots Tenant Schema (Go Ent + SQL)

Go, Ent (`server/ent/schema/`), and reviewed PostgreSQL migrations (`server/platformmigrations/sql/`) own all product schemas. The web app never touches the database directly.

## Workflow

1. Check `server/ent/schema/` and `server/platformmigrations/sql/` for existing models and conventions (`server/README.md`).
2. Add or update the Ent schema under `server/ent/schema/` with explicit `organizationId` foreign keys, typed `field.Enum(...)` states, and non-negative/domain bounds.
3. Author a reviewed, zero-downtime SQL migration in `server/platformmigrations/sql/<YYYYMMDDHHMMSS>_<name>.sql`:
   - Use `CREATE INDEX CONCURRENTLY IF NOT EXISTS` with `-- +migrate no-transaction` on existing tables.
   - Add `NOT NULL` columns with a `DEFAULT`, and add `CHECK`/`FOREIGN KEY` constraints with `NOT VALID` + `VALIDATE CONSTRAINT` where appropriate.
   - Include `CHECK` constraints (`>= 0`, valid ranges) and unique idempotency keys directly in SQL.
4. If the new table is tenant-owned, add it to `server/internal/maintenance/workspaces.go` workspace purge lists (verified by `verification/smt/verify-policies.py`).
5. Run `make -C server generate` and verify `git diff --exit-code -- server/ent`.
6. Run `make check-queries` (`server/platformmigrations` safety linter, fresh/repeat idempotency, and `schema_conformance_test.go`) and `make -C server check`.
