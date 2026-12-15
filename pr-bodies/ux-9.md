Closes #817

## Summary
- **Compressed `Screenshot → Social Post` to `<= 4` clicks & `<= 1` overlay (`PublishButton.tsx`, `lib/platform/publish-handoff.ts`, `PublishWorkspace.tsx`, `composer/{platforms,WriteComposer,schedule}.tsx`, `lib/platform/incoming-media.ts`):**
  - Added `shouldOpenPublishDirectly` so clicking `Publish` (or `Export → PNG → Use in post`) opens the Publish side-sheet in 1 click for single still screenshots (even when stored as 1 slide by `importImages`), while keeping the format choice popover for multi-slide/animated designs (`slides.length > 1 || timeline.tracks.length > 0 || animationClips.length > 0 || hasMotionContent`), explicit video/GIF handoffs (`preferredKind`), and existing drafts.
  - Converted `PublishWorkspace.tsx` from a heavy `90vw` modal into a clean right-anchored side-sheet (`data-layout="side-sheet"`) leaving the editor visible on the left.
  - Added `InlineConnectBanner` inside `composer/platforms.tsx` + `waitForIncomingMedia` in `WriteComposer.tsx` so workspaces with 0 connected social accounts get 1-click Connect X / LinkedIn / Bluesky directly in the composer while awaiting pending screenshot upload and flushing the draft across OAuth return.
  - Added `InlinePublishConfirm` + `ScheduleDock` `onPublishNow` in `composer/schedule.tsx` for inline solo publish/schedule confirmation (eliminating the 3rd stacked `PublishReview` modal for solo workspaces without team approval).
- **Unified `Publish → Calendar` (`PlanWorkspace.tsx`, `lib/plan/calendar.ts`, `app/[locale]/campaigns/deliveries/page.tsx`):**
  - Added `All` / `Freeform` / `Campaigns` source filter with live totals (`calendarSourceCounts`), distinctively badged Campaign-originated posts with clickable `Campaign · <title> →` links, and preserved keyboard focus on the interactive card button inside `DayList` when expanding `"N more"`.
  - Replaced the split-brain disclaimer in `campaigns/deliveries/page.tsx` with unified Calendar copy and direct navigation.
- **Added 2-step `/campaigns/new` Fast Launch (`CampaignSetupForm.tsx`, `app/[locale]/campaigns/new/page.tsx`, `lib/campaigns/fast-launch.ts`):**
  - Enabled solo/small teams to generate and review a release campaign Launch Kit in `<= 2` screens (Step 1 Brief + Target channels → Step 2 editable Launch Kit review with direct `Open <channel> in Publish` & `View unified Calendar` links) with zero mandatory `ProductSurface` setup, while preserving classic `Create campaign`.
- **Replaced `Automate` clutter with a single linear wizard (`AutomateOverview.tsx`, `WorkflowSetup.tsx`, `lib/workflows/wizard.ts`):**
  - Replaced the 6-row `"None yet"` summary table and duplicate setup checklist with one linear 3-step guided wizard (`1. Connect repo → 2. Choose trigger & template → 3. Turn on`) plus a collapsed `More tools & run history` disclosure (auto-expanding on connection read errors), keeping `WorkflowSetup` on `/workflows` as a compact banner linking to the single wizard.
- **Tests & E2E coverage:** Added `test/ux-9-streamlined-workflows.test.ts` and updated Playwright specs (`editor-publish.spec.ts`, `editor-export.spec.ts`, `plan-analyze.spec.ts`, `campaign-workflow.spec.ts`, `release-automation.spec.ts`).
- **Preserved `UX-4`, `UX-6`, and `#832`/`#836` behavior:** Kept `PublishButtonHandle`, 3 unmistakable output verbs (`Share`, `Publish`, `Export`), `Save to Library`, and `Create share link` intact with zero Wave 3 file collisions with `UX-7`.

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| `/editor` → 1-click `Publish` side-sheet with inline channel selection & 1-click Connect X/LinkedIn/Bluesky banner | ![before editor desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/03-editor-desktop.png) | ![after publish sidesheet connect](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-9/01-publish-sidesheet-connect.png) |
| `Publish → Calendar` unified view (`All` / `Freeform` / `Campaigns` filter + badged Campaign links) | *(split-brain disclaimer & unbadged campaign posts)* | ![after calendar unified campaigns](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-9/02-calendar-unified-campaigns.png) |
| `/campaigns/new` 2-step **Fast Launch** (no mandatory `ProductSurface` setup) | *(mandatory multi-step ProductSurface setup)* | ![after campaigns fast launch](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-9/03-campaigns-fast-launch.png) |
| Linear 3-step `Automate` setup wizard replacing 6-row `"None yet"` table + duplicate checklist | *(6-row `"None yet"` table + duplicate checklist)* | ![after automate linear wizard](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-9/04-automate-linear-wizard.png) |

## Verification
- Branch: `feat/ux-9-streamlined-workflows` @ `4191d0f20b` (stacked on `feat/ux-6-editor-output-flows` `29fc93444c`; 22 files changed, 1785 insertions, 238 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 1 (27 transitive files, 0 golden-path violations)
- `npm --prefix clients run build:sdk`, `npm --prefix clients run format:check`, `npx eslint --max-warnings=0` (all changed/added TS/TSX files), `npm --prefix clients run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/ux-9-streamlined-workflows.test.ts test/publish-handoff.test.ts test/plan-analyze.test.ts test/calendar-day.test.ts test/workflow-contracts.test.ts test/campaign-status.test.ts test/campaign-qa-regressions.test.ts` (in `clients/apps/web`) → PASS (89/89)
- `npm --prefix clients run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14 GP / 16 INV / 4 specs / 194 protected files, Arch 2879 files / 0 violations, SMT 5/5, Agent instructions 313 files / 0 violations, Formal 4/4 + 4/4 defective controls, Integrity 103 files / 0 violations, Verification tests 23/23)
- Live authenticated browser capture verified all 4 screenshots cleanly with zero runtime errors or Next.js dev overlays; updated `editor-publish.spec.ts`, `editor-export.spec.ts`, `plan-analyze.spec.ts`, `campaign-workflow.spec.ts`, and `release-automation.spec.ts` (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
