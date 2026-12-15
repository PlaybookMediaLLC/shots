Closes #815

## Summary
- **Multi-editor architecture ADR (`docs/adr/editor-studio-consolidation.md`):** Documented Screenshot Studio (`/editor`) as the flagship default editor, the shared 3-zone 56px studio header grammar (adopting `StudioHeader.tsx`), unified cloud-autosave + local-draft contract, legacy studio retirement, and the `GP-01` standalone vs in-app route boundary.
- **Inline Crop & Background Removal inside `/editor` (`AdjustSection.tsx`, `components/editor/tools/{InlineCropDialog.tsx,InlineRemoveBgButton.tsx,crop-geometry.ts,replace-main-screenshot.ts}`):**
  - Added inline **Crop** and **Remove BG** controls inside `/editor`'s `Adjust image` section with atomic `withHistoryStep` undo and slide/mockup sync so users never download, open `/create/tools/*`, and re-upload.
  - Extracted pure `crop-geometry.ts` (`resizeCropRect`, `updateCropDimension`) handling locked aspect-ratio (`16:9`, `1:1`) height/width edits and handle drags cleanly.
- **Rationalized `/create` & secondary "More studios & tools" picker (`app/[locale]/create/page.tsx`, `components/platform-hub/MoreStudiosPicker.tsx`, `components/platform-hub/StudioHomeHero.tsx`):**
  - Grouped `/create` into **Core Editors** (including `Video Studio`) vs **Quick Utilities** with crisp 1-sentence positioning.
  - Added the secondary **"More studios & tools"** picker on `StudioHomeHero.tsx` pointing to Store Screenshots, Canvas, Story Sets, Video Studio, Code Studio, Tweet Image, and quick utilities while keeping Screenshot Studio (`/editor`) as the default on drop/paste/New Visual.
- **Aligned 3-zone studio header grammar (`CanvasHeader.tsx`, `CodeStudio.tsx`, `EditorShell.tsx`, `TweetImageEditor.tsx`, `VideoStudioApp.tsx`, `StorySetEditor.tsx`):**
  - Standardized `data-studio-header` placement across Screenshot Studio, Canvas, Code Studio, Tweet Image, Video Studio, and Story Sets, and updated the Canvas E2E helper (`test/e2e/framework/controls.ts` `openCanvasTools`) for the consolidated `View` menu.
- **Deleted confirmed dead legacy editors:**
  - Removed `StoreScreenshotWorkspace.tsx`, `CodeImageEditor.tsx`, and `CodeImageEditorLoader.tsx` with zero remaining references across `clients/`.
- **Resolved `sign-in-gate.ts` / `proxy.ts` route-boundary contradiction without weakening `GP-01` (`INV-01`–`INV-05`):**
  - Aligned `lib/auth/sign-in-gate.ts`, `proxy.ts`, `lib/platform/navigation.ts`, `create/tools/[tool]/page.tsx`, and `create/tweet/page.tsx` (`STANDALONE_EDITOR_PATHS`, `STANDALONE_TOOL_PATHS`, `inAppCanonicalPath`) while preserving all authenticated workspace boundaries and strict `lib/auth/**` ESLint complexity/size budgets.
- **Preserved `UX-5` and `#832`/`#836` behavior:** Kept `StudioHeader.tsx`, `Studio`/`Launches` spine, and `UX-5` editor control consolidation intact with zero Wave 3 file collisions with `UX-9`.

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| `/create` grouped into **Core Editors** (incl. `Video Studio`) vs **Quick Utilities** | ![before create desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/04-create-desktop.png) | ![after create core vs utilities](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-7/01-create-core-vs-utilities.png) |
| Studio Home secondary **"More studios & tools"** picker (Screenshot Studio `/editor` stays default) | ![before home desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/01-home-desktop.png) | ![after studio home more studios picker](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-7/02-studio-home-more-studios-picker.png) |
| Inline **Crop** & **Remove BG** controls inside `/editor` (`Adjust image`) | ![before editor desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/03-editor-desktop.png) | ![after editor inline crop bg remove](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-7/03-editor-inline-crop-bg-remove.png) |
| Aligned 3-zone studio headers (Screenshot Studio flagship + Code Studio + Video Studio + Tweet Image) | *(inconsistent legacy studio top bars & dead legacy editors)* | ![after aligned studio headers](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-7/04-aligned-studio-headers.png) |

## Verification
- Branch: `feat/ux-7-multi-editor-architecture` @ `2400105a37` (stacked on `feat/ux-5-editor-presets-controls` `5e6a53bbe1`; 27 files changed, 1949 insertions, 2528 deletions)
- `node verification/change-impact.mjs --files ...` → PASS (`GP-01..GP-14` / `SPEC-01..SPEC-04`)
- `npm --prefix clients run build:sdk`, `npm --prefix clients run format:check`, `npx eslint --max-warnings=0` (all modified/added TS/TSX files, including strict `lib/auth/**` complexity/depth/lines/params rules), `npm --prefix clients run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/sign-in-gate.test.ts test/editor-sections.test.ts test/studio-home.test.ts test/platform-navigation.test.ts` (in `clients/apps/web`) → PASS (57/57)
- `npm --prefix clients run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14 GP / 16 INV / 4 specs / 194 protected files, Arch 2879 files / 0 violations, SMT 5/5, Agent instructions 313 files / 0 violations, Formal 4/4 + 4/4 defective controls, Integrity 103 files / 0 violations, Verification tests 23/23)
- Live authenticated browser capture verified all 4 screenshots cleanly with zero runtime errors or Next.js dev overlays; updated `test/e2e/framework/controls.ts` (`openCanvasTools`) for the consolidated Canvas `View` menu (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
