Closes #810

## Summary
- **Canonical product glossary (`docs/product/glossary.md`):** Established the 1-to-1 product noun map (`Account`, `Appearance`, `Product brief`, `Product page`, `Publishing profile`, `Visual brand kit`, `Brand voice`, `Voice memos`, `Share link` / `Create share link` → `Link ready`, `Publish` / `Post`, `Save to Library`, `Library`), output verb separation, single editable Brand home contract, and forbidden internal/infrastructure terms table.
- **Resolved label collisions & removed internal jargon:**
  - `AccountMenu.tsx`: Renamed `/settings/account` from `Profile` → `Account` and `/settings/appearance` from `Preferences` → `Appearance`.
  - `ShareDialog.tsx`: Renamed `"Publish link"` → `"Create share link"`, `"Publishing…"` → `"Creating link…"`, `"Published"` → `"Link ready"`, and removed `"Publishes this design"` / `"Publishing failed"` wording.
  - `SaveToWorkspaceButton.tsx` & `WorkspaceAssets.tsx`: Renamed `"Save to workspace"` → `"Save to Library"` with toast `"Saved to Library"` (`Open Library`) and `"Could not save to Library"`.
  - `WorkspaceReadinessCard.tsx`: Exported plain-English `WORKSPACE_SETUP_PROMPT` using `"product brief"` (zero `"product profile"` or `inspectWorkspaceSetup`).
  - `workflow-ui.tsx` & `components/write/composer/pinterest-options.tsx`: Replaced `"social set"` → `"publishing profile"` and `"Event enrichment was still pending"` → `"Release details are still loading"`.
  - `lib/ai/models/tiers.ts` & `components/campaign-copilot/CopilotLaunchers.tsx`: Removed `"assistant surface"` / `"surface slug"` from user-facing descriptions and prompts.
  - `BrandAssets.tsx`: Preserved PR `#832` inline `BrandKitDialog` create/edit/delete; clarified inline description and added a direct `Product brief` (`/settings/product`) link alongside `Brand settings` (`/settings/brand-kit`) with zero read-only Settings bounce.
- **Automated glossary enforcement:** Added `clients/apps/web/test/vocabulary-glossary.test.ts` (9 AST/runtime tests enforcing canonical labels and zero forbidden internal identifiers across UX-2 files + `navigation.ts` + `settings-sections.ts`) and updated stale copy assertions in `test/e2e/{link-preview,share-links,typefully-media-handoff,workflow-safe-publishing}.spec.ts`.
- **Preserved `#832`/`#836` behavior:** Kept inline Brand Kit editing and zero Wave 1 file collisions (zero Settings, `OnboardingProgressCard`, `PlatformSidebar`, or `EditorHeader` edits).

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| `AccountMenu` dropdown (`Account` & `Appearance` replacing `Profile` / `Preferences`) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after account menu](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-2/01-account-menu.png) |
| `ShareDialog` (`Create share link` replacing `Publish link`) | *(legacy `Publish link` label)* | ![after share dialog create](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-2/02-share-dialog-create.png) |
| `ShareDialog` ready state (`Link ready` replacing `Published`) | *(legacy `Published` badge)* | ![after share dialog ready](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-2/03-share-dialog-ready.png) |
| `Export` popover (`Save to Library` replacing `Save to workspace`) | ![before editor desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/03-editor-desktop.png) | ![after export save to library](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-2/04-export-save-to-library.png) |
| `/library?view=brand` (inline-editable Brand Kits + direct `Product brief` link, zero Settings bounce) | ![before library brand](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/05-library-brand-desktop.png) | ![after brand inline home](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-2/05-brand-inline-home.png) |

## Verification
- Branch: `feat/ux-2-product-vocabulary` @ `65153db676` (16 files changed, 373 insertions, 33 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 2 (16 files, 13 golden paths)
- `npm run build:sdk`, `npm run format:check`, `eslint --max-warnings=0` (all 15 changed/added TS/TSX files), `npm run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/vocabulary-glossary.test.ts test/brand-assets.test.ts` (in `clients/apps/web`) → PASS (12/12)
- `npm run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14/16/4/15/194, Arch 2878 files 0 violations, SMT 5/5, Agent instructions 313/0, Formal 4/4 + 4/4 defective, Integrity 103/0, Self-tests 23/23)
- Live authenticated browser capture verified all 5 screens; updated Playwright E2E specs (`link-preview`, `share-links`, `typefully-media-handoff`, `workflow-safe-publishing`) (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
