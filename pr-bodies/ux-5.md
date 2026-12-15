Closes #813

## Summary
- **Collapsed 5 competing Presets/Themes systems into 2 clear concepts (`Templates & Looks` vs `Saved Styles`):**
  - Deleted duplicate `ScreenshotDesignSection.tsx` (`Design Themes`) and folded unique looks (`Vibrant Glass`, `Vintage`, `Polaroid`) into `QuickTemplatesSection.tsx` (`Templates & Looks`) using canonical `cyan_magenta` instead of raw duplicate CSS gradients and wrapping preset application in `withHistoryStep`.
  - Clearly distinguished `Visual brand kits` (`Workspace Brand` badge) vs `My presets` (`Personal Presets` badge) with a non-truncating sub-row badge layout in `SectionWrapper.tsx`.
- **One canonical home per editor property (Left = *Add / Choose*, Right = *Inspect / Tune*):**
  - **Scale & 3D separation:** Moved `ScaleSlider` (`imageScale`) out of `BorderSection.tsx` into unified `Size & Position` (`ImagePositionSection.tsx`) in `Right > Edit`; stripped competing `Zoom` / `Scale` / duplicate 9-point snap pad from `Right > 3D` (`transform-motion-controls.tsx`), leaving `3D` strictly for tilt/perspective/camera layout presets.
  - **Mesh gradients deduplication:** Removed duplicate `meshGradients` rendering from `BackgroundEffectsSection.tsx` (single canonical source in `BackgroundSection.tsx`).
  - **Assets & Layer Stack separation:** Moved `3D Objects` and the single `"Upload image or sticker"` flow (`DEFAULT_OVERLAY_SIZE = 200`) out of `DepthSection.tsx` into `ImageOverlaySection.tsx` (`Design > Assets & Stickers`); kept `DepthSection.tsx` strictly for layer ordering with a single reorder toolbar (`data-layer-reorder-toolbar="true"`).
  - **Unified Blur/Redact & single Inspector render:** Unified blur/redact labels and strength bounds (`BLUR_REGION_STYLES` `Pixelate`/`Blur`, `BLUR_REGION_STRENGTH` `2..30`) across `AnnotateSection.tsx`, `RedactSection.tsx`, and `SelectionInspector.tsx`, and stopped double-rendering `<AnnotateSection defaultOpen />` inside `SelectionInspector.tsx` via focused `<AnnotationProperties />`.
  - **Canonical platform size naming:** Consolidated platform size names onto shared `PLATFORM_SIZE_LABELS` (`X post`, `X banner`, etc.) in `lib/export/sizes.ts`, consumed by `lib/constants/aspect-ratios.ts`, `aspect-ratio-picker.tsx`, and `QuickTemplatesSection.tsx`.
  - **Immediate 1-click Frame apply:** Removed 2-step `browsing` click state in `FrameSection.tsx` so clicking a frame applies immediately inside `withHistoryStep` (1-step Undo).
- **Unified Animation UX (`lib/animation/motion-presets.ts`, `MotionPanel.tsx`, `TimelineEditor.tsx`, `TimelineControls.tsx`):**
  - Added curated `Motion presets` in `MotionPanel` populating standard `state.motion` keyframe tracks; hid empty legacy `AnimationTrack` (`state.animationClips`) in `TimelineEditor`; unified `TimelineControls` `Clear animations` to clear both `motion` and any legacy `animationClips` in one undoable step.
- **Tests & E2E coverage:** Expanded `editor-sections.test.ts`, `presets.test.ts`, and `motion.test.ts`, plus updated Playwright specs (`editor-ux.spec.ts`, `editor-export.spec.ts`, `editor-live-regressions.spec.ts`, `frames.spec.ts`).
- **Preserved `UX-4` and `#832`/`#836` behavior:** Kept collapsed-by-default `SectionWrapper`, calm empty canvas (`<= 20`), curated `BG` tab, docked AI slot, and 16px scale intact with zero Wave 2 source collisions (`ux-3` / `ux-6` files untouched).

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| Left `Design` tab (`Templates & Looks`, `[Workspace Brand]` vs `[Personal Presets]`, `Assets & Stickers` with `3D Objects`) | ![before editor desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/03-editor-desktop.png) | ![after design consolidated presets](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-5/01-design-consolidated-presets.png) |
| `Layers` tab (single reorder toolbar `↑ ↓ Front Back`, zero `3D Objects` / upload duplication) | *(dual reorder button rows + embedded `3D Objects` & upload)* | ![after layers single toolbar](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-5/02-layers-single-toolbar.png) |
| `Right > Edit` (`Size & Position` with `Scale` + 9-point pad, `Border` without `Scale`) vs `Right > 3D` (`3D Tilt` + `Rotation` + `Layout Presets` only) | *(split `Scale` in `Border` + competing `Zoom`/`Scale`/9-point pad in `3D`)* | ![after edit size position vs 3d](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-5/03-edit-size-position-vs-3d.png) |
| Unified `Motion` presets & `TimelineEditor` (standard keyframe tracks, hidden empty legacy track, single `Clear animations`) | *(competing legacy `animationClips` row + duplicate clear)* | ![after unified motion timeline](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-5/04-unified-motion-timeline.png) |

## Verification
- Branch: `feat/ux-5-editor-presets-controls` @ `5e6a53bbe1` (stacked on `feat/ux-4-editor-declutter` `f9f72723ab`; 32 files changed, 1118 insertions, 1018 deletions)
- `node verification/change-impact.mjs --files ...` → PASS
- `npm run build:sdk`, `npm run format:check`, `eslint --max-warnings=0` (all 31 modified/added TS/TSX files), `npm run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/editor-sections.test.ts test/presets.test.ts test/motion.test.ts` (in `clients/apps/web`) → PASS (31/31)
- `npm run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14 GP / 16 invariants, Arch 2878 files / 0 violations, SMT 5/5, Agent instructions 313 files / 0 violations, Formal 4/4 + 4/4 defective controls, Integrity 103 files / 0 violations, Self-tests 23/23)
- Live authenticated browser capture on `/en/editor` verified all 4 screens; updated `editor-ux.spec.ts`, `editor-export.spec.ts`, `editor-live-regressions.spec.ts`, and `frames.spec.ts` (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
