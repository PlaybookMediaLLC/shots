# Repository Guardrails

Shots ships layered, automated guardrails so contributors and coding agents can
iterate quickly while limiting the blast radius of bugs, slow queries, bundle
bloat, and runtime regressions.

Every guardrail is self-tested with negative controls and wired into both local
commands and [`.github/workflows/ci.yml`](../.github/workflows/ci.yml).

## Quick local commands

| Command | What it verifies | When to run |
| --- | --- | --- |
| `make guardrails` | Secret leak scan, client format/lint (`--max-warnings=0`), `tsgo` typecheck, unit/server/boundary tests, Go fmt/vet/static/migration linter/query-budget unit tests, RFC verification | Continuously while iterating |
| `make check-queries` | Real-PostgreSQL query budgets, O(1) N+1 invariance, `EXPLAIN (ANALYZE, FORMAT JSON)` exact index usage, index health, and fresh migration idempotency | After touching Go queries, Ent schemas, or SQL migrations |
| `make check-bundle` | Production Next.js build + gzipped JS/CSS chunk and framework + `app/layout` initial JS budgets | After changing web dependencies, layouts, or imports |
| `make guardrails-full` | Everything above + Go `-race` suite + OpenAPI/typed-client drift check | Before pushing substantive changes |
| `make e2e-file SPEC=test/e2e/performance-budgets.spec.ts` | Live production-build route speed, Web Vitals (TTFB, FCP, CLS, load, JS transfer), API/tRPC median/peak latency, zero runtime/hydration errors, zero 5xx | After touching routes, shell, SSR, or hot APIs |

The `.githooks/pre-push` hook (installed by `npm ci` in `clients/` outside CI)
runs `./dev/guardrails pre-push`, a fast diff-scoped subset covering secret
scanning, client formatting/lint/boundaries, and Go static/migration checks. For
emergency WIP pushes only, set `SHOTS_SKIP_PRE_PUSH=1`.

## Guardrail layers

### 1. Database & query performance (`server/`)

- **SQL query budget & N+1 detector** ([`server/internal/database/dbtest/querybudget.go`](../server/internal/database/dbtest/querybudget.go)):
  `dbtest.NewRecordedClient(db)` wraps the Ent `dialect.Driver` (including
  transactions and `PlatformQuery`, without importing `testing` into production
  packages) to measure statement counts, duplicate normalized SQL templates,
  total SQL time, and single-query latency.
- **Hot-path query & N+1 invariance tests** ([`server/internal/product/query_performance_integration_test.go`](../server/internal/product/query_performance_integration_test.go)):
  Seeds realistic multi-row workspace datasets (N=2 and N=12, including real
  `UPLOADED` assets and multiple workspaces) against real PostgreSQL and asserts
  strict query counts, latency budgets, growing result sizes, and O(1)
  query-count invariance for `Bootstrap`, `PageAccess`, `ListWorkspaces`,
  `ListProjects`, `ListReleases`, `ListCampaigns`, `ListContentDrafts`,
  `ListAssets`, and `ListAuditLogs`.
- **PostgreSQL `EXPLAIN` index viability & index health**:
  Verifies zero invalid indexes (`pg_index.indisvalid`), presence of required
  performance indexes, and `EXPLAIN (ANALYZE, FORMAT JSON)` selection of the
  exact expected secondary index with zero sequential scans
  (`SET LOCAL enable_seqscan = off`) across due-post sweeps, keyset lists,
  cleanup sweeps, trigram searches, and membership lookups.
- **SQL migration safety linter & idempotency** ([`server/platformmigrations/migrations_test.go`](../server/platformmigrations/migrations_test.go)):
  Uses a single-pass SQL comment/string scanner to block `CONCURRENTLY` without
  `-- +migrate no-transaction`, block transaction control inside no-tx scripts,
  require `CONCURRENTLY` + `IF NOT EXISTS` for indexes on existing tables and
  `DROP INDEX CONCURRENTLY` in new migrations, require `DEFAULT` for new
  `NOT NULL` column additions, and require per-statement
  `-- allow-destructive: <reason>` comments for `DROP TABLE`/`DROP COLUMN`/
  `TRUNCATE`/`SET NOT NULL`. CI provisions `PLATFORM_MIGRATION_TEST_DATABASE_URL`
  so fresh-apply and repeat-apply idempotency always run.
- **Go static safety guardrails** ([`server/internal/httpapi/guardrails_test.go`](../server/internal/httpapi/guardrails_test.go)):
  AST checks forbid `Schema.Create`, timeout-less `http.DefaultClient`/package
  HTTP helpers, unauthenticated or non-literal `mux.HandleFunc` registrations
  outside the verified public allowlist, unwrapped `mux.Handle` handlers,
  unbounded `io.ReadAll(r.Body)` reads (including inside nested handler
  closures), and handler `panic()` calls.

### 2. Frontend speed, bundle size & static boundaries (`clients/apps/web/`)

- **Production bundle size budget gate** ([`clients/apps/web/scripts/check-bundle-budget.mjs`](../clients/apps/web/scripts/check-bundle-budget.mjs)):
  Measures gzipped JS/CSS chunks plus framework and Next.js 16 `app/layout`
  shared chunks (failing closed if manifests are missing or empty), blocks heavy
  lazy-only runtimes (`ffmpeg-core`, `tesseract.js`, `onnxruntime`,
  `pdfjs-dist`) from entering root chunks, and runs automatically in CI's
  `web-image` job against the exact container image that ships.
- **Static vibe-coding guardrails** ([`clients/apps/web/test/vibe-guardrails.test.ts`](../clients/apps/web/test/vibe-guardrails.test.ts)):
  Enforces heavy-dependency isolation across platform shell, root layouts, and
  core platform routes; blocks secret-named `NEXT_PUBLIC_*` variables; uses the
  TypeScript Compiler API to require `.max()`/`.lte()` bounds on paginated
  `limit`/`pageSize` input schemas and block raw `dangerouslySetInnerHTML`
  outside JSON-LD/allowlisted owners; forbids committed `.only()` in tests; and
  verifies the credential scanner ([`dev/secret-scan.mjs`](../dev/secret-scan.mjs)),
  which also runs in CI's `plan` job on every diff.
- **Existing architectural boundaries**:
  [`web-database-boundary.test.ts`](../clients/apps/web/test/web-database-boundary.test.ts),
  [`api-platform-boundary.test.ts`](../clients/apps/web/test/api-platform-boundary.test.ts),
  [`ci-gates.test.ts`](../clients/apps/web/test/ci-gates.test.ts),
  [`e2e-plan.test.ts`](../clients/apps/web/test/e2e-plan.test.ts),
  [`runtime-guard.test.ts`](../clients/apps/web/test/runtime-guard.test.ts), and
  [`clients/eslint.config.mjs`](../clients/eslint.config.mjs).

### 3. End-to-end runtime health & speed budgets (`clients/apps/web/test/e2e/`)

- **Automatic runtime error guard** ([`clients/apps/web/test/e2e/framework/runtime-guard.ts`](../clients/apps/web/test/e2e/framework/runtime-guard.ts)):
  Wired as an auto-fixture in [`framework/index.ts`](../clients/apps/web/test/e2e/framework/index.ts)
  across every page in the browser context (including popups/secondary tabs) so
  every Playwright spec fails automatically on uncaught `pageerror` exceptions
  or React hydration errors (both dev messages and React 19 production minified
  codes `#418`, `#419`, `#422`, `#423`, `#425`), with explicit per-spec opt-out
  via `allowRuntimeErrors` and strict 5xx opt-in via `allowServerErrors: false`.
- **E2E performance & Web Vitals budgets** ([`clients/apps/web/test/e2e/performance-budgets.spec.ts`](../clients/apps/web/test/e2e/performance-budgets.spec.ts), `@smoke`):
  Measures TTFB, DOMContentLoaded, Load, FCP, CLS, final route match, and JS
  transfer bytes across `/landing`, `/home`, `/publish`, `/library`,
  `/settings`, and `/editor`, plus warmed median/peak latencies for
  `/api/health`, `/api/v1/bootstrap`, and hot tRPC queries, and fast-fail
  negative controls for invalid pagination limits and unauthenticated requests.

## Updating a budget

Never loosen a guardrail to hide a regression. If a legitimate feature requires
adjusting a query count, bundle limit, or latency budget:

1. Measure before and after and verify no N+1 query, missing index, or
   accidental shared-bundle import caused the growth.
2. Document the measured baseline and reason right next to the updated budget
   constant.
3. Re-run `make guardrails-full` and confirm all negative controls still pass.
