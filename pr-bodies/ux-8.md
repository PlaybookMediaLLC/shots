Closes #816

## Summary
- **Strictly opt-in `ProductTour`:** `PlatformShell` now passes `autoStart={false}`, `ProductTour` defaults `autoStart = false` and removes the `onInteractOutside` modal lock so clicking outside dismisses cleanly via `onOpenChange`, and `PRODUCT_TOURS` removes `autoStart: true` while trimming the tour to 11 concise steps across `Studio` and `Launches` (including Releases & Campaigns).
- **Calm Day-1 `/home` (`<= 1` prompt):**
  - Suppressed `QueueNudge` on day 1 when 0 social accounts are connected (`app/[locale]/home/page.tsx` and `QueueNudge.tsx`).
  - Replaced the lingering `fixed z-50` `OnboardingProgressCard` with a compact non-blocking status pill (`z-30`), a one-time `sonner` toast on completion, a 15-second auto-clear (`SHOW_FINISHED_MS = 15_000`), and plain-English glossary copy (`Setting up your product brief` / `Product brief ready`, zero internal `"enrichment"` jargon).
  - Kept `NeedsAttention` hidden on `/home` when 0 notifications exist (`NotificationFeed` reports item count).
  - Updated `RecentWork`, `HomeWorkspace`, and `StudioHomeHero` so first-run workspaces see a single calm, dismissible, mode-matched `"Get started"` next-step module (Studio vs Launches) without stacking the 5-card starter grid or competing empty-work CTAs/filters.
- **Streamlined Onboarding Sequence:**
  - `OnboardingForm` preserves PR `#832`'s `"Edit URL"` slug disclosure and replaces the 12-pill `RadioGroup` attribution survey with a single optional compact `@/components/ui` `<Select>`.
  - `onboarding/plan/page.tsx` removes stale `"Starter Free Sandbox"` comment while preserving the paid-only plan model.
  - `OnboardingProduct` persists workspace mode default (`studio` vs `launches`), sends `Open Studio` to calm `/home`, and exposes `Connect GitHub` + `Skip to Publish →` in Launches mode.
  - `PostsWorkspace` (`AudienceOnboardingCard`) upgrades `/publish?onboarding=audience` with a prominent 1-click **"Connect X, LinkedIn, or Bluesky to start publishing"** card using `ConnectionLauncher` (preserving `canManageSets` RBAC).
- **Preserved `#832`/`#836` behavior:** Retained `"Edit URL"` slug disclosure, `Studio`/`Launches` onboarding mode switcher, `StudioHomeHero`, and `onboarding=audience` query handling.

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| Step 1 `/onboarding` (hidden slug + compact `<Select>` attribution) | ![before onboarding](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/08-onboarding-desktop.png) | ![after onboarding form](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-8/01-onboarding-form.png) |
| Step 3 `/onboarding/product` (`Studio`/`Launches` switcher + `Connect GitHub` + `Skip to Publish →`) | *(legacy product step)* | ![after onboarding product](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-8/02-onboarding-product.png) |
| First-run `/home` — Studio mode (`<= 1` calm next-step card, `tourCount=0`, `queueNudgeCount=0`) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after home studio first run](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-8/03-home-studio-first-run.png) |
| First-run `/home` — Launches mode (`<= 1` mode-matched calm next-step card, `tourCount=0`) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after home launches first run](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-8/04-home-launches-first-run.png) |
| `/publish?onboarding=audience` (1-click Connect X / LinkedIn / Bluesky card) | *(no 1-click connect card)* | ![after publish onboarding audience](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-8/05-publish-onboarding-audience.png) |

## Verification
- Branch: `feat/ux-8-onboarding-calm-home` @ `39a8fdb264` (23 files changed, 1235 insertions, 413 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 1, `failClosed: false`
- `make verify-golden-paths` → PASS (23/23 tests, 0 violations)
- `npm run format:check`, `eslint --max-warnings=0` (all 23 changed files), `npm run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- Full web unit test suite (independently executed by verifier) → PASS (2,099/2,099, 0 fail, 0 skipped; UX-8 suites `product-tour.test.ts`, `onboarding-ux.test.ts`, `studio-home.test.ts`, `onboarding-product.test.ts` 36/36)
- `npm run test:server` → PASS (138/138)
- Live authenticated browser capture verified all 5 screens (`tourCount=0`, `queueNudgeCount=0`, `nextStepCount=1`, `bannerCount=1`); updated Playwright specs `onboarding.spec.ts`, `onboarding-product.spec.ts`, `onboarding-agent.spec.ts`, and `product-tour.spec.ts` (full Docker Playwright E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
