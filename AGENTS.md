# Shots Development Rules

Shots (`PlaybookMediaLLC/shots`) is the release-readiness platform (fork of
`KartikLabhshetwar/screenshot-studio`). Go, Ent, and Temporal own all product
data and durable work. Nearest `AGENTS.md` wins for its directory; current code,
this file, and [server/README.md](server/README.md) override historical RFCs and
`docs/ARCHITECTURE.md`.

## Repository layout

- `server/`: Go backend (APIs, workers, Ent models in `ent/schema/`, SQL
  migrations in `platformmigrations/sql/`, Temporal workers in `internal/temporal*`).
- `clients/`: npm workspace (`apps/web/`, `apps/collab-server/`, `packages/`,
  `integrations/`). Web rules: [clients/apps/web/AGENTS.md](clients/apps/web/AGENTS.md).
- `founder-hub/`: Shots Founder Hub (pnpm + Cargo workspace; desktop, mobile,
  CLI, API). Governed by [founder-hub/AGENTS.md](founder-hub/AGENTS.md); CI in
  `.github/workflows/founder-hub-*.yml`. Note: `founder-hub/apps/web/` is **not
  deployed** — live Founder Hub web UI lives in `clients/apps/web/`.
- `verification/`: Golden path, invariant, formal (`specs/*.tla`, `smt/`),
  architectural, and integrity checks.
- `dev/`, `infra/`, `docs/`: Local stacks (`dev/studio`, `dev/native-stack`),
  guardrails (`dev/guardrails`), Helm/DO infra, ADRs (`docs/adr/README.md`).

## Reuse before writing new code

1. Name the owning package and layer from the table below.
2. Search the owner, neighbors, and shared owners (`rg` or code-review-graph)
   and read candidate source, callers, contracts, and tests.
3. Prefer in order: **Use** → **Extend** → **Extract** (≥2 real consumers) →
   **Create** (state in 1 line why the similar candidate did not fit).
4. Never reuse across incompatible auth, tenant scope, side effects, or boundaries.

| Concern | Canonical Owner |
| --- | --- |
| UI primitives & shell | `web/components/ui/` (enforced by `clients/eslint.config.mjs`); `web/components/platform-{ui,shell}/` |
| Rich-text editor | `clients/packages/platejs-editor` (imports nothing from `apps/web`) |
| Web API contracts & errors | `web/lib/api/{contracts/,schemas.ts,route.ts,platform-errors.ts}` |
| Web → Go backend transport | `web/lib/backend/sdk.ts` over `clients/packages/screenshot-studio-backend-sdk` |
| Public REST client | `clients/packages/shots-api-client` (generated via `npm run api:generate`) |
| Auth, roles, permissions | `web/lib/auth/{access.ts,permissions.ts,api-key-scopes.ts}` (Go: `server/internal/workspaceroles`) |
| Tenant domains & billing | `web/lib/{tenant,workspace,core,billing}/`; Go `server/internal/{product,workspaceplan,quota}` |
| SSRF & outbound egress | `web/lib/launch/safe-fetch.ts`; Go `server/internal/publicnet` |
| Go HTTP & durable work | `server/internal/httpapi`, `server/internal/temporal*`, `server/internal/{webhooks,notifications}` |
| Data model & migrations | `server/ent/schema` + `server/platformmigrations/sql` (social: `server/internal/social/{ent,migrations}`) |
| E2E hooks & test helpers | `web/lib/e2e-hooks.ts`, `web/test/e2e/framework/`, Go `*_test.go` |

### Boundaries (ADR-0002)

- **Web never touches the database** (`web-database-boundary.test.ts`).
- **Thin handlers:** route handlers, tRPC routers, MCP tools, and Go HTTP
  handlers adapt transport only; put business rules in domain packages.
- **Product vs. Social separation:** separate Ent clients and migrations;
  customer publishing uses product state + social provider adapters directly.
- **Keep upstream merges cheap:** put platform code in new platform files; do
  not move platform logic into or reformat upstream editor files
  ([upstream sync runbook](docs/upstream-sync.md)).

## Engineering standards

- **Types & single source of truth:** No `any`; validate every runtime boundary
  with Zod (`z.infer`). Never hand-edit generated OpenAPI, `shots-api-client`,
  or Ent files; regenerate them. npm is the only JS package manager outside
  `founder-hub/`.
- **Security & tenancy (ADR-0007):** Authenticate/authorize through
  `web/lib/auth/access.ts` and `route(contract)`; Go re-validates session and
  membership through Ent. Scope every query/mutation to the resolved
  organization; verify org ownership of every nested referenced entity.
- **Money, approvals, & idempotency (ADR-0008):** Keep Stripe integer minor
  units + currency, verify HMAC (`web/lib/billing/signature.ts`), keep webhook
  ingestion idempotent, and record `AuditLog` in-tx. Change plan/approval state
  only via `web/lib/billing/stripe-events.ts` and `campaignPostTransitions`
  (`web/lib/tenant/campaign-status.ts`). **Never auto-retry non-idempotent
  provider mutations:** set `MaximumAttempts: 1` and record ambiguous outcomes
  as `UNKNOWN_DELIVERY`.
- **Errors:** Map failures through `web/lib/api/platform-errors.ts` and
  `server/internal/product/user_errors.go`. Never swallow errors or return
  defaults that hide failures.
- **Compatibility (ADR-0006/0009):** Every schema change needs both Ent schema
  and a reviewed SQL migration; keep Temporal `workflow.GetVersion` branches for
  replay; list intentional public API breaks in
  `server/internal/shotsapi/breaking-changes-allowed.txt`.
- **Tests:** Prove behavior at the lowest tier that shows it (unit → server →
  Go → real-DB/E2E). Assert persisted outcomes, not mock call counts. Never mock
  auth, tenancy, or DB constraints in E2E flows.
- **Branches & releases:** Branch from `develop` and target `develop`. Only
  `develop` targets `main` (merge commit, never squash). See
  [docs/branching-and-releases.md](docs/branching-and-releases.md) and
  [docs/chrome-web-store-release.md](docs/chrome-web-store-release.md).

## Mandatory workflow (implement, verify, review, video evidence)

For implementation, bug fixes, and refactors follow:
**Impact & Scope → Implement → Verify → Independent Review → Fix Blockers → Re-verify → Narrated Video Evidence → Report.**

1. **Before coding:** Run `node verification/change-impact.mjs --files <paths>`
   and consult `verification/golden-paths.json`, `verification/invariants.json`,
   `verification/spec-map.json`, `verification/incident-regressions.json`, and
   `docs/adr/README.md`.
2. **Fast inner loop:** Run `make verify-affected` (<15s targeted lint, type,
   unit, and Go checks) while iterating.
3. **Full verification:** Run `make verify-golden-paths` (Tier 0: registry,
   architecture, formal specs, SMT policies, instruction guard, integrity) plus
   impacted checks: `npm run quality:check` (in `clients/`), `make -C server check`,
   `make check-queries`, `npm run api:generate` (if contracts changed),
   `python3 dev/verify-rfcs.py` (if `docs/rfcs/` changed), and `make e2e` /
   `make tenant-isolation` / `./dev/social-gate` as impacted.
4. **Independent review:** Before declaring work complete, delegate parallel
   read-only `reviewer` subagents (`structure`, `perf`, `chaos`, `qa`, `lean` +
   relevant stack specialists). Verify findings, fix confirmed blockers, rerun
   checks, and record a `Ship` or `No-ship` verdict. (Docs-only/trivial edits
   may self-review with disclosure; if subagents are unavailable for substantive
   work, disclose fallback and keep PR in draft.)
5. **Mandatory PR narrated video evidence:** Automatically follow
   [.agents/skills/pr-video-evidence/SKILL.md](.agents/skills/pr-video-evidence/SKILL.md)
   using the canonical root pipeline (`npm run devx:video-evidence` /
   `dev/pr-video-evidence/cli.mjs` camelCase schema) against the real running app
   (`make up` or `dev/native-stack up`), inspect keyframes/audio, embed the
   playable MP4 directly in the PR description via `publish-pr`, and keep
   incomplete/failing PRs in draft. Never merge without human authorization.
6. **Handoff:** Report Reused, New (1-line rationale), Affected callers, exact
   Checks run (with pass/fail & skipped disclosures), commit SHA, review verdict,
   and video evidence attachment.

## Mandatory Golden Path Protection and Regression Verification

- **Registries & engines:** `verification/golden-paths.json`,
  `verification/invariants.json`, `verification/spec-map.json`,
  `verification/incident-regressions.json`, `verification/change-impact.mjs`,
  `verification/validate-registry.mjs`, `verification/enforce-architecture.mjs`,
  `verification/verify-integrity.mjs`, `verification/verify-agent-instructions.mjs`,
  `verification/smt/verify-policies.py`, `verification/mutation/run-mutations.mjs`.
- **Defect loop (ADR-0010):** Reproduce → root-cause → failing test first → fix
  → verify → audit sibling modules → extend class check → register in
  `verification/incident-regressions.json`.
- **New critical paths (ADR-0013):** Register every new critical route/workflow
  in `verification/golden-paths.json` and update formal specs (`verification/specs/*.tla`)
  whenever state-machine behavior changes (ADR-0005).

### Prohibited agent behavior

Agents MUST NEVER:
- Skip required verification or claim checks passed without execution evidence.
- Delete/skip failing tests (`.skip`, `.todo`, `.only`, `t.Skip`), drop
  assertions, or replace behavioral checks with HTTP-200 smoke checks.
- Lower mutation (`verification/mutation/baseline.json`), coverage, query, or
  bundle budgets, or add unjustified `eslint-disable`, `@ts-ignore`,
  `@ts-nocheck`, or `//nolint` directives in protected paths.
- Remove golden paths, invariants, or regressions from `verification/*.json`, or
  weaken `verification/`, `AGENTS.md`, or `.github/workflows/ci.yml`
  (CODEOWNERS-protected per ADR-0011).
