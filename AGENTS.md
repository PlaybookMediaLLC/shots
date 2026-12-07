# Fork development rules

This repo is a PlaybookMediaLLC fork of KartikLabhshetwar/screenshot-studio.
The fork is the product of record: Shots, the release-readiness platform.
Product direction lives in `docs/company.md` and `docs/vision.md`; the authoritative
execution order lives in `docs/rfcs/README.md` and the README roadmap. Upstream
remains the original browser screenshot editor.

## Repository layout

The repository separates the backend from its clients, as polar.sh does:

- `server/`: the Go backend (APIs, workers, Ent models, migrations). Its
  `Makefile` runs the Go checks; see [server/README.md](server/README.md).
- `clients/`: the npm workspace. Run `npm` commands from here.
  - `apps/web/`: the Next.js web app, including the editor upstream ships at
    its repository root. Its rules are in
    [clients/apps/web/AGENTS.md](clients/apps/web/AGENTS.md).
  - `apps/collab-server/`: the real-time co-editing server.
  - `packages/`: shared libraries (backend SDK, typed API client, editor).
  - `integrations/`: native clients (Raycast, Zapier, Shortcuts) and the
    agent plugin for Claude Code, Codex and OpenCode.
- `dev/`: local development and repository tooling. `dev/studio` (behind
  `make`) runs the Compose stack in `dev/compose*.yaml`; `dev/native-stack`
  runs it as host processes where images cannot be pulled, as in cloud
  sessions (the [run-native-stack skill](.agents/skills/run-native-stack/SKILL.md));
  `dev/verify-rfcs.py` and `dev/release-flow.cjs` back the RFC and release
  checks.
- `infra/`: deployment (Helm chart in `infra/charts/`, DigitalOcean, storage).
- `founder-hub/`: Shots Founder Hub (desktop app, mobile, CLI and its API), a
  separate pnpm and Cargo workspace imported from `dante-founder-hub` with its
  history. Its own [AGENTS.md](founder-hub/AGENTS.md) governs it; its CI is
  `founder-hub-*.yml` in `.github/workflows/` and it releases as
  `founder-hub-v<version>` ([migration plan](docs/founder-hub-monorepo-migration.md)).
- `docs/`: product, architecture and RFC documentation.

When instructions conflict, the `AGENTS.md` nearest to the changed file wins
for its directory. The current code, this file and
[server/README.md](server/README.md) override historical RFC sketches,
[ARCHITECTURE.md](docs/ARCHITECTURE.md) and any skill in `.agents/skills/`
that still names Prisma, PlanetScale or Trigger.dev: Go, Ent and Temporal own
data and durable work now.

## Reuse before writing new code

Every code change follows this workflow. It keeps the monorepo from growing
second copies of components, contracts, queries and business rules.

Before you implement a change, you MUST:

1. Read this file, the `AGENTS.md` nearest to the files you change, and the
   guide it links ([server/README.md](server/README.md) for `server/`,
   [Playbook Core](docs/playbook-core.md) for web platform code). Use the
   matching task skill in `.agents/skills/` when one exists.
2. Name the owner: the app or package, and the layer (UI, web API contract,
   SDK call, Go handler, Go domain, Ent and SQL, Temporal workflow). The
   [owners table](#owners) maps each concern to its directory.
3. Search for code that already does the behavior: components, hooks, zod
   schemas, types, SDK methods, Go domain functions, Ent queries, workflows
   and activities, provider adapters, tests and fixtures. Search the owner,
   its neighbors and the shared owners below, not only the file you opened.
4. Read each candidate's source, callers, contract and tests. With the
   code-review-graph tools ([CLAUDE.md](CLAUDE.md)), start with
   `semantic_search_nodes_tool`, then `query_graph_tool` with `callers_of`,
   `importers_of` and `tests_for`. Use `rg` when the graph is unavailable,
   still building, or does not index the files (Markdown, YAML, generated
   code).
5. Choose by the order below before you create anything.

Take the first option that is correct:

1. **Use** an existing implementation when its behavior and contract fit.
2. **Extend** it when the new behavior belongs there and every existing
   caller and invariant still holds.
3. **Extract** shared behavior into its owner when two real, compatible
   consumers exist.
4. **Create** new code when the candidate is unsuitable: reuse would add a
   dependency the [boundaries](#boundaries) forbid, couple unrelated
   workflows, or change behavior a caller relies on.

Similar-looking code is not interchangeable. Before you reuse it, compare
behavior, authorization, tenant scope, error handling, performance, and side
effects (writes, audit records, emails, provider calls, quota use).

- NEVER create a duplicate because the existing code was hard to find or
  needs a reasonable extension.
- NEVER add an abstraction, option or wrapper for a single use case to make
  code look reusable.
- A new package under `clients/packages/` or a new primitive in
  `clients/apps/web/components/ui/` needs two consumers, or a second adopter named in
  [the RFC index](docs/rfcs/README.md) or the README roadmap.
- When you write new code beside a similar candidate, state in one line, in
  the PR or the handoff, why the candidate did not fit. It is your call; it
  needs no approval.

### Owners

`web/` is short for `clients/apps/web/`.

| Concern | Owner |
| --- | --- |
| UI primitives | `web/components/ui/` (Radix); platform screens: `web/components/platform-ui/`, `web/components/platform-shell/` |
| Rich-text editor | `clients/packages/platejs-editor`, a library that imports nothing from the app |
| Web API contracts and errors | `web/lib/api/contracts/`, `web/lib/api/schemas.ts`, `web/lib/api/route.ts`, `web/lib/api/platform-errors.ts` |
| Product data from the web | `web/lib/backend/sdk.ts` over `clients/packages/screenshot-studio-backend-sdk` |
| Public API client | `clients/packages/shots-api-client`, generated by `npm run api:generate` |
| Sessions, roles, permissions | `web/lib/auth/` (Better Auth); the one authorization path is `web/lib/auth/access.ts` |
| Tenant business domains | `web/lib/tenant/`, `web/lib/workspace/`, `web/lib/core/` ([code layout](docs/playbook-core.md#code-layout)) |
| Plans, billing, credits | `web/lib/billing/`; Go `server/internal/workspaceplan`, `server/internal/quota` |
| Go HTTP handlers | `server/internal/httpapi` (product), `server/internal/social/api` (social) |
| Go business rules | `server/internal/product`, `server/internal/<domain>` |
| Data model and migrations | `server/ent/schema` with `server/platformmigrations/sql`; social: `server/internal/social/ent/schema` with `server/internal/social/migrations` |
| Durable work | Temporal: `server/internal/temporal*`, `server/internal/social/{workflows,activities,worker}` |
| Social providers | `server/internal/social/integrations/social/<provider>` |
| Events and webhooks | `server/internal/webhooks`, `server/internal/notifications` ([outbound webhooks](docs/outbound-webhooks.md), [notification events](docs/workspace-notification-events.md)) |
| Test helpers and fixtures | `web/test/`, `web/test/e2e/framework/`, Go `*_test.go` beside the code |
| End-to-end test hooks | `web/lib/e2e-hooks.ts`; one gate for every behavior the suite needs and production must not have |
| CI pipeline | `.github/workflows/ci.yml` with `dev/e2e-plan.mjs` and `dev/ci-image.cjs` ([the CI pipeline](docs/ci.md)) |
| PR video evidence | `dev/pr-video-evidence/`, `.agents/skills/pr-video-evidence/SKILL.md`, `.github/workflows/pr-video-evidence.yml` |
| Dependencies | `clients/apps/web/package.json`, `clients/package.json`, `server/go.mod`; npm is the only JS package manager outside `founder-hub/`, which uses pnpm and Cargo |
| Founder Hub | `founder-hub/` (its own AGENTS.md); CI `.github/workflows/founder-hub-*.yml`; release config `founder-hub/release-please-config.json` |

Check the dependency files for a library that already does the job before you
add one.

### Boundaries

- The web never touches the database (rule 4 of
  [keep upstream merges cheap](#keep-upstream-merges-cheap)). Do not add a
  web-side query to avoid writing a backend endpoint.
- Route handlers, tRPC procedures, MCP tools and Go HTTP handlers adapt
  transport onto the domain. Put a business rule in `web/lib/tenant`,
  `web/lib/workspace` or `server/internal/<domain>`, where every transport
  shares it; never re-implement it in a handler.
- Product and social records have separate Ent clients, repositories and
  migrations. Customer publishing uses the product post state and calls the
  social provider adapters directly ([server/README.md](server/README.md#architecture)).
  Do not merge product and social logic because it looks alike.
- Platform code may call the upstream editor; it does not move platform logic
  into editor files to share it ([keep upstream merges cheap](#keep-upstream-merges-cheap)).
- Do not move code into a shared package when that crosses a boundary above.
  A few duplicated lines beat a wrong dependency; say why in the handoff.

## Engineering standards

- **Types and validation.** Follow the
  [TypeScript standards](CONTRIBUTING.md#coding-standards): no `any`, typed
  parameters and returns. In TypeScript, parse every runtime boundary
  (request body, webhook, provider response, environment) with the owner's
  zod schema and derive the type with `z.infer`. API code uses only zod-derived types
  ([web rules](clients/apps/web/AGENTS.md)).
- **One source of truth.** Import, never redeclare, a schema, enum, role,
  permission, API-key scope, route, error code, plan or environment variable
  that has an owner. Regenerate the OpenAPI document, `shots-api-client` and
  the Ent clients; never hand-edit generated code.
- **UI primitives.** Render web controls through `web/components/ui/`. A raw
  `<input>`, `<textarea>`, `<select>`, `<option>`, `<label>`, `<button>` or
  `<table>` in app code is an antipattern: it skips the design system's
  focus, invalid, disabled and dark-mode states and the platform-shell styles
  keyed to `data-slot`. Use `Input`, `Textarea`, `Select` (`Combobox` for a
  long or searchable list), `Label`, `Button` (`variant="custom" size={null}`
  for a bespoke control) and `Table`; `Checkbox` for a checkbox, `Slider` for
  a range, `DatePicker` or `DateRangePicker` for days, `TimePicker` for a time,
  `TimeZonePicker` for a zone, `SwatchColorPicker` for a color, `FileDropZone`
  for a visible file input and `Disclosure` for a collapsible section, never
  the browser's `type="date|time|color"` inputs, `<datalist>` or `<details>`.
  Only `components/ui/` itself, `<input type="hidden">` and a hidden file input
  behind a button use the raw elements; ESLint enforces it in
  `clients/eslint.config.mjs`.
- **Compatibility.** Before you change shared code, list its callers and
  keep their behavior or update them in the same change. A public API break
  must be listed in `server/internal/shotsapi/breaking-changes-allowed.txt`.
  A table change needs both its Ent schema and a reviewed SQL migration
  ([database ownership](server/README.md#database-ownership)). Keep
  registered Temporal workflow versions for replay.
- **Security and tenancy.** Authenticate, authorize and build tenant context
  through `web/lib/auth/access.ts` and `route(contract, { auth, handler })`;
  Go re-validates session and membership through Ent. Scope every query and
  mutation to the resolved organization. NEVER widen a permission, scope or
  tenant filter, or skip a check, to make code reusable.
- **Money and side effects.** In billing, credits, quotas and Stripe events,
  keep Stripe's integer minor units with their currency, verify webhook
  signatures (`web/lib/billing/signature.ts`), keep ingestion idempotent, and
  keep the `AuditLog` entry the mutation writes. Change plan and approval
  state only through their owners: `web/lib/billing/stripe-events.ts` and
  `campaignPostTransitions` in `web/lib/tenant/campaign-status.ts`. Never add an automatic retry
  to a provider mutation without an idempotency guarantee: an ambiguous
  publish is `UNKNOWN_DELIVERY` by design.
- **Errors.** Map failures through `web/lib/api/platform-errors.ts` (REST and
  tRPC) and the `userError` helpers in `server/internal/product/user_errors.go`.
  A failure reaches the caller as an error response or a recorded job failure.
  NEVER swallow an error or return a default value that hides it.
- **Tests.** Prove behavior at the lowest tier that can show it, and extend
  the existing test file and fixtures for that behavior before adding new
  ones. Assert results and persisted effects, not internal calls. Never skip,
  weaken or delete a test to get green. The upstream testing section in
  `docs/ARCHITECTURE.md` does not apply.

| Tier | Where | Run |
| --- | --- | --- |
| Unit and contract | `web/test/*.test.ts`; other workspaces: `src/**/*.test.ts` | `npm test` in `clients/` |
| Web server modules | `web/test/*.server.ts` | `npm run test:server` in `clients/` |
| Go | `*_test.go`; `*_integration_test.go` need their `*_TEST_DATABASE_URL` | `make -C server check` |
| Browser flows | `web/test/e2e/*.spec.ts` | `make e2e`, following the [add-e2e-flow skill](.agents/skills/add-e2e-flow/SKILL.md) |
| Whole stack | tenant isolation, social publishing | `make tenant-isolation`, `./dev/social-gate` |

The browser suite runs one lane, against the production image. A test that
needs something the production build turns off asks for it through
`web/lib/e2e-hooks.ts`; never add a second server to run it against. The
`@quarantine` tag and the nightly run that measures it are described in
[the suite's README](clients/apps/web/test/e2e/README.md), and
[the CI pipeline](docs/ci.md) explains how a change selects its tests.

Add a browser flow for an authenticated journey, a tenant or permission
boundary, or a downstream integration. Never mock authentication,
authorization, tenant isolation or database constraints there.

## Checks before you push

| Change | Run |
| --- | --- |
| `clients/` | `npm run quality:check` in `clients/`; `make check` runs it in Docker and adds the RFC check |
| `server/` | `make -C server check` |
| `founder-hub/` | the checks in [founder-hub/AGENTS.md](founder-hub/AGENTS.md); CI's required `Founder Hub validation` runs the areas a change touches |
| `.github/workflows/` | the full suite — `dev/e2e-plan.mjs` escalates a CI change to it |
| A zod API contract | `npm run api:generate` in `clients/`, then commit the diff |
| `docs/rfcs/` | `python3 dev/verify-rfcs.py` |
| Journeys, tenancy, publishing | `make e2e`, `make tenant-isolation`, `./dev/social-gate` as they apply |
| Every pull request | `npm run devx:video-evidence -- validate ...` and the [pr-video-evidence skill](.agents/skills/pr-video-evidence/SKILL.md) |

CI runs all of these. Do not loosen a lint rule, `--max-warnings=0`, the
format scope, a CI step or a boundary test's exemption list to pass a check.

## Mandatory implementation review

For implementation, bug fixes, and refactors, follow this sequence:

Understand scope → implement → verify → independent review → fix confirmed
blockers → verify again → narrated video evidence → report.

Use the repository's existing feature-flow skill when available. The rules
below also apply when that skill is not installed.

### Before implementation

- Read the affected code and trace callers, contracts, and failure paths.
- Define verifiable success criteria.
- Use the smallest complete solution and preserve unrelated work.
- For complex multi-stage work, use `workflow-orchestrator` when it helps
  establish ownership, dependencies, and verification gates. The parent
  agent remains responsible for execution.

### Verification

Run the repository-specific checks appropriate to the change, including
focused tests, type checks, lint, and integration checks where needed.
Run Gauntlet if the repository requires it.

Report failed or unavailable checks accurately. Do not treat them as passing.

### Post-implementation review

After required verification passes, the parent agent must explicitly
delegate independent review before declaring implementation complete.

Reviewer sub-agents are authorized for this phase without another
permission request, subject to higher-priority instructions.

Use separate `reviewer` instances with these focused perspectives:

- structure: correctness, security, contracts, and module boundaries.
- perf: performance, resource use, and expensive execution paths.
- chaos: invalid inputs, failure modes, cleanup, and resilience.
- qa: test coverage, assertion quality, and missing cases.
- lean: unnecessary abstractions, dependencies, and speculative code.

Add up to two relevant stack specialists when the change warrants them.
Run reviews in parallel within available agent limits.

Give each reviewer:

- The task objective and intended behavior.
- The same change summary and review scope.
- The task-owned diff and paths of untracked files.
- Relevant verification results.
- Its assigned review perspective.

Reviewers must not edit files. Each finding must include severity,
file/line evidence, a concrete failing condition, and the smallest
recommended correction. Unsupported concerns must be identified as
hypotheses. "No findings" is a valid result.

### Resolve and report

The parent agent must:

- Verify significant findings and consolidate duplicates.
- Fix confirmed blocking findings.
- Rerun affected checks after fixes.
- Report should-fix items and nits without expanding scope unless authorized.
- State which reviewers ran, what was verified, and any remaining risks.
- Give a Ship or No-ship review verdict with a reason.

A Ship verdict does not authorize a commit, push, pull request, release,
publication, or deployment.

### Exceptions and limits

For documentation-only changes or a few lines without logic, the parent
agent may apply the review perspectives itself and disclose that exception.

If sub-agents are unavailable for a substantive change, apply the perspectives
sequentially only as preliminary self-checks, disclose the fallback (never
claim an independent review occurred), and keep the pull request in draft until
independent review completes.

A directly requested review may run independently of implementation.

These are agent execution instructions. Installing the agent definitions
does not itself create a watcher, automatic trigger, or CI enforcement.

## Mandatory narrated video evidence for pull requests

Every coding agent, across every implementation thread, branch, and model,
MUST automatically invoke the
[pr-video-evidence skill](.agents/skills/pr-video-evidence/SKILL.md) before
declaring implementation work complete or marking a pull request ready for
review. Do not wait for the reviewer to request a recording.

### Required sequence

1. Inspect the original task, acceptance criteria, implementation, blast
   radius, edge cases, and failure states.
2. Start the actual Shots application from the current branch in an isolated
   environment with seeded test data (`make up` / `make up-production`, or
   `dev/native-stack up && dev/native-stack login` in cloud sessions).
3. Execute all applicable automated checks (`npm run quality:check`,
   `make -C server check`, contract/e2e/tenant-isolation checks as applicable).
4. Complete the mandatory independent engineering review above (core
   `reviewer` perspectives, `ponytail-review` when available, and applicable
   domain specialists). Resolve all blocking findings (`P0`/`P1`, plus required
   `P2` items), rerun verification, and obtain independent re-review. Follow
   the exceptions and fallback rules in `Mandatory implementation review`
   above; review-only subagents must not recursively initiate this workflow.
5. After independent review and automated checks pass, generate a narrated,
   visually annotated video demonstrating the actual running implementation
   using `npm run devx:video-evidence` (in `clients/`) or
   `make video-evidence` (`dev/pr-video-evidence/cli.mjs`).
6. Inspect the rendered recording with `ffprobe`, `volumedetect`, and
   per-beat keyframes for correctness, completeness, readability, audio
   synchronization, and absence of credentials or sensitive data.
7. Deliver the playable MP4 attachment/artifact, consolidated engineering
   review report, and verification results in the review thread, and **always
   embed the playable video directly in the pull request description** on its
   own standalone paragraph (via `node dev/pr-video-evidence/cli.mjs publish-pr
   <manifest.json> --pr <number>` / `gh pr edit <pr> --attach <mp4>` and
   `render-markdown`), so GitHub renders an inline `<video>` player. Never leave
   a PR ready for review with an unembedded video or a text-only link.
8. Mark the pull request ready for review only after all applicable
   verification requirements pass (including inline embedded video validation).
   Keep incomplete PRs in draft. Never merge without explicit human
   authorization.

### Video, narration, and evidence rules

- **Real application only:** record the actual running app via Playwright
  (`1920 x 1080` @ `30 fps`, MP4 with H.264 `yuv420p` video and AAC audio,
  typically 30–120s per clip, no music, promotional copy, or decorative
  transitions). Never substitute mockups or simulated UIs.
- **Visual annotations & human-sounding narration:** include natural,
  human-sounding neural spoken narration (Kokoro-82M ONNX via
  `dev/pr-video-evidence/tts.py` at natural `0.98` cadence with two-pass linear
  loudness mastering, or approved neural cloud TTS such as OpenAI
  `gpt-4o-mini-tts`; robotic formant synthesizers like `espeak-ng` are
  disallowed for deliverable PR recordings and rejected by `schema.mjs`).
  Write conversational senior-engineer prose for the ear (short sentences,
  natural phrasing, never reading raw paths or spelling out `SHA`/`URL`
  awkwardly). Pair narration with visible cursor movement, click indicators,
  element bounding boxes/highlights, restrained zoom where needed, legible
  burned-in captions, real interactions, relevant error states, and verified
  acceptance criteria. Describe only observed, verified outcomes.
- **Backend and non-UI changes:** demonstrate observable behavior via terminal
  recordings, API requests/responses, database assertions, dashboards, or test
  execution (`EvidenceRecorder.renderTerminalView`). For genuinely
  non-demonstrable changes (e.g., prose-only docs), explicitly document why
  video evidence is not applicable (`status: "not_applicable"`) and provide
  equivalent verification artifacts. Never silently skip verification.
- **Evidence integrity:** bind every recording to the repository, branch,
  exact 40-character `commitSha`, PR number (once assigned), capture
  timestamp, application routes/targets, test environment, acceptance
  criteria, and assertion results. Preserve raw footage, transcript, captions,
  manifest, and Playwright trace under `.local/pr-evidence/` (gitignored).
  Never commit binary recordings to git and never expose credentials, tokens,
  financial data, or customer data.
- **Review feedback loop:** when a reviewer annotates video frames or submits
  PR review comments, inspect every marked frame and comment, convert feedback
  into acceptance criteria, implement corrections, rerun independent review
  and automated checks, generate a fresh narrated video against the new
  commit SHA, attach it to the same thread, update the PR evidence summary,
  and explicitly state which comments are addressed and which remain
  outstanding. Never reuse an earlier commit's recording for updated code.
- **Failure handling:** if the recording or verification pipeline fails,
  report the exact blocker and leave the pull request as a draft. Never
  fabricate evidence or bypass quality gates.

## Handoff

For implementation work, end with a short report sized to the change:

- **Reused:** the existing code or pattern you used or extended.
- **New:** code added beside a similar candidate, and why the candidate did
  not fit.
- **Affected:** shared code and the consumers your change reaches.
- **Checks:** what ran and the result; any failure, and any check you could
  not run with the reason.
- **Evidence:** playable narrated video attachment/link, exact commit SHA,
  and consolidated independent review verdict.

## Branch and release flow

- Start work branches from `develop` and target `develop` in every work PR,
  including fixes, dependencies, upstream sync and release preparation.
- `main` is the production release branch. Only a PR from this repository's
  `develop` branch may target `main`, and only as an intentional release.
- Merge release PRs with a merge commit; do not squash or rebase `develop`
  into `main`. Preserve both long-lived branches after merging.
- Prepare version/changelog changes through Release Please PRs into `develop`.
  Production deploys and published releases remain tied to `main`. Shots
  (`v<version>`) and Founder Hub (`founder-hub-v<version>`) are versioned
  separately from the commits under their paths; one promotion publishes
  whichever has a prepared version.
- See [branching and releases](docs/branching-and-releases.md) for checks,
  repository rules and the release procedure.

### Chrome Web Store release (Shots Capture & Clipper)

- **Publisher:** `PlaybookMedia LLC` (`fe8385bb-8f4d-4e9d-b427-505ca91265bb`), verified contact email `yoanyomba@solomon-ai.co`, Organization trader verification submitted via `PLAYBOOK INTERACTIVE MEDIA LLC`.
- **Chrome Web Store Item:** Shots Capture & Clipper — Item ID `khiigfbpdhligijbdilacjielpgjamod` ([Developer Console](https://chrome.google.com/webstore/devconsole/fe8385bb-8f4d-4e9d-b427-505ca91265bb/khiigfbpdhligijbdilacjielpgjamod/edit) · [Store URL once approved](https://chromewebstore.google.com/detail/khiigfbpdhligijbdilacjielpgjamod)).
- **Keyless OIDC CI/CD:** `.github/workflows/publish-chrome-extension.yml` + `clients/integrations/browser-clipper/scripts/publish-cws.ts` authenticating via `sa-chrome-webstore@shots-founder-hub-prod.iam.gserviceaccount.com` in the `main`-only `chrome-web-store` GitHub environment (zero static keys or OAuth tokens).
- **Future releases:** Bump `"version"` in `clients/integrations/browser-clipper/package.json` and merge to `main` — CI will automatically build, verify, upload, and submit the new version to the Chrome Web Store (and cleanly skip unchanged versions).

## Keep upstream merges cheap

1. Put new platform code in new directories and new files. Edit upstream
   editor files only when the change belongs upstream too.
2. Do not reformat or restyle upstream files.
3. Keep platform namespaces separate: new Ent models, new routes, and new
   env vars get platform names, not editor names.
4. The web never touches the database, and API routes declare zod
   contracts. [clients/apps/web/AGENTS.md](clients/apps/web/AGENTS.md) has
   the rules and the tests that enforce them.

## Upstream sync

`.github/workflows/sync-upstream.yml` merges upstream main into the
`upstream` branch every night and opens a PR against develop. Upstream keeps
the web app at its repository root; the fork keeps it in `clients/apps/web/`.
Git's rename detection maps most upstream paths onto the moved files. Do not
lower its threshold: below 30% it pairs deleted fork pages with unrelated ones.

Resolve conflicts by class:

1. Platform code, tenancy, campaign domain, infra: the fork wins.
2. Editor internals the fork never modified: upstream wins.
3. An upstream file that lands at its old root path (`app/`, `components/`,
   `lib/`, `tests/`, ...) was missed by rename detection. Port the change into
   the same path under `clients/apps/web/` (upstream's `tests/` is
   `clients/apps/web/test/`; upstream's `app/[locale]/page.tsx` is
   `clients/apps/web/app/[locale]/(editors)/editor/page.tsx`, the route group the
   screenshot editor shares with Store screenshots), then `git rm` the root copy.
4. `bun.lock` is deleted in the fork (npm is the only package manager). When
   upstream changes it, resolve the modify/delete conflict with
   `git rm bun.lock`.
5. The root `package.json` only carries the release version for Release
   Please, so upstream's changes to its own root `package.json` conflict
   there. Keep the fork's root file and port upstream's dependency changes
   into `clients/apps/web/package.json`. `clients/package.json` and
   `clients/package-lock.json` are fork-owned: keep the `workspaces` entry,
   then regenerate the lockfile with `npm install` in `clients/`.
6. Run the repo checks before you push the merge.

## Mandatory Golden Path Protection and Regression Verification

Every code change must preserve the repository's golden user paths, business
invariants, architectural ADRs, and verification infrastructure. Executable
verification takes precedence over prose assumptions.

### Canonical sources of truth

| Concern | Canonical location |
| --- | --- |
| Golden path registry | [`verification/golden-paths.json`](verification/golden-paths.json) |
| Business invariant registry | [`verification/invariants.json`](verification/invariants.json) |
| Formal specifications & defective controls | [`verification/specs/`](verification/specs/) and [`verification/spec-map.json`](verification/spec-map.json) |
| Production & audit incident regressions | [`verification/incident-regressions.json`](verification/incident-regressions.json) |
| Core architectural ADRs | [`docs/adr/README.md`](docs/adr/README.md) (`docs/adr/0001-*.md`..`0013-*.md`) |
| Change-impact analysis engine | [`verification/change-impact.mjs`](verification/change-impact.mjs) |
| Registry & architectural enforcement | [`verification/validate-registry.mjs`](verification/validate-registry.mjs), [`verification/enforce-architecture.mjs`](verification/enforce-architecture.mjs) |
| Verification & `AGENTS.md` integrity guard | [`verification/verify-integrity.mjs`](verification/verify-integrity.mjs) |
| Mutation testing engine & baselines | [`verification/mutation/run-mutations.mjs`](verification/mutation/run-mutations.mjs), [`verification/mutation/baseline.json`](verification/mutation/baseline.json) |
| Engineering quality dashboard | [`verification/generate-dashboard.mjs`](verification/generate-dashboard.mjs), [`docs/audits/quality-dashboard.md`](docs/audits/quality-dashboard.md) |

### Mandatory pre-implementation workflow

Before modifying application code, every coding agent MUST:

1. Read this `AGENTS.md` and applicable directory-specific `AGENTS.md` files.
2. Consult `verification/golden-paths.json` to identify all directly and
   transitively affected golden paths (`node verification/change-impact.mjs --files <paths>`).
3. Read the applicable ADRs in `docs/adr/README.md`.
4. Identify the business invariants in `verification/invariants.json` that must
   continue to hold even if the browser UI is bypassed.
5. Inspect linked formal specifications (`verification/spec-map.json`) and
   existing regression tests (`verification/incident-regressions.json`).
6. Determine the verification tier and required checks (Tier 0–5) that apply.
7. Identify whether the change modifies an existing golden path or introduces
   a new critical path that must be registered.

### Mandatory implementation requirements

During implementation, every coding agent MUST:

- Preserve all registered business invariants at the strongest layer (domain,
  database constraint, transactional boundary).
- Use the single canonical owner (ADR-0001) instead of duplicating logic
  (SSRF checks, role enums, transition maps, webhook HMAC, billing math).
- Maintain explicit architectural boundaries (ADR-0002).
- Update formal specifications (`verification/specs/*.tla`, `verification/formal/models.mjs`,
  `verification/spec-map.json`) and conformance tests whenever state-machine
  behavior intentionally changes (ADR-0005).
- Follow the 9-step incident regression loop (ADR-0010) for every confirmed
  defect: reproduce, root-cause, failing test first, fix, verify, audit sibling
  modules, extend class verification, and register in
  `verification/incident-regressions.json`.
- Add positive, negative, boundary, adversarial, and concurrency tests as
  appropriate.
- Register every newly introduced critical path or route in
  `verification/golden-paths.json` (ADR-0013).
- Investigate and fix the root cause of every verification failure; never
  weaken a guarantee to make a failing implementation pass.

### Mandatory post-implementation workflow

Before declaring any task complete, every coding agent MUST:

1. Run change-impact analysis:
   `node verification/change-impact.mjs --base origin/develop`
2. Run Tier 0 golden path protection checks:
   `make verify-golden-paths` (runs `validate-registry.mjs`,
   `enforce-architecture.mjs`, `formal/model-checker.mjs`,
   `verify-integrity.mjs`, and `node --test verification/test/*.test.mjs`).
3. Run all impacted verification suites (`./dev/guardrails fast`,
   `make -C server check`, `make check-queries`, `make verify-mutations`,
   `make e2e` / `make tenant-isolation` / `./dev/social-gate` as impacted).
4. Inspect the final diff to verify no unintended changes and confirm zero
   verification mechanisms were weakened.
5. Include concrete execution evidence (commands run, pass/fail counts, exact
   commit SHA or working-tree state) and explicitly disclose any tests or
   guarantees that could not be executed in the current environment.

Work is **not complete** merely because code compiles or a narrow subset of
unit tests passes.

### Prohibited agent behavior

Agents MUST NEVER:

- Skip required verification or claim verification passed without execution evidence.
- Delete or skip failing tests (`.skip`, `.todo`, `.only`, `t.Skip`), remove
  assertions, or replace meaningful tests with superficial HTTP-200/render checks.
- Modify snapshots solely to suppress failures or lower coverage, mutation
  (`verification/mutation/baseline.json`), query, or bundle budgets without
  explicit authorization.
- Add unjustified `eslint-disable`, `@ts-ignore`, `@ts-nocheck`, `//nolint`, or
  bypass flags in protected paths.
- Remove golden paths, invariants, or regression records from `verification/*.json`.
- Alter verification scripts or `.github/workflows/ci.yml` to exclude affected tests.
- Remove, shorten, rewrite, or weaken pre-existing `AGENTS.md` instructions or
  this mandatory verification section.

### Protected verification files

The following paths are protected by `verification/verify-integrity.mjs`,
`clients/apps/web/test/ci-gates.test.ts`, and `.github/CODEOWNERS`:

- `verification/**` (registries, formal specs, model checker, impact engine,
  mutation runner & baselines, architectural enforcement, integrity guard, self-tests)
- `docs/adr/**` and `AGENTS.md`
- `.github/workflows/ci.yml`, `.github/workflows/nightly.yml`, `.github/CODEOWNERS`,
  `.github/rulesets/**`
- `dev/guardrails`, `dev/e2e-plan.mjs`, `dev/secret-scan.mjs`, `clients/eslint.config.mjs`
- Core boundary, guardrail, conformance, adversarial security, and migration
  tests across `clients/apps/web/test/` and `server/`

Legitimate changes to protected verification files require an explicit,
independently reviewed PR explaining why the verification policy is changing.
