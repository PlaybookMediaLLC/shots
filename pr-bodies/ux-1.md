Closes #809

## Summary
- **Unified signed-in landing (`/` → `/home`):** Added `signedInRootTarget()` in `clients/apps/web/lib/platform/navigation.ts` and updated `app/[locale]/(editors)/page.tsx` so signed-in `/` lands on `/home` (matching brand logo and workspace switching) while preserving legacy editor bookmark query params (`?project=`, `?editor=`, `?storeProject=`, `?asset=`, `?design=`, `?template=`, `?start=`, `?fromDraft=`, `?fromCampaign=`, `?fromRelease=`, `?kit=`, `?handoff=`) to `/editor`.
- **Per-user mode & last-visited route memory:** Scoped workspace mode and per-mode route storage by `userId` (with legacy key fallback and active-user sync across unscoped consumers) in `workspace-mode-shared.ts`, `workspace-mode.ts`, `PageVisits.tsx`, and `PlatformSidebar.tsx`. Added `sanitizeModeRoute()` to reject external, retired, shared, or cross-mode paths on switch.
- **Retire/redirect redundant destinations:**
  - `/activity` → `/home`
  - `/create?view=recent` → `/library` (removed from `CREATE_LINKS`)
  - `/canvas` → `/library?type=canvas` (preserving query filters)
  - `/creative-sets` → `/library?type=story` (preserving query filters; moved `loading.tsx` to `[setId]/loading.tsx` for instant HTTP 307 redirect)
  - Updated `CREATE_TOOLS` Story Set href to canonical `/library?type=story`.
- **Create & mobile/compact-rail parity:**
  - Added `Video Studio` (`/create/video`) to `/create` so all 6 `CREATE_TOOLS` stay synced 1-to-1.
  - Added `CreateAreaNavigation.tsx` (`useVoiceSettings` + `createLinks`) on `/create` (with SSR Zod-validated default) and `/create/voice` (`alwaysIncludeVoice`); verified `/publish/batches` retains `<WorkspaceNav>`.
  - Added `mobileHeaderTitle()` / `MobileHeaderTitle` (`data-testid="mobile-header-title"`) to the `< 768px` mobile header in `PlatformSidebar.tsx`.
- **Reusable `<ShellBreadcrumb>` on deep routes (`depth >= 2`):** Created `ShellBreadcrumb.tsx`, `CampaignBreadcrumb.tsx`, and optional `Page` `breadcrumb` slot, wired across `/campaigns/[campaignId]/*`, `/releases/[releaseId]`, `/publish/batches/[batchId]`, `/create/voice`, `/create/tools/[tool]`, `/create/code`, `/create/code/[projectId]`, `/create/tweet`, and `/create/video`.
- **Preserved `#832`/`#836` behavior:** Kept the `Studio` | `Launches` dual-rail sidebar (`<= 4` mode pillars + 2 shared bottom-rail items, `Store screenshots` unpinned) and auto-collapsed compact editor rail intact.

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| Desktop Studio Home (`/` → `/home`, Studio sidebar + shared bottom rail) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after studio home](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-1/01-desktop-studio-home.png) |
| Desktop Launches Home (1-click mode switch + mode memory) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after launches home](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-1/02-desktop-launches-home.png) |
| `/create` Hub (`Video Studio` synced 1-to-1, `Recent` removed from sub-nav) | ![before create desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/04-create-desktop.png) | ![after create desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-1/03-desktop-create-video-studio.png) |
| Deep route `<ShellBreadcrumb>` (`/create/tools/crop-image`) | *(no breadcrumb)* | ![after deep breadcrumb](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-1/04-desktop-deep-breadcrumb.png) |
| Mobile `390×844` (`/create/voice` header title, breadcrumb & `Create` tabs) | ![before home mobile](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/02-home-mobile.png) | ![after mobile create voice](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-1/05-mobile-create-voice.png) |

## Verification
- Branch: `feat/ux-1-global-navigation` @ `bbc5c0800f` (26 files changed, 1052 insertions, 149 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 2 (`GP-01`, `GP-04`), `failClosed: false`
- `make verify-golden-paths` → PASS (23/23 tests, 0 violations)
- `npm run build:sdk`, `npm run format:check`, `eslint --max-warnings=0` (all changed files), `tsgo --noEmit`, `@shots/collab-server` `tsc --noEmit` → PASS (0 errors, 0 warnings)
- Impacted & boundary unit suites (17 suites incl. `platform-navigation.test.ts`, `studio-home.test.ts`, `voice.test.ts`, `product-tour.test.ts`, `docs-coverage.test.ts`, `sign-in-gate.test.ts`, `web-database-boundary.test.ts`, `api-platform-boundary.test.ts`) → PASS (139/139); independent verifier re-ran `platform-navigation.test.ts` + `studio-home.test.ts` → PASS (43/43)
- `npm run test:server` → PASS (138/138)
- Live authenticated Playwright browser verification against local Next.js server: verified `/` → `/home`, `/activity` → `/home`, `/create?view=recent` → `/library`, `/canvas` → `/library?type=canvas`, `/creative-sets` → `/library?type=story`, deep `<ShellBreadcrumb>`, and mobile header + `/create/voice` sub-nav; updated `clients/apps/web/test/e2e/navigation-wayfinding.spec.ts` (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
