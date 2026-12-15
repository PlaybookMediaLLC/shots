Closes #814

## Summary
- **Retired legacy `ExportSlideshowDialog`:** Deleted `clients/apps/web/lib/export-slideshow-dialog.tsx` and removed its dynamic import, `More (⋯)` `Export video…` entry, and dialog render from `EditorHeader.tsx`. Added `resolveInitialExportFormat()` (`lib/export/export-settings.ts`) and `preferAnimated` on `ExportPanel.tsx` so opening Export from Timeline/preview/Motion auto-selects `MP4` unless an animated format is already active.
- **Standardized right header on 3 unmistakable output verbs (`Share`, `Publish`, `Export`):**
  1. **`Share` (`ShareDialog.tsx`):** Aligned with UX-2 canonical glossary (`Create share link`, `Creating link…`, `Link ready`; removed `"Publish link"` and `"Publishes this design"` wording).
  2. **`Publish` (`PublishButton.tsx`):** Preserved visible `"Publish"` label at `>= 1024px` and exposed imperative `PublishButtonHandle.open(preferredKind?)`; converged `ExportPanel.tsx`'s `"Use in post"` action via `onUseInPost` + `publishKindForExport()` (`lib/platform/publish-handoff.ts`) onto the single canonical Publish flow instead of the divergent `PrepareScreenshotPost` modal.
  3. **`Export` (`EditorHeader.tsx`, `ExportPanel.tsx`, `SaveToWorkspaceButton.tsx`):** Removed the redundant `"Embed or share a link"` (`embed` prop) button from `ExportPanel` and aligned workspace saves to `"Save to Library"` / `"Saved to Library"` / `"Open Library"`.
- **Quiet inline autosave status (`ProjectMenu.tsx`, `lib/projects/schema.ts`):** Added `inlineProjectSaveStatus()` and `data-testid="project-inline-status"` inside the left project pill so editable project state (`Local draft`, `Saved`, `Saving…`, `Opening…`, `Not saved`, `Conflict`) stays clearly distinct from rendered asset export.
- **Tests & E2E coverage:** Added/expanded unit tests (`export-files.test.ts`, `project-session.test.ts`, `publish-handoff.test.ts`) and updated 9 Playwright E2E specs (`editor-export`, `editor-publish`, `editor-qa-regressions`, `export-batch`, `link-preview`, `motion`, `share-links`, `typefully-media-handoff`, `workflow-safe-publishing`).
- **Preserved `UX-4` and `#832`/`#836` behavior:** Kept `EditorHeader <= 10` controls, consolidated `View` menu, and visible `"Publish"` label at `>= 1024px` with zero Wave 2 file collisions (`ux-3` / `ux-5` untouched).

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| Right header at `1280×800` (3 non-overlapping verbs `Share`, `Publish`, `Export`; `ExportSlideshowDialog` retired) | ![before editor desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/03-editor-desktop.png) | ![after editor header 3 verbs](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-6/01-editor-header-3-verbs-1280.png) |
| Unified `Export` popover (`Save to Library` + converged `Use in post`, zero duplicate `Embed or share a link`) | *(legacy `Export` popover with `Embed or share a link` + divergent `PrepareScreenshotPost`)* | ![after export popover unified](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-6/02-export-popover-unified.png) |
| Left project pill inline autosave status (`Local draft` / `Saved` / `Saving…`) | *(project pill without inline autosave status)* | ![after project pill autosave status](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-6/03-project-pill-autosave-status.png) |
| `Share` dialog (`Create share link` / `Link ready` aligned with UX-2 glossary) | *(legacy `Publish link` label)* | ![after share dialog link](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-6/04-share-dialog-link.png) |

## Verification
- Branch: `feat/ux-6-editor-output-flows` @ `29fc93444c` (stacked on `feat/ux-4-editor-declutter` `f9f72723ab`; 22 files changed, 411 insertions, 534 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 1 (`failClosed: false`, 0 affected golden paths)
- `npm run build:sdk`, `npm run format:check`, `eslint --max-warnings=0` (all 21 modified TS/TSX files), `npm run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/export-files.test.ts test/project-session.test.ts test/publish-handoff.test.ts` (in `clients/apps/web`) → PASS (35/35)
- `npm run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14 GP / 16 invariants, Arch 2877 files / 0 violations, SMT 5/5, Formal 4/4 + 4/4 defective controls, Integrity 103 files / 0 violations, Self-tests 23/23)
- Live authenticated browser capture on `/en/editor` (`1280×800` @ 2×) verified all 4 screens; updated 9 Playwright E2E specs (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
