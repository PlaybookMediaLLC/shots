# Web usability validation protocol

This protocol implements the baseline, 5-task moderated usability study, and automated CI benchmark harness for Milestone 4 (`#819`, D1/B3 of the [audit plan](web-usability-audit-and-plan-2026-11-20.md)). It contains no customer observations. Product owns participant recruitment and qualitative interpretation; Engineering owns event validation, automated simplicity guardrails, and the reproducible 5-task Playwright timing/click benchmark. The [implementation ledger](web-usability-implementation.md) records which gates have actually passed.

> **Human study vs. automated CI benchmark (`#819`):** Recruiting and moderating 5–8 external human participants (founders, indie makers, and PMMs) is a **manual follow-up research activity** tracked in `#819` — it is not executed automatically inside CI or autonomous engineering runs. In CI, `clients/apps/web/test/e2e/ux-usability-benchmark.spec.ts` executes all five journeys end-to-end against the live app to enforce step/click budgets, timing ceilings, and zero dead ends continuously.

## Five-task moderated usability study script

Recruit five to eight consenting external participants across founders, indie makers, product marketing managers, and returning reviewers. Record role, plan, relevant flags, viewport, prior experience with Shots, exact deployed revision, and study date. Use each participant's authorized workspace and their chosen non-sensitive source material. Keep identity and recordings in the customer-approved private research store; use a study ID in the report.

Observe the experience using think-aloud moderation. Do not explain navigation or product terminology before the session. Read the exact task prompts below in order (counterbalancing Tasks 3–5 where prior learning would bias results). Record assistance separately from unassisted completion. Small qualitative samples identify failure modes; they do not establish conversion uplift.

| # | Task | Moderator prompt | Observable completion | Timing & interaction target |
| - | ---- | ---------------- | --------------------- | --------------------------- |
| 1 | **First visual & export** | "Sign up, land in Shots, drop or upload a screenshot, apply a polished look, and download the PNG." | Participant lands on `/home`, opens `/editor` with zero wrong turns, applies styling, and downloads a valid PNG. | **`< 90s`**, `0` wrong turns |
| 2 | **Screenshot to scheduled post** | "Turn that screenshot into a scheduled X or LinkedIn post." | Participant clicks **Publish** from `/editor`, enters the side-sheet composer with the image attached, writes a caption, and schedules the post (or connects a channel inline first if none are connected). | **`< 2m`**, **`<= 4` clicks** post-OAuth, `<= 1` overlay |
| 3 | **Brand kit update & apply** | "Find where your brand colors and font live, update them, and apply your brand to a screenshot." | Participant opens **Brand** (`/library?view=brand`), edits colors/font inline without hitting a read-only Settings bounce, opens `/editor`, and applies the updated brand kit. | **`< 60s`**, `0` redirect loops |
| 4 | **Release to launch campaign** | "Create a release announcement campaign from a recent shipped change." | Participant switches to **Launches** mode (or `/campaigns/new`), uses Fast Launch (`<= 2` screens without mandatory Product Page setup) or the release inbox to create a saved campaign ready for review. | **`< 3m`**, saved campaign spec/kit visible |
| 5 | **Connect channel & invite teammate** | "Find where to connect a social channel and where to invite a teammate." | Participant locates **Channels** (`/settings/channels`) and **Members** (`/settings/members`) inside the simplified Settings sidebar (`<= 12` primary items) or via unified `⌘K` search. | **`< 45s`**, `0` dead ends |

### Extended recovery & returning-user checks (optional follow-up tasks)

When testing returning reviewers or release-heavy teams, append these three validation checks from the original D1 baseline:

| Task | Prompt | Observable completion |
| ---- | ------ | --------------------- |
| **Resume** | Return to the work you started and identify what remains. | Correct saved item and authoritative stage located without assistance. |
| **Find older work** | Find a named item outside the recent list using `⌘K` or Library. | Correct owning collection or unified `⌘K` result; correct workspace and item. |
| **Recover** | Continue after a saved response is lost or a conflicting edit is detected. | Same saved creation, or explicit conflict resolution; no duplicate or silent loss. Use test data for fault injection. |

## Moderated session scorecard template

Record one scorecard per participant in the private research store (never commit customer PII or recordings to git). Preserve unsuccessful and incomplete sessions in the denominator. A permission denial is not abandonment by an eligible actor.

```markdown
# Usability Scorecard — Study ID: [STUDY-YYYY-MM-DD-P0X]

- **Date (UTC):** YYYY-MM-DD
- **Deployed revision / SHA:** `<git-sha>`
- **Participant persona:** Founder | Indie maker | PMM | Reviewer
- **Workspace plan & mode:** Pro | Business · Studio | Launches
- **Viewport / OS / Browser:** e.g. 1440×900 · macOS · Chrome
- **Prior Shots experience:** First-time | Returning

| Task | Outcome (`Unassisted` / `Assisted` / `Abandoned` / `N/A`) | Time (s) | Target | Clicks | Wrong turns / Rage clicks | Misunderstood terms / Friction notes |
| ---- | --------------------------------------------------------- | -------- | ------ | ------ | ------------------------- | ------------------------------------ |
| 1. First visual & export | | | < 90s | | | |
| 2. Screenshot → scheduled post | | | < 2m / <= 4 clicks | | | |
| 3. Brand colors/font → apply | | | < 60s | | | |
| 4. Release → campaign | | | < 3m | | | |
| 5. Connect channel & invite teammate | | | < 45s | | | |

### Session summary
- **Unassisted completion rate:** `X / 5` (Milestone 4 post-simplification target: `>= 85%` across cohort)
- **Median time-on-task delta vs. baseline:** `X%` (Milestone 4 post-simplification target: `>= 40%` reduction)
- **Top 3 confusion points / dead ends:**
  1. ...
  2. ...
  3. ...
- **Private evidence recording reference:** `<research-store-id>`
```

## Automated 5-task benchmark harness (CI)

While human moderation runs externally on recruited participants, `clients/apps/web/test/e2e/ux-usability-benchmark.spec.ts` executes all five tasks automatically in Playwright and asserts hard interaction budgets:

1. **Task 1 (`< 90s`, `0` wrong turns):** Opens `/home` → navigates to `/editor` → uploads a real PNG → applies a quick look → exports PNG without dead ends or forced tour popups.
2. **Task 2 (`< 2m`, `<= 4` clicks post-OAuth):** From `/editor` with a loaded screenshot, clicks **Publish** (direct 1-click side-sheet, `<= 1` overlay), writes a caption, and schedules the post within the click budget.
3. **Task 3 (`< 60s`):** Opens **Brand** (`/library?view=brand`) inline, verifies direct brand kit creation/editing without a Settings bounce, then returns to `/editor` and opens the Brand section.
4. **Task 4 (`< 3m`):** Switches to **Launches** mode, opens `/campaigns/new`, completes Fast Launch (`<= 2` screens without mandatory Product Page configuration), and lands on the saved campaign workspace.
5. **Task 5 (`< 45s`):** Opens **Settings** (verifying `<= 12` primary nav items for solo Pro), navigates directly to **Channels** (`/settings/channels`) and **Members** (`/settings/members`), and verifies unified `⌘K` locates both destinations.

Companion static simplicity guardrails run on every PR via `clients/apps/web/test/ux-simplicity-guardrails.test.ts` and `clients/apps/web/test/analytics-consent.test.ts`.

## Privacy-safe telemetry and minimal outcome definitions

| Measure | Denominator and observation | Missing evidence |
| ------- | --------------------------- | ---------------- |
| First useful result | Eligible workspaces starting a chosen journey; first saved inspectable artifact in that journey (`first_value_reached`). | Baseline human cohort pending. Join persisted resource/audit timestamps with consented journey intent; a generation event is insufficient. |
| Time to result | Observed journey start to persisted useful result, plus assistance time. | Report observed count and missing starts; do not substitute zero. |
| Resume/recovery | Returning or fault-exposed participants; correct item and valid next action without lost/duplicate work. | Study observations first. Search clicks alone do not prove recovery. |
| Release to explicit approval | Real release-ready timestamp to first human approval of the exact artifact version. | Readiness timestamps are not yet native. Use RFC 001 ledger; retain pre-release approvals and missing timestamps separately. |
| Repeat use and audience adoption | Eligible qualified release cohort and required audiences. | RFC 001's exact approval → handoff → use chain is required. A sent post or download is not adoption. |
| Support and conversion | Help per completed journey; eligible pilot/trial cohort with known exposure and actual paid/renewal records. | Support tags and a valid cohort baseline are absent. UI changes alone cannot establish revenue causation. |

Use the consent-aware PostHog utility (`clients/apps/web/lib/analytics.ts` + `components/platform-shell/AnalyticsIdentity.tsx`) for browser telemetry:

- **Strict consent gating:** Every `identifyUser`, `trackEvent`, and `trackFunnelEvent` call is gated by `readConsent()?.analytics === true`. Consent withdrawal means missing browser observations, not failed tasks. Localhost deliberately emits no analytics, so local tests cannot prove deployed event ingestion.
- **Pseudonymous stitching, zero PII:** `AnalyticsIdentity` identifies signed-in users exclusively with opaque internal `userId` and `workspace_id` values. Never send emails, display names, source text, raw search queries, URLs with capability tokens, error bodies, or secrets to analytics. All 21 UX activation funnel events are strictly Zod-validated and scrubbed before capture.
- **Instrumented journeys:**
  - *Onboarding:* `signup_completed` → `workspace_created` → `plan_viewed` → `plan_selected` → `onboarding_path_chosen` (`audience` | `releases` | `skip`) → `onboarding_campaign_ready` → `first_value_reached`.
  - *Editor:* `editor_opened` → `media_added` → `first_export_completed` → `publish_handoff_started` → `publish_handoff_completed`.
  - *Publishing:* `social_account_connect_started` → `social_account_connect_completed` → `draft_created` → `post_scheduled_or_published`.
  - *Guidance friction:* `tour_started`, `tour_dismissed_at_step`, `readiness_card_dismissed`, `command_palette_used`, `command_palette_zero_results`.

Server audit and persisted domain records remain the authority for creation, decisions, and delivery. `onboarding_campaign_ready` is emitted when a user confirms their product brief and their first campaign spec is created/resumed for explicit review; retries and lost responses must still be reconciled against persisted creation/audit records rather than treating browser telemetry as a complete census.

## Pilot and rollout decisions

1. Complete local failure/permission/browser checks, CI simplicity guardrails, and independent feature-flow review for each slice.
2. Verify the exact deployed revision and configuration in an authorized internal workspace. Capture screenshots at phone, tablet, and desktop sizes, keyboard focus/return, 200%/400% reflow, loading, and partial failure. Record actual screen-reader and physical-touch checks separately.
3. Run the 5-task moderated baseline and post-simplification studies with 5–8 recruited participants; compare unassisted completion rate (`>= 85%` target) and median time-on-task (`>= 40%` reduction target).
4. Record each observed problem, its evidence, severity, correction, and retest result. Decide whether to continue, revise, or stop the rollout. Do not promote a changed default based only on screenshots or code tests.
5. For a selected pilot cohort, compare the same definitions at the same follow-up age. Report counts, denominator, missingness, assistance, and guardrails before setting numerical targets.

Stop rollout on silent loss, implicit approval, tenant leakage, or duplicate external effects. Revert navigation/entry changes while preserving saved records and audit history. Provider ambiguity remains `UNKNOWN_DELIVERY` until reconciled. Qualification, kits, handoff, and freshness follow RFC 002–006 gates; a study cannot waive their authorization or exact-version requirements.

## Evidence manifest template

Store one manifest with the private study/report export: metric-definition version, input hash, deployed revision/configuration, cohort definition, UTC as-of cutoff, follow-up days, scenario/task IDs, observed/missing counts, and private evidence references. For the assisted pilot, use the [offline JSONL schema/report](pilot-ledger.md) for RFC 001 slice A; do not commit customer records here. Reproduction of a synthetic report and observation of customer outcomes are separate gates.

Current decision: automated CI simplicity guardrails, consent-gated activation funnel telemetry, and the Playwright 5-task benchmark harness are implemented in `#819`; external 5–8 participant human moderation remains a manual follow-up research activity. No conversion, revenue, adoption, or human usability improvement is claimed until the moderated study is completed and logged.
