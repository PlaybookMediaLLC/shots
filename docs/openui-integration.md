# OpenUI Integration (`shots@1.0.0` & `shots-email@1.0.0`)

Shots integrates [OpenUI](https://www.openui.com/) (`@openuidev/lang-core` and `@openuidev/react-lang`) as its canonical Generative UI standard across the Unified Shots Assistant, Campaign Copilot, and Owned-Audience Release Email Studio.

## Architecture

OpenUI is split strictly into two decoupled layers so server routes, validators, and prompts never pull React UI bundles into server code, and the root Next.js layout stays within production bundle budgets:

1. **Framework-agnostic Spec, Detection, Protocol, Prompt, & Reliability Layer (`clients/apps/web/lib/openui/`)**
   - `detect.ts` — Zero-dependency detection and protocol hygiene (`hasOpenUiContent`, `stripOpenUiProtocolForModel`, `sanitizeOpenUiModelOutput`, `safeExternalHttpUrl`). Imported by `AssistantMessage`, `CampaignCopilot`, and `saved-thread.ts` so `@openuidev/lang-core` and `zod` never enter the root `PlatformShell` bundle.
   - `spec.ts` — Single source of truth for `shots@1.0.0` Zod v4 component schemas (36 components, root `Stack`), positional argument order, custom actions (`@Navigate`, `@CopyText`, `@PrefillAssistant`), custom functions (`@FormatPercent`, `@StatusTone`), `componentGroups`, `shotsOpenUiLibrarySpec`, `shotsOpenUiJsonSchema`, and read-only workspace `ToolSpec`s.
   - `protocol.ts` — Inline-mode extraction (`parseOpenUiReply`), OpenUI Message Protocol serialization/deserialization (`serializeOpenUiMessage`), follow-up formatting, and cached `@openuidev/lang-core` parser validation (`validateOpenUiProgram`).
   - `prompt.ts` — Memoized system prompt generation via `generateSystemPrompt(...)` (inline mode + reactive `$variables`, with `enableLiveQueries: false` by default on workspace assistant turns where server-side data is already prefetched) and OpenUI Cloud/Gateway configuration (`buildShotsCloudOpenUiConfig`).
   - `gateway.ts` — Server-only (`import 'server-only'`) production reliability pipeline (`validateAndMaybeRepairOpenUiReply`), SSRF-safe endpoint validation (HTTPS-only, no credentials/query/non-443 ports, `node:dns/promises` `lookup` validated against `isBlockedAddressOrHost`/`isPublicAddress` from `@/lib/launch/safe-fetch`, `redirect: 'error'`, 256 KB max response cap, bounded to 3 Autofix attempts per reply), optional OpenUI Autofix repair (`https://api.thesys.dev/v1/autofix`, skipped on BYOK turns), and non-PII telemetry.
   - `email-spec.ts` & `email-render.ts` — `shots-email@1.0.0` OpenUI library for release broadcast emails, extracting `BroadcastComposer` fields and compiling strictly HTML-escaped, RSC-safe table-based HTML + plaintext with a mandatory CAN-SPAM 1-click unsubscribe footer.

2. **Lazy-loaded Shots-native React Layer (`clients/apps/web/components/openui/`)**
   - `library.tsx` — Binds every schema from `lib/openui/spec.ts` directly to Shots' `components/ui/*` primitives (zero raw HTML controls) and `charts.tsx` (accessible SVG bar and line charts), with partial-prop streaming guards and collision-free `useId()` bindings.
   - `tool-provider.ts` — Tenant-scoped, strictly read-only `ToolProvider` backed by Shots' authenticated tRPC client (`workspace_readiness`, `list_campaigns`, `billing_summary`) with a 15s per-tool TTL cache.
   - `OpenUiMessage.tsx` — Loaded dynamically (`next/dynamic(..., { ssr: false })`) only when `hasOpenUiContent(...)` is true. Handles streaming rendering, `@ToAssistant` follow-ups, safe `@Navigate` / `@OpenUrl` routing, `@CopyText`, `@PrefillAssistant`, debounced form/checklist state persistence, source inspection, error boundaries, and inline self-repair.
   - `email-library.tsx` & `EmailOpenUiDesigner.tsx` — Streaming release email designer embedded inside `/publish/email` (`BroadcastComposer`) backed by `POST /api/ai/openui/email`.

## Production Reliability (Optional Gateway & Autofix)

Shots works out of the box with its existing OpenRouter configuration (`OPENROUTER_API_KEY`) and deterministic E2E scripted model (`PLATFORM_AI_SCRIPTED=1`).

To enable automatic server-side OpenUI Autofix repair on invalid generations (disabled automatically when a workspace uses a BYOK API key), set one of:

- `OPENUI_GATEWAY_API_KEY` or `THESYS_API_KEY` — Enables `openui/autofix` repair calls whenever a generated OpenUI block fails `@openuidev/lang-core` schema validation.
- `OPENUI_AUTOFIX_BASE_URL` (optional) — Defaults to `https://api.thesys.dev/v1/autofix`; validated against SSRF rules.

## Security & Tenancy Boundaries

- **Strict allowlist:** Only components defined in `lib/openui/spec.ts` and `lib/openui/email-spec.ts` can render; unknown components are dropped by the parser.
- **Safe navigation & links:** `@Navigate` and `@OpenUrl` only permit internal Shots routes validated by `internalHref()`; email CTAs require strict `https:` URLs validated via `safeExternalHttpUrl(..., { requireHttps: true })`.
- **Protocol hygiene:** Stored threads persist interactive `$variable` and form state via OpenUI's `]]>openui:` Message Protocol, `stripOpenUiProtocolForModel()` strips all marker lines across every message role and content part before sending conversation history back to models, and `sanitizeOpenUiModelOutput()` strips any forged marker lines emitted by an LLM.
- **Read-only live queries:** `useShotsOpenUiToolProvider()` exposes only authenticated, organization-scoped read queries via Shots' tRPC endpoints.
