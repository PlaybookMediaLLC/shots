# Shots AI Capabilities Audit Report

- **Date:** 2026-12-14
- **Repository / Worktree:** `PlaybookMediaLLC/shots` (`audit/ai-capabilities`, branched from `origin/develop` @ `c158e41e94`)
- **Scope:** Core Shots only (`server/`, `clients/`, `verification/`, `docs/`, `infra/`, `dev/`). `founder-hub/` is explicitly out of scope for this report and deferred to a separate track.
- **Mode:** Read-only code, config, verification, Go unit test, and live OpenRouter public catalog audit (no production code modified).

---

## 1. Executive Summary & Scorecard

Core Shots has a broad, ambitious AI surface spanning Next.js (`ai@7`, `@openrouter/ai-sdk-provider`, OpenUI, PlateJS AI, browser-local ONNX/MediaPipe/Tesseract) and Go (`server/internal/platformai`, Temporal onboarding/release-automation/capture workflows, voice command/draft AI, 46-tool MCP server). Several foundational security controls are **verified solid** — notably `INV-06` human-only approval enforcement, MCP OAuth S256 PKCE single-use code exchange with replay revocation, registered-capture SSRF checks, and atomic FIFO credit grant draws.

However, this audit identified **13 P0 critical defects** (including active live outages, ~2× customer double-billing on every streaming AI request, free streaming aborts, GDPR/credential retention leaks on workspace deletion, Go prod security guards failing open because `NODE_ENV=production` is unset, systemic AI kill-switch bypasses, direct prompt injection into the `system` prompt, unmetered spend vectors, and broken Free-plan AI flows) plus **17 P1 high-severity** and **7 P2 medium-severity** findings.

| Workstream | Rating | P0 | P1 | P2 | Headline Risk |
| --- | --- | ---: | ---: | ---: | --- |
| **WS1: Security, Auth, Kill Switch, Prompt Injection, MCP & GDPR** | **CRITICAL** | 5 | 5 | 2 | 17+ tables (incl. `assistant_thread` & encrypted `platform_capture_secret`) survive workspace deletion forever; 6 AI/MCP surfaces bypass `aiAgentEnabled` & `workspaceAIEnabled` fails open; client `selection`/`page.facts` injected into `system` prompt. |
| **WS2: Metering, Rate Limits, Quotas & Cost Abuse** | **CRITICAL** | 5 | 6 | 3 | Every streaming web LLM call is **double-billed (≥2×)**; mid-stream abort yields **0-credit** generations; Thesys Autofix & Go Voice Commands are **100% unmetered**; 8 endpoints have **no rate limit**; N× concurrent credit overrun. |
| **WS3: Live Models, Durability & Structured Output** | **CRITICAL** | 2 | 3 | 1 | **`google/gemini-2.5-flash` (default transcription model) has 0 endpoints on OpenRouter (live outage)**; multi-minute Launch/Conversation loops run in ephemeral Next.js `after()` (20m tool inside 300s limit + 20m crash lockout); `deep` role mapped to Haiku. |
| **WS4: Grounding, Brand Policy, OpenUI & Browser ML** | **HIGH** | 0 | 4 | 1 | Case-sensitive bypass in `]]>openui:` protocol stripping (`]]>OpenUI:`); injection-flagged sources stay citable in TS Launch Spec; `aiInstructions` ignored on 17/19 surfaces; PEM keys never match OCR in client redaction. |
| **WS5: Privacy, ZDR, BYOK & Subprocessors** | **CRITICAL** | 2 | 2 | 0 | Go prod containers never set `NODE_ENV=production` (failing open on `OPENROUTER_BASE_URL` & download allowlists); Thesys Autofix sends prompts with zero ZDR & ignores BYOK in `openui/email.ts`; `zdr: true` never sent despite UI claiming ZDR; BYOK ignored by 20+ call sites. |
| **WS6: Architecture, Duplication & Plan-Gating** | **HIGH** | 1 | 2 | 1 | `workspace:use` vs `workspace:paid` split breaks Free-plan `conversation.send` mid-mutation (orphaned DB rows) & Free onboarding AI; 3 overlapping Write AI surfaces; live uncalled `campaign.generate`; dead RunPod clipping code. |
| **WS7: Observability, Secret Scanning & Infra** | **HIGH** | 0 | 3 | 1 | `logging.ts` omits `wrapStream` (all streaming calls unlogged); `dev/secret-scan.mjs` & `capture/pii/scanner.go` miss `sk-or-v1-`, `ss_`, `AIza`; Helm/DO omit critical AI env vars; `OPENAI_APP_CHALLANGE` typo. |
| **WS8: Verification & Docs Drift** | **HIGH** | 0 | 1 | 1 | 0/14 Golden Paths, 0/16 Invariants, 0/11 mutation targets cover product AI, BYOK, OpenUI, or `platformai`; 8 skills & infra scripts cite stale pre-renumbering RFC IDs. |

*(Note: Several cross-cutting P0/P1 findings span two workstreams and are deduplicated into **34 canonical findings (`AI-01`–`AI-34`)** below.)*

---

## 2. Live OpenRouter Model & ZDR Verification (Read-Only)

Queried `https://openrouter.ai/api/v1/models`, `/api/v1/models/<slug>/endpoints`, and `/api/v1/endpoints/zdr` on 2026-12-14 (read-only, 469 models / 1,068 ZDR endpoints returned):

| Hardcoded Slug | Where Used | Live on OpenRouter? | Live Endpoints | ZDR Endpoints (`zdr: true`) | Live Pricing (In / Out per MTok) | `pricing.ts` Fallback | Audit Status |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `anthropic/claude-haiku-5.5` | `catalog.ts` (`fast`/`deep`/`nano`), `tiers.ts` (`fast`), `platformai.go` (`Fast`/`Deep`/`Nano`) | **FOUND** | 5 (Google, AWS, Azure, Anthropic, Bedrock) | Google, Amazon Bedrock | `$0.10 / $0.50` (base) | `$0.50 / $2.50` (>100k conservative) | **VALID** (but wrong model for `deep` role — see `AI-14`) |
| `anthropic/claude-sonnet-5.5` | `catalog.ts` (`drafting`), `tiers.ts` (`balanced`), `platformai.go` (`Drafting`) | **FOUND** | 5 (Google, Bedrock, Azure, AWS, Anthropic) | Google, Amazon Bedrock | `$2.00 / $10.00` | `$2.00 / $10.00` | **VALID** |
| `anthropic/claude-opus-5.5` | `tiers.ts` (`deep`, BYOK), `pricing.ts` (`UNLISTED_MODEL_PRICE`) | **FOUND** | 6 (Bedrock, Azure, Google, AWS, Anthropic) | Amazon Bedrock, Google | `$4.00 / $20.00` | `$4.00 / $20.00` | **VALID** |
| **`google/gemini-2.5-flash`** | `catalog.ts:36` (`transcription`: `/api/v1/content-drafts/transcribe` & `/api/v1/video/transcribe`) | **MISSING (0 endpoints)** | **0** | **NONE** | N/A (retired/removed) | `$0.30 / $2.50` (and 3.3× underpriced for audio!) | **P0 LIVE OUTAGE (`AI-01`)** |
| `google/gemini-2.5-flash-image` | `images/background.ts:25` (`background`, `grid-slot`, `video-thumbnail`) | **FOUND** | 1 (Google) | Google | `$0.30 / $2.50` (text/image) | Static `$0.04` fallback | **VALID** (single-provider SPOF; `google/gemini-3.1-flash-image` also live with ZDR) |

**Recommended drop-in replacements for `transcription` (verified live audio input + ZDR on OpenRouter):**
- `google/gemini-3.1-flash-lite` (`$0.25 / $1.50` per MTok, `in=['text','image','video','file','audio']`, 6 live endpoints, 3 ZDR Google endpoints) — closest cost/latency replacement.
- `google/gemini-3.6-flash` (`$0.75 / $3.75` per MTok, `in=['text','image','video','file','audio']`, 6 live endpoints, 3 ZDR Google endpoints) — higher-accuracy option.
- *(Note: `google/gemini-2.5-flash-lite` is live with audio input, but has **0 ZDR endpoints**, so avoid it if ZDR is enforced.)*

---

## 3. Baseline Test & Verification Results

Executed inside `/Users/dyomba/go/src/github.com/PlaybookMediaLLC/shots-ai-audit`:

| Check | Command | Result | Notes |
| --- | --- | --- | --- |
| Go AI / MCP / Capture / Quota packages | `go test -count=1 ./internal/platformai/... ./internal/onboarding/... ./internal/enrichment/... ./internal/capture/{pii,quality,navigation,browser}/... ./internal/agentclients/... ./internal/mcp/... ./internal/quota/...` | **PASS** (9/9 with tests; `capture/navigation` has `[no test files]`) | `capture/browser` took 148s; all others <7s |
| Go Temporal & `product` AI unit tests | `go test -short -count=1 ./internal/temporal{onboarding,releaseautomation,capture}/...` & `-run 'Test.*(Voice\|Quota\|Agent\|Capture\|ReleaseAutomation\|Writing\|AI\|OpenRouter\|Prompt)' ./internal/product/...` | **PASS** (4/4 packages) | 33s total |
| Tier-0 Verification Registry | `node verification/validate-registry.mjs` | **PASS** | 14 golden paths, 16 invariants, 4 formal specs, 15 regressions, 194 protected files |
| Tier-0 SMT Policy Proof | `python3 verification/smt/verify-policies.py` | **PASS** (5 checks, 0 violations) | Passes only because 52 tenant tables are grandfathered in `KNOWN_LEGACY_UNPURGED_TABLES` (`AI-06`) |
| Tier-0 Verification Integrity | `node verification/verify-integrity.mjs` | **PASS** (103 protected test files) | 0 violations |
| Web (`clients/`) Vitest / Playwright suites | — | **SKIPPED (disclosed)** | Fresh worktree does not have `clients/node_modules` installed; all web findings were verified directly via source code inspection. |

---

## 4. Deduplicated Findings Register

### P0 — Critical Findings (Immediate Remediation Required)

#### `AI-01` [P0 · WS3] Hardcoded `transcription` model `google/gemini-2.5-flash` is missing from OpenRouter (Active Live Outage)
- **Evidence:** `clients/apps/web/lib/ai/models/catalog.ts:36`, `clients/apps/web/lib/write/transcribe.ts:14`, `clients/apps/web/lib/video-studio/ai-server.ts:48`, `clients/apps/web/lib/ai/metering/pricing.ts:32`.
- **Failure:** Live read-only check of OpenRouter `/api/v1/models` and `/api/v1/models/google/gemini-2.5-flash/endpoints` confirms `google/gemini-2.5-flash` is **missing with 0 endpoints**. Unless `PLATFORM_AI_MODEL_TRANSCRIPTION` is manually overridden in production, both `POST /api/v1/content-drafts/transcribe` (Write Composer & Unified Assistant mic recording) and `POST /api/v1/video/transcribe` (Video Studio) fail hard on every call. Additionally, `pricing.ts:32` lists text-input pricing (`$0.30/M`) rather than audio-input pricing (~3.3× underpricing fallback).
- **Remediation:** Update `DEFAULT_MODEL_IDS.transcription` to `google/gemini-3.1-flash-lite` (or `google/gemini-3.6-flash`), update `MODEL_PRICES` with accurate audio-aware rates, and add a CI/ops smoke script verifying all default slugs exist on OpenRouter with ZDR endpoints.

#### `AI-02` [P0 · WS2] Every non-BYOK streaming LLM call in Web is double-billed (≥2× credit overcharge)
- **Evidence:** `clients/apps/web/lib/ai/models/middleware/meter.ts:39-50`, `clients/apps/web/lib/ai/models/middleware/usage-stream.ts:61-84, 101-116` (contrast with `usage.ts:106-111`), `clients/apps/web/test/ai-credit-metering.test.ts:117-154` (never tests `wrapStream`).
- **Mechanics:** When a stream emits `{ type: 'finish', usage, providerMetadata }`, `reportPart` (`usage-stream.ts:73-80`) caches `state.latestUsage` and calls `state.report(...)` → `meter.ts:46` calls `record(callCostUsd(priceId, usage, providerMetadata))`. On the very next `pull()`, `reader.read()` returns `{ done: true }` → `closeStream` (`usage-stream.ts:65`) **unconditionally calls `state.report({ outcome: 'error', usage: state.latestUsage })` a second time**! Unlike `createUsageMiddleware` (which uses `createTerminalReporter` with `let reported = false`), `createMeterMiddleware` has **no one-shot guard**. The second call sees `terminal.usage !== undefined` and `providerMetadata === undefined`, charging full list price (`tokenCostUsd`) on top of the initial OpenRouter `reportedCostUsd` charge!
- **Impact:** Every non-BYOK streaming request on `POST /api/ai/assistant`, `POST /api/ai/openui/email`, and `POST /api/ai/document` overcharges customers by ≥2× (more when cache discounts lowered the first charge).
- **Remediation:** Add a `let recorded = false` one-shot guard in `createMeterMiddleware.wrapStream` (and enforce single-terminal-report semantics inside `tapStreamUsage`), plus unit tests for `wrapStream` finish + EOF, error, and cancel.

#### `AI-03` [P0 · WS2] Client mid-stream disconnect/abort yields 100% free streaming generations
- **Evidence:** `clients/apps/web/lib/ai/models/middleware/meter.ts:44-47`, `clients/apps/web/lib/ai/models/middleware/usage-stream.ts:118-129`, `clients/apps/web/lib/api/stream-lines.ts:12-34, 59-85`.
- **Exploit:** Providers only emit `usage` and `providerMetadata.openrouter.usage.cost` in the final `finish` chunk. If a client aborts `POST /api/ai/assistant` or `POST /api/ai/openui/email` after receiving 95% of tokens, `cancelStream`/`reportReadError` fires with `usage === undefined && providerMetadata === undefined`. `meter.ts:45` returns early and `withAiCredits` settles `carryUsd = 0` → **0 credits charged**.
- **Remediation:** Track streamed output text characters + estimated prompt floor inside `createMeterMiddleware.wrapStream` and record a conservative fallback cost when a stream terminates via `cancel`/`abort`/`error` without provider `usage`. Also propagate an `AbortController` from `streamLines.cancel()` into `run(send)`.

#### `AI-04` [P0 · WS2/WS5] OpenUI / Thesys Autofix is completely unmetered (3× amplification), sends customer prompts with NO ZDR/no-training control, and ignores BYOK in `openui/email.ts`
- **Evidence:** `clients/apps/web/lib/openui/gateway.ts:33, 164-234, 240-335`, `clients/apps/web/lib/ai/assistant/turn.ts:337-344`, `clients/apps/web/lib/ai/openui/email.ts:104-112`, `docs/legal/drafts/subprocessors.md`.
- **Mechanics:**
  1. `validateAndMaybeRepairOpenUiReply` runs up to `MAX_AUTOFIX_ATTEMPTS_PER_REPLY = 3` calls to `https://api.thesys.dev/v1/autofix/chat/completions` (`model: 'openui/autofix'`) without calling `aiCreditMeter.admit()` or charging credits (`openui/email.ts:104` executes outside `withAiCredits`). At `120 req/min`, a single workspace can trigger up to 360 unmetered platform-paid Thesys LLM calls/min.
  2. Request payload (`gateway.ts:206-214`) sends up to 2,000 chars of raw `userPrompt` (customer release briefs/CTAs) + generated OpenUI program with **zero ZDR or no-training headers**, and **Thesys is absent from both `subprocessors.md` and live `privacy-policy/page.tsx`**.
  3. `openui/email.ts:104-112` omits `allowExternalAutofix: !byokApiKey` (defaulting to `true`), exfiltrating BYOK workspace prompts to Thesys.
- **Remediation:** Meter `callOpenUiAutofix` inside `withAiCredits`, cap attempts at `1`, pass `allowExternalAutofix: !hasByokKey` in `openui/email.ts`, strip `userPrompt` (send schema + broken OpenUI block only) or require explicit tenant opt-in + ZDR DPA with Thesys, and add Thesys to subprocessor disclosures.

#### `AI-05` [P0 · WS1/WS2] Go Voice Command parser is 100% unmetered AND its 30/hr rate limit is trivially bypassed via single-note edits
- **Evidence:** `server/internal/product/voice_commands.go:274-278, 348-358, 404-423, 759-782`.
- **Exploit:** `callVoiceParser` calls `c.automationModel.Structured(..., RoleNano, MaxTokens: 1000)` and **discards `Usage` (`_, err := ...` on line 420)** — zero AI credit deduction. Worse, its 30/hr cap counts distinct `VoiceCommand` rows (`recent == 1` for a single note, acknowledged in the comment on line 348), and adding a new transcript revision to the same note resets `Attempts` to `0` (`line 274-278`). One user can edit one note repeatedly to trigger unbounded `RoleNano` LLM calls (plus up to 5 sweeper retries per edit) at pure platform cost.
- **Remediation:** Enforce `requireCredits` + `chargeAutomationCredits` using returned `Usage`, check `AIAgentEnabled`, and replace the row-count shortcut with a fail-closed Redis counter `voice-command-parse:{org}:{user}`.

#### `AI-06` [P0 · WS1/WS5/WS8] 17+ tenant tables — including AI chat histories (`assistant_thread`) and encrypted capture secrets (`platform_capture_secret`) — survive workspace deletion forever
- **Evidence:** `server/internal/maintenance/workspaces.go:149-181`, `verification/smt/verify-policies.py:34-72, 215-267`, `server/platformmigrations/sql/{20261126090000_assistant_thread.sql,20261105100000_authenticated_capture.sql,20261125100000_capture_email_auth.sql,20261203120000_*.sql}`.
- **Mechanics:** `workspaces.go:181` intentionally retains `organization` as an anonymized tombstone (`UPDATE organization SET name='Deleted workspace ...'`), so PostgreSQL `ON DELETE CASCADE` on `organizationId` **never fires**. `verify-policies.py` masks this via a 52-table `KNOWN_LEGACY_UNPURGED_TABLES` list and false entries in `PURGE_EXEMPT_TABLES` (`project`, `store_screenshot_project`). Verified permanently leaked tables include:
  - **AI chat history:** `assistant_thread` (full unredacted JSONB transcripts)
  - **Customer credentials & capture AI data:** `platform_app_connection` (FK to `source_app` is `ON DELETE SET NULL`), leaving `platform_capture_secret` (encrypted staging passwords/TOTP seeds/admin tokens), `platform_environment_profile` (encrypted `accessHeadersCiphertext`), `capture_email_auth_config`, `capture_auth_recipe_version`, `capture_auth_attempt`, `capture_inbound_receipt`, `capture_quality_report` (AI vision rubrics & PII findings), `private_runner_node`, `feature_flag_source` (encrypted webhook secrets), `integration_connection`
  - **Audience/editor/OAuth data:** `engagement_opportunity`, `engagement_topic` (when `socialSetId IS NULL`), `social_inbox_reply`, `swipe_item`, `short_link`, `attribution_event`, `platform_draft_import`, `platform_auto_dm_*`, `project`, `project_version`, `store_screenshot_project`, `platform_creative_set*`, `share_link`, and Better Auth `oauth*` tables.
  - *(Note: `voice_note`, `voice_transcript_revision`, `voice_audio_run`, `voice_command`, `voice_settings`, `voice_member_settings` ARE intentionally deferred-purged by `server/internal/product/voice_sweep.go:60-106`, though misclassified in `verify-policies.py`.)*
- **Remediation:** Add explicit child-before-parent `DELETE FROM "<table>" WHERE "organizationId"=$1` statements in `workspaces.go`, drain `KNOWN_LEGACY_UNPURGED_TABLES` and fix `PURGE_EXEMPT_TABLES` in `verify-policies.py`, and add a real-DB purge integration test asserting 0 remaining rows across all tenant tables.

#### `AI-07` [P0 · WS1] Workspace AI kill switch (`aiAgentEnabled`) is bypassed across 6 AI/MCP surfaces AND `workspaceAIEnabled()` fails OPEN on DB errors
- **Evidence:**
  - **Fail-open bug:** `server/internal/product/social_sets.go:509-515`: `return err != nil || settings.AiAgentEnabled` — any DB error/timeout flips AI ON.
  - **6 completely unguarded AI/agent surfaces:**
    1. **Go MCP Server** (`server/internal/mcp/mcp.go:283-319`, `tools.go:303-312`) — disabling AI in workspace settings does not pause connected Claude/ChatGPT/Cursor OAuth agents.
    2. **Go Release Automation AI** (`release_automation_relevance.go:100`, `release_automation_capture_plan.go:254`, `release_automation_generation.go:158`).
    3. **Go Capture Vision & Recipe AI** (`capture_navigation.go:85, 143, 292, 480, 560` — `captureNavigator`, `reserveExternalNavigation`, `verifyCaptureWithVision`, `ProposeCaptureRecipe`, `AutoCaptureFromPrompt`).
    4. **Go Voice AI** (`voice_commands.go:344`, `voice_drafts.go:94`).
    5. **Go Onboarding Exa Enrichment** (`temporalonboarding/activities.go:289-298` — runs paid Exa synthesis even when `aiAgentEnabled=false`).
    6. **Web `launch.revision.accept`** (`clients/apps/web/lib/trpc/routers/launch.ts:352-359` — invokes vision LLM `reviewRevisedRender` without checking `isAiEnabled`).
- **Remediation:** Fix `workspaceAIEnabled` to fail closed on non-`NotFound` errors, unify on a single canonical `AIAgentEnabled` check, and enforce it at every Go `platformai`/Exa/MCP entrypoint and in `launch.revision.accept`.

#### `AI-08` [P0 · WS5/WS7] Go production containers never set `NODE_ENV=production`, causing `OPENROUTER_BASE_URL` and E2E SSRF download-host overrides to fail open in prod
- **Evidence:** `server/internal/platformai/platformai.go:84`, `server/internal/capture/capture.go:203`, `server/internal/onboarding/fetch.go:73`, `server/Dockerfile:32`, `infra/digitalocean/consolidate-live-spec.py`.
- **Mechanics:** All three Go security guards disable test overrides ONLY when `os.Getenv("NODE_ENV") == "production"`. However, Go containers never set `NODE_ENV=production` in `server/Dockerfile` or `consolidate-live-spec.py`. If `OPENROUTER_BASE_URL` or `SCREENSHOT_E2E_ALLOWED_DOWNLOAD_HOSTS` is ever present in production env, Go honors it and redirects LLM prompts + `OPENROUTER_API_KEY` or bypasses SSRF download restrictions.
- **Remediation:** Switch all three Go guards to **fail closed** (require explicit opt-in `PLATFORM_E2E_HOOKS=1` + loopback/private-test validation matching web `testHooksAllowed()`), and explicitly set `NODE_ENV=production` / `APP_ENV=production` in `server/Dockerfile` and production specs.

#### `AI-09` [P0 · WS1] Client-supplied `selection` and `page.facts` are injected directly into the `system` prompt in Unified Assistant
- **Evidence:** `clients/apps/web/lib/ai/assistant/turn.ts:252, 263`, `clients/apps/web/lib/ai/prompts/editor-copilot.ts:42-46`, `clients/apps/web/lib/assistant/page-context.ts:64-76`.
- **Exploit:** `scopeInstructions(activeSelection)` interpolates raw client-supplied `selection` (up to 200 chars, zero escaping) directly into `systemParts`, and `describePage(body.page)` places up to 12×300-char client `facts` and `entities` into `systemParts` with no untrusted-data framing. A maliciously named shared canvas/draft element or tampered request injects instructions with system-prompt authority to steer server/client tool execution.
- **Remediation:** Move `describePage(page)` and `selection` out of `system` into a fenced `<page_context trust="untrusted">` user message with explicit non-instruction framing; strip control chars, newlines, and `<`/`>` from `selection`.

#### `AI-10` [P0 · WS2] Six Web AI endpoints (+2 Go capture AI endpoints) have ZERO rate limiting, paired with a concurrent N× credit-overrun race
- **Evidence:**
  - **No rate limit:** `POST /api/store-screenshots/copy` (`route.ts:14`), `POST /api/store-screenshots/translate` (`route.ts:13`), `POST /api/v1/video/transcribe` (`route.ts:10`), `POST /api/v1/video/translate-captions` (`route.ts:9`), `POST /api/v1/video/suggest-highlights` (`route.ts:9`), tRPC `codeProject.caption` (`code-project.ts:82`), plus `capture.proposeRecipe` / `capture.autoCapture` (`trpc/routers/capture.ts:224-237`, `httpapi/capture.go:190-216`), `CreateVoiceDraft` (`voice_drafts.go:94`), and `launch.revision.accept` (`launch.ts:352`).
  - **Concurrent overrun race:** `clients/apps/web/lib/ai/metering/meter.ts:41-43, 75, 99-102` checks `consume(tenant, 0)` once on entry, then trusts local `scope.remaining`. With 1 credit remaining, N parallel requests on any un-rate-limited route all admit and execute full generations before any debit settles.
- **Remediation:** Add `checkRateLimit` + `maxDuration` to all unthrottled endpoints, and add atomic up-front credit reservation (or enforce `QuotaJobsConcurrent` per-org concurrency caps).

#### `AI-11` [P0 · WS3] Multi-minute Launch & Conversation agent pipelines run in ephemeral Next.js `after()` (20-min tool inside 300s limit + 20-min crash lockout)
- **Evidence:** `clients/apps/web/lib/launch/runs.ts:70-86, 106-129`, `clients/apps/web/lib/launch/run-lease.ts:2-17`, `clients/apps/web/lib/ai/conversation/turn.ts:162, 300-365`, `clients/apps/web/lib/ai/conversation/tools.ts:211`, `clients/apps/web/app/api/trpc/[trpc]/route.ts:12`, `server/internal/product/launch.go:64-67, 1347-1369`.
- **Mechanics:**
  1. `startLaunchRun` (`spec`, `plan`, `produce`, `revision`) and `conversation.runTurn` (which includes a 20-minute `generateCampaign` tool) execute inside Next.js `after()` behind a `maxDuration = 300` tRPC route. Rolling deploys, pod recycles, or 5-minute timeouts kill runs mid-flight with no durable recovery.
  2. `keepRunAlive` starts its first heartbeat at `t = 30s` (`heartbeatAt` starts `NULL`). A crash in the first 30s triggers the 20-minute legacy stale fallback (`launchRunStaleAfter = 20m`), locking out retries on that `(campaignId, kind)` with `409` for 20 minutes.
  3. Zero maintenance sweepers exist for stuck `RUNNING` `LaunchRun` rows (so crashed `revision` and campaign-less `conversation` runs remain `RUNNING` forever), and `retryStep` (`conversation/turn.ts:300-365`) has no lock, no lease, no abort signal, and silently swallows errors.
- **Remediation:** Set `HeartbeatAt = now` on `LaunchRun` creation, add a maintenance reaper for stale `LaunchRun` rows, add wall-clock `AbortSignal.timeout` + lock/error handling to `retryStep`, and migrate multi-minute Launch/Campaign orchestration to Temporal workflows in `server/`.

#### `AI-12` [P0 · WS6] Plan-gating contradiction (`workspace:use` vs `workspace:paid`) breaks Free-plan AI mid-mutation & hides 50-credit sandbox
- **Evidence:** `server/internal/product/quota.go:35-37` (Free = 50 AI credits), `clients/apps/web/lib/agents/llms.ts:156` (advertises Free 50 credits), `server/internal/product/bootstrap.go:195` (`workspace:use`), `clients/apps/web/lib/trpc/routers/launch.ts:77-83` (`workspace:use` + hardcoded `aiAllowed(true, ...)`), vs **`server/internal/product/agent.go:41` (`workspace:paid`)**, `clients/apps/web/app/[locale]/publish/[draftId]/composer-data.ts:66` (`access.hasPaidPlan`), and `clients/apps/web/components/settings/WorkspaceAiModelsSettings.tsx:469-481` (`!summary.paid` hides credit gauge).
- **Runtime Breakages:**
  1. On Free, `trpc.conversation.send` (`conversation/turn.ts:140-154`) passes web `allowAiAction` (`workspace:use`), **persists the user's message to DB**, then calls Go `StartAgentRun` → `RequireAIAgent` (`workspace:paid`) → **403**, leaving an orphaned user message!
  2. `bootstrap.go:210,222-224` enables `onboarding:agent` on Free, yet Go `AIAgentEnabled` blocks AI drafting during Free onboarding.
  3. `composer-data.ts:66` hides Publish Composer AI UI on Free while `/api/ai/document` and `/api/v1/content-drafts/refine` accept Free calls; `WorkspaceAiModelsSettings.tsx:469` hides the 50-credit gauge and tells Free users they have no AI credits or assistants.
- **Remediation:** Standardize on ONE canonical gate (`workspace:use` if Free Starter includes 50 AI credits/mo) across `agent.go:41`, `composer-data.ts:66`, and `WorkspaceAiModelsSettings.tsx:469`; call `StartAgentRun` before persisting user messages in `conversation/turn.ts`.

#### `AI-13` [P0 · WS5/WS6] BYOK & `aiModelDefaults` are ignored by 20+ of 21 AI call sites, AND `zdr: true` is never sent despite UI promising Zero Data Retention
- **Evidence:** `clients/apps/web/lib/ai/assistant/turn.ts:170,229,317` (only BYOK caller), 15 other web `models.languageModel(...)` files + 3 `callImageModel` callers + 7 Go `platformai` callers (all use platform `OPENROUTER_API_KEY` and ignore `aiModelDefaults`), `clients/apps/web/lib/ai/models/provider.ts:22`, `server/internal/platformai/platformai.go:183`, `clients/apps/web/components/settings/WorkspaceAiModelsSettings.tsx:234, 367, 459`.
- **Impact:**
  1. Settings UI exposes per-surface model tier selectors (`editors`, `writing`, `campaigns`, `assistant`, `default`) and promises Haiku-only platform defaults with BYOK unlocking Sonnet/Opus — yet all non-Assistant surfaces silently run platform Sonnet 5.5 and ignore BYOK and `aiModelDefaults`.
  2. Settings UI (`WorkspaceAiModelsSettings.tsx:367, 459`) promises *"with zero data retention"*, yet neither web `provider.ts:22` nor Go `platformai.go:183` sends OpenRouter's `zdr: true` flag (they only send `data_collection: 'deny'`). Our live check confirmed `claude-{haiku,sonnet,opus}-5.5` and `gemini-2.5-flash-image` all have live OpenRouter ZDR endpoints!
- **Remediation:** Add `zdr: true` alongside `data_collection: 'deny'` in `provider.ts` and `platformai.go` (after migrating `transcription` to a ZDR-capable Gemini model), and route web AI surfaces through a shared workspace model/BYOK resolver (or clearly scope the Settings UI slots to surfaces that actually honor them).

---

### P1 — High-Severity Findings

#### `AI-14` [P1 · WS3] `deep` model role mapped to Haiku 5.5 in both Web and Go
- **Evidence:** `clients/apps/web/lib/ai/models/catalog.ts:39` (`deep: 'anthropic/claude-haiku-5.5'`) and `server/internal/platformai/platformai.go:34` (`RoleDeep: "anthropic/claude-haiku-5.5"`), contradicting `tiers.ts:82` (`deep: 'anthropic/claude-opus-5.5'`) and weaker than `drafting` (`claude-sonnet-5.5`).
- **Impact:** All 7 complex multi-step reasoning / multimodal workflows (`launch/spec.ts`, `launch/plan.ts`, `launch/revise.ts` ×3, `campaign-studio.ts`, `editor-assist.ts` `proposeVariants`) silently execute on Haiku, increasing validation retries and degrading structured quality.
- **Remediation:** Map `DEFAULT_MODEL_IDS.deep` and `platformai.defaultModels[RoleDeep]` to at least `anthropic/claude-sonnet-5.5` (or `opus-5.5` per unit economics) and enforce catalog parity in tests.

#### `AI-15` [P1 · WS1] Case-sensitive & incomplete XML prompt-injection fence replacers + unfenced external URL/DOM content
- **Evidence:**
  - **Case-sensitive fence breakouts:** `release_automation_relevance.go:117` (`</CHANGE>`), `release_automation_generation.go:250` (`</SOURCE>`), `voice_commands.go:415` (`</TRANSCRIPT>`), `voice_drafts.go:257` (`</TRANSCRIPT>`), `lib/ai/document/chat.ts:150` (`</DOCUMENT_CONTEXT>`), `lib/write/voice.ts:11` (`</writing_context >`).
  - **Unfenced external URL/DOM data:** `lib/link-preview/suggest.ts:74-88` puts remote `<title>`/`og:description` outside `<sources>` with zero `defuseMarkup`/`detectInjection`; `lib/write/audience-ai.ts:59-132` (`extractReadableText`) skips HTML comments, hidden DOM, `stripInvisible`, and `detectInjection`; `lib/write/refine.ts:149-150` puts `<draft>` and collaborator `<open_comments>` inside `system`; `temporalonboarding/activities.go:154,182` drops hidden-DOM injection flags because `SavePageKnowledge` doesn't persist them; `onboarding/draft.go:147` & `lib/launch/sources.ts:304-323` feed `flagged="true"` injection payloads in full to the LLM — and `sources.ts:322` **keeps flagged sources in `knownIds`**, allowing injection-flagged pages as sole Launch Spec citations!
- **Remediation:** Standardize untrusted XML escaping to replace all `<` with `‹` (like `release_automation_capture_plan.go:462`), reuse canonical `htmlToText` + `sanitize` in `link-preview` & `audience-ai`, move `<draft>`/`<open_comments>` out of `system`, persist `flagged` on `PageKnowledge`, and exclude `source.flagged` from `knownIds` (and omit/truncate flagged body text).

#### `AI-16` [P1 · WS4] Case-sensitivity bypass in `]]>openui:` protocol stripping & unstripped JSON `tool-result` values
- **Evidence:** `clients/apps/web/lib/openui/detect.ts:23, 64, 74` (`if (!raw || !raw.includes(']]>openui:')) return raw` short-circuits before case-insensitive `/i` regexes on lines 10–11); `clients/apps/web/lib/ai/assistant/turn.ts:276-288` (only strips string `part.output.value`, skipping JSON object leaves); `turn.ts:326` & `openui/email.ts:99` (stream raw `text-delta` before post-stream sanitization).
- **Remediation:** Replace `.includes(']]>openui:')` with `/\]\]>openui:/i.test(...)`, recursively sanitize string leaves in structured `tool-result` objects, and strip protocol markers incrementally during streaming.

#### `AI-17` [P1 · WS4] OpenUI Release Email hardcodes wrong domain `https://shots.so/api/v1/email/unsubscribe` and omits postal address
- **Evidence:** `clients/apps/web/lib/ai/openui/email.ts:123-127`, `clients/apps/web/lib/openui/email-render.ts:181-183`, `clients/apps/web/components/openui/EmailOpenUiDesigner.tsx:329-343` ("Copy HTML" button). Note `lib/agents/llms.ts:67` explicitly states Shots.so is a separate product!
- **Remediation:** Require workspace/ESP merge-tag placeholder or real Shots unsubscribe URL + workspace postal address for CAN-SPAM compliance.

#### `AI-18` [P1 · WS1/WS2] Go MCP & OAuth DCR: Unthrottled open DCR, permissive redirect schemes (`ws://`/`ftp://`/custom), fail-open per-key rate limiter, and un-quota'd `captureScreenshot`
- **Evidence:** `server/internal/httpapi/agent_access.go:102-126` (no rate limit on `POST /oauth/register`), `server/internal/agentclients/agentclients.go:116-152` (any `https://` allowed when `DCR_VERIFIED_DOMAINS` unset; `ws://`, `wss://`, `ftp://`, arbitrary OS schemes allowed even when set!), `server/internal/mcp/tools.go:286-299` (fail-open when `Limiter == nil` or Redis errors), `server/internal/shotsapi/openapi.json:78-81` (`captureScreenshot` has no workspace quota), `server/internal/mcp/mcp.go:153-159, 359` (`DisableLocalhostProtection: true`, wildcard CORS `*`).
- **Remediation:** Rate-limit `/oauth/register`, fail closed on `https://` DCR when `DCR_VERIFIED_DOMAINS` is empty in prod, strict-allowlist redirect schemes (`https`, loopback `http`, reverse-DNS private-use), fail closed on MCP rate limiter for `captureScreenshot`/`createCaptureJob` + add org-level bucket + quota, and re-enable Host validation.

#### `AI-19` [P1 · WS1/WS5] BYOK vault coupled to `PLATFORM_WEBHOOK_ENCRYPTION_KEY`, no key rotation, and any `viewer` can decrypt/burn unlimited BYOK spend with zero audit log
- **Evidence:** `server/internal/product/workspace.go:417-427, 441-448, 575, 629-660`, `server/internal/config/config.go:339-349`, `clients/apps/web/app/api/ai/assistant/route.ts:17` (`workspace:read`), `clients/apps/web/lib/ai/models/registry.ts:126` (`meter: undefined`).
- **Impact:** Rotating webhook encryption bricks all workspace BYOK keys; `validAIProviderAPIKey` accepts any 16-char ASCII string (no `sk-or-` check); any `viewer` session triggers `GetWorkspaceAIProviderKey` with zero audit log and burns unlimited Opus 5.5 BYOK spend.
- **Remediation:** Separate `PLATFORM_AI_KEY_ENCRYPTION_KEY` (+ `_PREVIOUS` rotation), validate `sk-or-` prefix, restrict BYOK tiers to `artifact:edit` (or configurable role), check `workspace:use`, audit decryptions, and add per-user BYOK rate/spend bounds.

#### `AI-20` [P1 · WS2] Exa enrichment timeout/retry mismatch triggers up to 9 paid Exa calls per run and discards results/cost
- **Evidence:** `server/internal/enrichment/enrichment.go:184-203` (20s outer context timeout × 3 retries) wrapping `server/internal/enrichment/providers.go:418, 467-531` (3 **sequential** 30s-timeout `POST /search` calls with `outputSchema`).
- **Impact:** Calls 2–3 routinely breach the 20s outer deadline, discarding Call 1's paid results/cost and retrying all 3 calls up to 3× (9 paid platform calls, 0 cached records).
- **Remediation:** Run the 3 Exa calls concurrently (`errgroup`), raise attempt timeout to ≥45s, persist partial results/costs, pool `*http.Client`, and cap paid retries at `1`.

#### `AI-21` [P1 · WS2] External capture sidecar fallback double-charges credits AND consumes 2 of 3 lifetime navigation attempts
- **Evidence:** `server/internal/capture/browser/agent_runner.go:195-259` + `server/internal/product/capture_navigation.go:85-171`.
- **Impact:** `reserveExternalNavigation` increments `NavigationAttempts` and charges 1 credit up front; on sidecar error/timeout/`fallback: true`, `captureNavigator` increments `NavigationAttempts` a second time (breaking jobs at attempt 2) and charges credits again without refund/deduction. Meanwhile successful sidecar runs flat-charge 1 credit regardless of actual spend.
- **Remediation:** Share `attemptReserved` + remaining budget between external & built-in runners (or settle external cost post-success / refund on fallback).

#### `AI-22` [P1 · WS2] Temporal Onboarding drops token/cost totals on activity error + platform-paid onboarding has no daily/monthly cap
- **Evidence:** `server/internal/temporalonboarding/workflow.go:218-260`, `activities.go:232-370`, `server/internal/product/onboarding.go:40-58, 173-180`.
- **Impact:** Temporal discards activity return values when an activity returns an `error`, so failed `EnrichProfile`/`Enrich`/`DeriveICP` calls add `0` to `TokensUsed`/`CostMicros` and bypass `TokenBudget`. Also, platform-paid onboarding (enabled on Free) caps only at 3 runs/hour with no daily/monthly cap (up to 72 runs/day of Sonnet + Exa via distinct domains).
- **Remediation:** Return structured non-error `ModelOutcome{Failed, Tokens, CostMicros}` (or persist usage inside the activity before error return) and add daily/monthly caps or credit billing after the first free run.

#### `AI-23` [P1 · WS2] Voice Drafts (3 unbilled Sonnet retries + pre-lock concurrency race) & Release Automation (`judgeRelevance`/`generateAutomationCopy` 3× unbilled `ErrSchema` retries)
- **Evidence:** `server/internal/product/voice_drafts.go:140-188, 254-276`; `server/internal/product/release_automation_relevance.go:125-135`, `release_automation_generation.go:256-277` (contrast `release_automation_capture_plan.go:470`), `temporalreleaseautomation/workflow.go:231-247`.
- **Remediation:** Charge `total` whenever `total.Tokens() > 0` on `ErrVoiceDraftFailed`, acquire an in-flight lock before `writeVoiceDraft`, and wrap `platformai.ErrSchema` in `ErrInvalidInput` in `judgeRelevance` & `generateAutomationCopy` (matching `choosePages`).

#### `AI-24` [P1 · WS2] Zero-cost reporting loopholes (`cost === 0`) & missing Go token-price fallback
- **Evidence:** `clients/apps/web/lib/ai/metering/pricing.ts:91-103` (`cost >= 0`), `clients/apps/web/lib/ai/images/background.ts:95` (`body.usage?.cost ?? 0.04`), `server/internal/platformai/platformai.go:227` (no fallback price table; `creditsFor` bills 1 credit if `CostUSD == 0`).
- **Remediation:** Require `cost > 0` before trusting reported cost (falling back to `tokenCostUsd` / `$0.04` when `cost === 0`), and add a token-price fallback table to Go `platformai`.

#### `AI-25` [P1 · WS3/WS4] Silent fallbacks charging credits for broken/heuristic/raw output & missing `maxDuration` / `request.signal` on Video/Doc/Transcribe routes
- **Evidence:**
  - `clients/apps/web/lib/video-studio/ai-server.ts:35-45, 92-116, 150-170`: brittle `indexOf('[')` parsing; `translateCaptionCues` silently leaves untranslated source cues on partial failure (and runs up to 10×60s = 600s sequentially with no `maxDuration` or `request.signal`); `suggestVideoHighlights` silently returns `[]` on parse failure and clamps `endMs` mid-sentence.
  - `server/internal/product/capture_navigation.go:514-554`: `ProposeCaptureRecipe` bills 1 credit on `ErrSchema` then silently returns a keyword heuristic claiming *"Generated zero-config AI vision capture recipe."*
  - `server/internal/product/release_automation_generation.go:189-219`: silently drops AI copy on `ProhibitedTermsError` after charging credits.
  - `clients/apps/web/lib/write/audience-ai.ts:138, 176-195, 216`: `z.string()` channel mismatch silently returns raw truncated scraped HTML; `draftHelpfulReply` returns hardcoded platitude on empty output.
  - `clients/apps/web/lib/ai/document/chat.ts:166-220, 269`: ignores `request.signal`; inline copilot returns literal `'0'` ghost text when model emits empty whitespace!
- **Remediation:** Migrate Video Studio parsing to `Output.object`, require full batch coverage, validate prohibited terms before charging receipts in release automation, fix `channel: z.enum(...)` in `audience-ai.ts`, return `''` (not `'0'`) in copilot, add `maxDuration` + `request.signal` to all routes.

#### `AI-26` [P1 · WS4] Workspace `aiInstructions` ignored by 17 of 19 AI surfaces; post-gen prohibited-terms enforcement missing on 15+ surfaces
- **Evidence:** Only `lib/ai/assistant/turn.ts:258` and `lib/ai/openui/email.ts:76` inject `aiInstructions`. Post-generation prohibited-term checks exist only in `launch/copy.ts`, `launch/revise.ts` (partial), `agents/captions.ts`, and `release_automation_generation.go` (silently drops).
- **Remediation:** Introduce a shared prompt-assembly helper injecting `aiInstructions` + brand voice across all content surfaces, and run deterministic prohibited-term checks post-generation on every copy endpoint.

#### `AI-27` [P1 · WS1/WS7] Secret & PII redaction gaps across chat persistence, traces, capture PII scanner, image errors, and `dev/secret-scan.mjs`
- **Evidence:**
  - `server/internal/product/assistant_threads.go:88-129`: zero redaction on saved `entries` JSONB.
  - `server/internal/product/conversations.go:369,401`: redacts `Metadata` only, not `Content`.
  - `server/internal/product/agent.go:33,248-279`: `redactLaunchSummary` matches exact key names only (misses `openrouter_api_key`, `aiProviderKey`, `private_key`, etc.) and never scans string values.
  - `server/internal/capture/pii/scanner.go:20-28, 59, 73` & `dev/secret-scan.mjs:20-58`: both miss Shots' own primary keys (`sk-or-v1-`, `ss_`, `AIza`, `hf_`, `re_`, `whsec_`, `sk-svcacct-`, DB URIs, SSNs); `scanner.go` hard-caps scans at first **20** card candidates and **50** emails!
  - `clients/apps/web/lib/ai/images/background.ts:83-92` + `editor-ai.ts:177,200,293`: leaks up to 200 chars of raw upstream OpenRouter error body to browser clients.
- **Remediation:** Add value-level + substring-key secret/PII redaction on thread/conversation/step writes, expand regexes and remove match count caps in `capture/pii/scanner.go` & `dev/secret-scan.mjs`, and sanitize `BackgroundGenerationError` messages.

#### `AI-28` [P1 · WS4] Browser-local ML: Unverified CDN execution (no SRI / permissive CSP), GPU/worker memory leaks, and OCR PII redaction blindspots
- **Evidence:**
  - `clients/apps/web/next.config.ts:131-133` omits `script-src`/`worker-src`/`connect-src`; `lib/redaction/scan.ts:16,47` & `lib/background-removal/engine.worker.ts:72-79` load executable WASM/JS/weights from `cdn.jsdelivr.net`, `tessdata.projectnaptha.com`, and `huggingface.co` without SRI.
  - `lib/background-removal/{client,engine.worker}.ts`: never disposes `pixel_values`/`logits`/`map` tensors, keeps both WebGPU (98MB) and WASM (192MB) sessions alive on fallback, has no worker `dispose()`, and `restyle()` overwrites concurrent promise keys.
  - `lib/redaction/patterns.ts:47,49,98`: PEM private keys NEVER match OCR output (Tesseract splits `BEGIN RSA PRIVATE KEY` headers into 4 words), `"API key: <val>"` missed, dotted secrets (`SG.`, `pk.`), DB URIs, SSNs, IPs missed, English-only OCR.
- **Remediation:** Self-host ONNX/MediaPipe/Tesseract WASM + tessdata in `public/`, add CSP directives, dispose tensors & idle workers, and fix multi-word PEM/`API key`/dotted-token/SSN/IP/DB-URL matchers in `patterns.ts`.

#### `AI-29` [P1 · WS5] Subprocessor & privacy disclosures severely outdated (missing Thesys, Exa, Browserbase, External Capture Sidecar, Tesseract CDN)
- **Evidence:** `docs/legal/drafts/{subprocessors.md,ai-use-policy.md}`, `clients/apps/web/app/[locale]/privacy-policy/page.tsx:135-185`. Notably, `agent_runner.go:200-211` sends decrypted customer session `State` & `AccessHeaders` to `PLATFORM_CAPTURE_AGENT_URL`, and `browserbase.go:237` creates persistent authenticated contexts on Browserbase — neither is disclosed.
- **Remediation:** Reconcile `subprocessors.md`, `ai-use-policy.md`, and live `privacy-policy/page.tsx` against the verified vendor egress table in Section 6.

#### `AI-30` [P1 · WS6/WS7] Observability blindspots, Helm/DO deploy config drift & overlapping AI stacks
- **Evidence:**
  - `clients/apps/web/lib/ai/models/middleware/logging.ts:74-107`: omits `wrapStream` (all streaming traffic invisible); `images/background.ts` bypasses middleware/logging; Go `platformai`/`enrichment` have 0 OTel/slog telemetry and discard non-200 error bodies (`platformai.go:204-211`).
  - `infra/charts/screenshot-studio/templates/deployment.yaml:104-183` omits all AI env vars; `infra/digitalocean/consolidate-live-spec.py` omits `PLATFORM_AI_MODEL_*`, `PLATFORM_CAPTURE_AGENT_*`, `NODE_ENV=production`; `update-web-image.py` only refreshes existing DO secrets and cannot provision new AI keys.
  - Architecture duplication (ADR-0001): `trpc.campaign.generate` (`campaign-studio.ts`) has 0 UI callers yet remains callable; Unified Assistant vs Campaign Copilot (`trpc.conversation.*`) duplicate conversational agents; 3 separate Write Composer AI stacks.
- **Remediation:** Implement `wrapStream` in `logging.ts`, add structured Go `platformai` telemetry, declare all AI env vars in Helm/DO deploy scripts, remove uncalled `campaign.generate`, and consolidate Campaign Copilot & Write AI onto canonical shared resolvers.

#### `AI-31` [P1 · WS8] Complete AI verification blindspot in `verification/`
- **Evidence:** `verification/{golden-paths,invariants,spec-map,incident-regressions}.json`, `verification/mutation/baseline.json`, `verification/smt/verify-policies.py`. Zero Golden Paths, zero Invariants, zero TLA+ specs, and zero mutation targets cover `app/api/ai/**`, `lib/ai/**`, `lib/openui/**`, `server/internal/platformai/**`, `agent.go`, or `capture/pii/scanner.go`. `verify-policies.py` also omits `founder_hub` and `planQuotas` from monotonicity/parity proofs.
- **Remediation:** Register `GP-15` (AI Gateway, BYOK, ZDR & Metering) and `GP-16` (Capture Vision, PII & Sidecar), add `INV-17`–`INV-20`, add 5 AI modules to `mutation/baseline.json` (`provider.ts`, `gateway.ts`, `tiers.ts`, `platformai.go`, `scanner.go`), and extend `verify-policies.py` to enforce plan-quota & kill-switch parity.

---

### P2 — Medium-Severity Findings

- **`AI-32` [P2 · WS1/WS7] Env typo, tool RBAC & loop-detector gaps:** `OPENAI_APP_CHALLANGE` typo (`server/internal/mcp/mcp.go:173`, `server/README.md:213`); `workspace-assistant.ts:435` grants `proposeCaptureRecipe` to `artifact:edit` instead of `workspace:update`; `editor-copilot.ts:227-233` runs `listDesignOptions` outside RFC 027 `defineTool`; `captureIntoCanvas` URL schema (`editor-copilot.ts:163`) allows non-`http(s)` schemes; `executor.ts:310-316` loop detector misses alternating `A→B→A→B` calls.
- **`AI-33` [P2 · WS2/WS3] Quota edge cases & oversized input bounds:** Synthetic `Date.now() + 60_000` reset timestamp & fake `limit` in `editor-ai.ts:210-232`; `meterAICredits` concurrent Redis overrun + DB refund race (`quota.go:172-204`); uncalled/broken `QuotaJobsConcurrent` (`quota.go:133-144`); 2.5M–2.74M char input bounds on `refine`/`assistant` (`refine-actions.ts:68`) and 32 MB default `maxBodyBytes`; 1-credit per-request floor on 80-token copilot completions; `verifyCaptureWithVision` rejecting verified captures on 1→2 credit overrun (`capture_navigation.go:318`); `launch.go:1011` mutating `Design` in-place without invalidating parent approvals; `voice_command_checks.go` LCS missing deleted negations (`"don't ship"` → `"ship"`).
- **`AI-34` [P2 · WS6/WS8] Dead code & stale RFC references:** Dead RunPod/Deepgram/OpenAI clipping code in `server/internal/social/upload/{upload.go:81-122,processor.go}` (0 prod callers); unused 94-line `PROMPT_TEMPLATES` in `clients/packages/platejs-editor/src/plugins/ai-kit.tsx:157-250`; stale pre-2026-10-24 RFC numbers across `.agents/skills/review-artifact-policy/SKILL.md:8` (and 7 sibling skills), `platformai.go:76`, `consolidate-live-spec.py:58,64`, `update-web-image.py:26`, and `dev/compose.yaml:285,432`.

---

## 5. Summary Matrices

### 5.1 AI Surface Security, Metering & Policy Quick-Reference

| Surface | Auth / RBAC | Kill Switch (`aiAgentEnabled`) | Rate Limit | Credit Metering | BYOK + `aiModelDefaults` | `aiInstructions` | Post-Gen Prohibited Terms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `POST /api/ai/assistant` | `workspace:read` (Viewer!) | Yes (`use`) | 120/m | **2× bill + free abort + 3× free Autofix** | **Yes** (only one) | **Yes** | No |
| `POST /api/ai/openui/email` | `publish:manage` | Yes (`use`) | 30/m | **2× bill + free abort + free Autofix** | No (leaks BYOK to Thesys) | **Yes** | No |
| `POST /api/ai/document` | `artifact:edit` | Yes (`use`) | 60/m | **2× bill** | No | No | No |
| `POST /api/ai/document/copilot` | `artifact:edit` | Yes (`use`) | 30/m user, 90/m org | Yes (1-cr floor) | No | No | No |
| `POST /api/store-screenshots/{copy,translate}` | `artifact:edit` | Yes (`use`) | **NONE** | Yes | No | No | No |
| `POST /api/v1/video/{transcribe,translate-captions,suggest-highlights}` | `artifact:edit` | Yes (`use`) | **NONE** | Yes (`transcribe` **BROKEN slug**) | No | No | No |
| `POST /api/v1/content-drafts/{refine,assistant,hooks,repurpose-url,transcribe}` | `artifact:edit` | Yes (`use`) | 60/m | Yes (`transcribe` **BROKEN slug**) | No | No | No |
| `POST /api/v1/engage/draft-reply` & `assets/[id]/describe` | `artifact:edit` | Yes (`use`) | 60/m | Yes | No | No | No |
| `POST /api/link-preview/suggestions` | `artifact:edit` | Yes (`use`) | 20/m | Yes | No | No | No |
| tRPC `launch.{spec,plan,produce,revision.propose}` | `release:create` | Yes (`use`) | 20/m | Yes (in `after()`) | No | No | `copy` + partial `revise` |
| tRPC `launch.revision.accept` | `release:create` | **NO** | **NONE** | Yes (in `after()`) | No | No | No |
| tRPC `conversation.{send,retryStep}` | `workspace:read` | Split (`use` vs Go `paid`!) | 20/m | Yes (in `after()`) | No | No | Indirect |
| tRPC `editorAi.*` (9 procedures) | `artifact:edit` | Yes (`use`) | 20/m | Yes (fake 60s resetAt; `cost:0` bug) | No | No | `captions` only |
| tRPC `codeProject.caption` | `artifact:edit` | Yes (`use`) | **NONE** | Yes | No | No | No |
| Go Release Automation (Temporal) | Service actor | **NO** | N/A | Receipt-idempotent (**3× unbilled `ErrSchema`**) | No | No | **Silently drops** |
| Go Capture AI (Nav / Vision / Sidecar / Propose) | Worker / `workspace:update` | **NO** | **NONE** | **Double-charge on fallback** | No | No | N/A |
| Go Onboarding + Exa (Temporal) | `workspace:update` | `paid` (**Enrich: NO**) | 3/hr (no day/mo cap) | Platform-paid (**9× Exa burn; lost err cost**) | No | No | N/A |
| Go Voice Commands (`callVoiceParser`) | Session owner | **NO** | **Bypassable 30/hr** | **NONE (0 credits)** | No | No | N/A |
| Go Voice Drafts (`CreateVoiceDraft`) | Session + `content:drafts` | **NO** | **NONE** | Cap 5 cr (**3× unbilled err + race**) | No | No | No |
| Go MCP Server (46 tools) | API key / OAuth + scope | **NO** | **Fail-open** 60/m (20/m shot) | Workspace quota (**none on `captureScreenshot`**) | N/A | N/A | N/A |

### 5.2 Outbound AI/ML Vendor Egress & Subprocessor Status

| Vendor | Data Sent | Current Privacy Control | Disclosed in `subprocessors.md`? | Disclosed in Live `privacy-policy`? |
| --- | --- | --- | --- | --- |
| **OpenRouter (Anthropic / Google)** | Prompts, brand/product data, screenshots, audio | `data_collection: deny` (no `zdr: true`) | Yes (text/image; omits audio) | Partial (buried under Google section) |
| **Thesys (`api.thesys.dev/v1/autofix`)** | Up to 2k chars `userPrompt` + OpenUI output | **None** (SSRF-checked only) | **NO** | **NO** |
| **Exa (`api.exa.ai/search`)** | Product name, domain, URL | None | **NO** | **NO** |
| **Browserbase** | Authenticated customer app pages + persistent cookies/contexts | `logSession: false, recordSession: false` | **NO** | **NO** |
| **Cloudflare Browser Run** | Authenticated customer app pages + cookies | `allowedDomains` | Partial ("Browser Rendering") | **NO** |
| **External Capture Sidecar** | Decrypted customer session `State` + `AccessHeaders` | HTTPS + Bearer + HMAC | **NO** | **NO** |
| **Microlink** | Public URLs | `publicnet.Transport()` | Yes | Yes |
| **Hugging Face / jsDelivr / Tesseract CDN** | Browser IP/UA (images stay local) | Pinned HF SHA; unpinned Tesseract CDN; no SRI | Partial (omits Tesseract CDN) | Partial (omits jsDelivr/Tesseract) |

---

## 6. Controls Verified Solid (Preserve During Remediation)

- **`INV-06` Human-Only Approval Boundary:** Verified end-to-end across web RFC 027 tools (`marketing.ts`, `workspace-assistant.ts`, `conversation/tools.ts`), Go `campaign_transitions.go`, Go `mcp/tools.go`, and `voice_commands.go`. No AI agent, voice command, or API key can approve releases/posts or publish without human confirmation.
- **MCP OAuth Authorization Code Exchange (`agent_access.go`):** Canonical lock ordering, S256 PKCE for public clients, single-use code replay detection revoking minted API keys, live admin & workspace-deletion re-checks at exchange time, salted SHA-256 client secrets.
- **Web DB Boundary & Registered-Capture SSRF:** Web never touches PostgreSQL directly; `captureProductSurface`, `captureProductPage`, `captureScreenshot`, `repurpose-url`, `link-preview`, and `openui/gateway.ts` enforce SSRF/allowlist protections.
- **Temporal Replay Safety & Non-Idempotent `MaximumAttempts: 1`:** `temporalonboarding`, `temporalreleaseautomation`, and `temporalcapture` use `workflow.GetVersion` branches, heartbeats, and `MaximumAttempts: 1` on non-idempotent paid/external activities.
- **Credit Grant FIFO & Redis Negative-Refund Protection:** `credits.go` uses transactional `SELECT ... FOR UPDATE` + `RemainingGTE`; `quota/monthly.go` uses atomic Lua `clampedRefundScript`.
- **Voice Capture Deferred Workspace Purge:** `voice_sweep.go` properly deletes R2 audio objects before DB rows after upload URL expiry.
- **Capture Navigation JSON Parsing & Local VPC Runner:** `Decision.UnmarshalJSON` strictly enforces exact 2-key JSON; `LocalNavigationClient` locks to `127.0.0.1` with redirects disabled.

---

## 7. Prioritized Remediation Roadmap

### Phase 1 — Immediate P0 Blockers (Stop Active Outages, Double-Billing, Spend Abuse & Data Leaks)
1. **Fix `google/gemini-2.5-flash` live outage (`AI-01`):** Switch `DEFAULT_MODEL_IDS.transcription` to `google/gemini-3.1-flash-lite` (or `google/gemini-3.6-flash`) and update `MODEL_PRICES`.
2. **Fix streaming billing (`AI-02`, `AI-03`):** Add one-shot guard in `createMeterMiddleware.wrapStream` / `tapStreamUsage` to stop 2× billing, and add fallback character/prompt charging on stream `cancel`/`abort`/`error`.
3. **Close unmetered & unthrottled spend vectors (`AI-04`, `AI-05`, `AI-10`):** Meter & cap Thesys Autofix (`allowExternalAutofix: !hasByokKey` in `openui/email.ts`), meter + Redis-throttle Go `voice_commands.go`, add `checkRateLimit` + `maxDuration` to all 6 web endpoints + Go capture/voice endpoints, and add up-front credit reservation / concurrency gating.
4. **Enforce AI kill switch & fix Go prod guards (`AI-07`, `AI-08`, `AI-12`):** Fix fail-open `workspaceAIEnabled`, enforce `AIAgentEnabled` across all 6 Go/Web/MCP surfaces, switch `NODE_ENV != "production"` checks in Go to fail-closed opt-in test hooks, and unify Free/Paid AI entitlement gating (`workspace:use` vs `workspace:paid`).
5. **Close GDPR workspace-deletion leaks & system-prompt injection (`AI-06`, `AI-09`):** Add explicit child-before-parent deletes in `workspaces.go` for all 17+ leaked tenant tables (`assistant_thread`, `platform_capture_secret`, etc.) and move `selection`/`page.facts` out of `system` in `assistant/turn.ts`.

### Phase 2 — High-Severity Hardening (P1)
6. **ZDR, BYOK & Privacy alignment (`AI-13`, `AI-19`, `AI-29`):** Send `zdr: true` on OpenRouter calls, decouple BYOK encryption from `PLATFORM_WEBHOOK_ENCRYPTION_KEY` (+ rotation & `sk-or-` validation & role/audit controls), route web surfaces through a unified model/BYOK resolver, and update `subprocessors.md`/`ai-use-policy.md`/`privacy-policy/page.tsx`.
7. **Prompt fencing, OpenUI & Grounding fixes (`AI-15`, `AI-16`, `AI-17`, `AI-26`):** Universal `<` → `‹` escaping in Go/TS prompt builders, fix case-sensitive `]]>openui:` guard in `detect.ts`, exclude injection-flagged sources from Launch Spec `knownIds`, fix `shots.so` unsubscribe URL, propagate `aiInstructions` & post-gen prohibited-term checks.
8. **Go cost & reliability bugs (`AI-14`, `AI-20`, `AI-21`, `AI-22`, `AI-23`, `AI-24`, `AI-25`):** Fix `deep` role mapping (Haiku → Sonnet), parallelize Exa enrichment, fix sidecar fallback double-charge, preserve Temporal onboarding activity error usage + daily/monthly caps, fix `voice_drafts` race/retries, wrap `ErrSchema` in release automation, fix `cost === 0` fallback & Go token pricing, replace Video Studio `indexOf('[')` with `Output.object`, fix copilot `'0'` bug, and fix MCP DCR/fail-open limiter (`AI-18`).
9. **Observability, Secret Scanners, Browser ML & Deploy Config (`AI-27`, `AI-28`, `AI-30`):** Add `wrapStream` to `logging.ts`, add Go `platformai` telemetry, expand `dev/secret-scan.mjs` & `capture/pii/scanner.go` (and remove 20/50 scan caps), self-host browser ML WASM/tessdata + fix tensor/worker leaks & OCR PEM patterns, and sync Helm/DO deploy env vars.

### Phase 3 — Structural Durability, Consolidation & Verification Lock-In (P1/P2)
10. **Durable orchestration (`AI-11`):** Set `HeartbeatAt = now` on `LaunchRun` creation, add stale-run reaper & `retryStep` locking, and migrate multi-minute Launch/Campaign runs from Next.js `after()` to Temporal.
11. **Architecture consolidation & cleanup (`AI-30`, `AI-32`, `AI-33`, `AI-34`):** Remove uncalled `campaign.generate`, dead RunPod clipping code, unused `PROMPT_TEMPLATES`, fix `OPENAI_APP_CHALLANGE` typo, consolidate Write AI & Campaign Copilot, fix stale RFC links.
12. **Formal verification (`AI-31`):** Register `GP-15`/`GP-16`, `INV-17`–`INV-20`, 5 AI mutation targets, SMT plan-quota/kill-switch proofs, and adversarial AI test suites so none of these defects can regress.
