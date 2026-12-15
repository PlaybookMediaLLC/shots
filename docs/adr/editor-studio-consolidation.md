# ADR: Editor & Studio Consolidation Architecture

- **Status:** Accepted
- **Date:** 2026-12-14
- **Tracking:** Milestone 4 — UX-7 (`#815`), Master Plan `#820`
- **Related ADRs:** [ADR-0001](0001-one-canonical-owner.md), [ADR-0002](0002-explicit-architectural-boundaries.md), [ADR-0007](0007-authorization-at-trusted-boundaries.md)

## Context

Shots grew to ship eight separate editors and workspaces alongside seven standalone browser utilities and twelve format converters, each with divergent top bars, incompatible persistence models, and disconnected utilities:

- **Divergent chrome:** Screenshot Studio (`EditorHeader.tsx`), Store Screenshots (`StudioHeader.tsx`), Canvas (`CanvasHeader.tsx`), Story Sets (`StorySetEditor.tsx`), Code Studio (`CodeStudio.tsx`), Tweet Image (`TweetImageEditor.tsx`), and Video Studio (`VideoStudioApp.tsx`) each placed rename, undo/redo, view toggles, save status, share, publish, and export in different positions.
- **Opaque persistence:** Canvas and Story Sets autosave to the workspace, Store Screenshots defaults to IndexedDB with optional workspace sync, Code Studio splits browser drafts from saved projects, Tweet Image relies silently on the URL hash, and Video Studio operates on local browser media.
- **Disconnected essentials:** Routine screenshot preparation (**Crop** and **Remove background**) lived exclusively under `/create/tools/*`, forcing users to download, leave `/editor`, process, and re-upload.
- **Dead legacy code & route policy drift:** Unused `StoreScreenshotWorkspace.tsx`, `CodeImageEditor.tsx`, and `CodeImageEditorLoader.tsx` remained alongside their replacements, while stale code comments claimed standalone tool routes (`/<slug>`) stayed "public for search" despite `lib/auth/sign-in-gate.ts` and `proxy.ts` enforcing sign-in + paid workspace access (`GP-01`).

## Decision

### 1. Flagship Default Editor and Clear Workspace Boundaries

Screenshot Studio (`/editor`) is the single flagship default editor when a user drops or pastes an image, captures a URL, or chooses **New Visual**. Secondary studios are unpinned from the primary sidebar and grouped behind **Create** (`/create`) and the secondary **"More studios & tools"** picker on Studio Home (`StudioHomeHero.tsx`).

| Workspace | Canonical Route | Positioning (1-sentence boundary) | Primary Persistence |
| --- | --- | --- | --- |
| **Screenshot Studio** *(Default)* | `/editor` | Frame a single screenshot with backgrounds, device mockups, annotations, inline crop/background removal, and motion. | Workspace project autosave + local draft |
| **Store Screenshots** | `/create/store` | Prepare multi-device, multi-locale App Store and Google Play listing sets with store compliance checks. | IndexedDB local draft + optional workspace sync |
| **Canvas** | `/canvas/new`, `/canvas/[canvasId]` | Lay out multiple editable artboards side by side with live collaboration for campaign visual systems. | Workspace cloud autosave + offline recovery |
| **Story Sets** | `/creative-sets/[setId]` | Keep one shared launch message synced across multiple output formats, with one-click handoff to Canvas. | Workspace cloud autosave + offline recovery |
| **Video Studio** | `/create/video` | Reframe, caption, and repurpose product videos into destination-ready social variants in the browser (FFmpeg WASM). | Local browser session + Save to Library |
| **Code Studio** | `/create/code`, `/create/code/[projectId]` | Turn code snippets, diffs, or pull requests into styled slides, carousels, or walkthrough videos. | Local draft → workspace cloud autosave |
| **Tweet Image** *(Quick Utility)* | `/create/tweet` | Turn any X post link into a clean, shareable image card. | Explicit URL draft + Export / Publish |
| **Quick Utilities** | `/create/tools/[tool]` | Browser-only batch utilities (Compress, Convert, Resize, Crop, Rotate, Remove background, Compress video); nothing is uploaded. | Stateless browser processing |

### 2. Shared Studio Header Grammar (Adopting `StudioHeader.tsx`)

All studios adopt the three-zone 56px (`min-h-14`) header grammar established by `components/store-screenshots/studio/StudioHeader.tsx` and `components/editor/EditorHeader.tsx`:

```text
+---------------------------------------------------------------------------------------------------+
| LEFT: Nav/Home · Document Name (inline rename) · Save status [role="status"]                      |
| CENTER: Undo (⌘Z) · Redo (⇧⌘Z) · [Context selector] · View menu (canvas aids / panels / shortcuts)|
| RIGHT: [Workflow tools: Brand / Checks / Campaign] · Share · Publish · Export (primary CTA)       |
+---------------------------------------------------------------------------------------------------+
```

Rules for every studio header:
1. **Left zone:** Back/Home link, inline renameable project title, and an accessible `role="status"` persistence badge (`Saved`, `Saved to workspace`, `Saving…`, `Local draft`, `URL draft`, `Offline`, `Save conflict`).
2. **Center zone:** History controls (`Undo`, `Redo` where applicable) followed by a consolidated `View` dropdown for panel visibility, canvas aids, and keyboard shortcuts—never scattering toggles across floating pills.
3. **Right zone:** Optional studio-specific secondary actions (`Brand`, `Checks`, `Import`, `Campaign`) followed by the three consistent output verbs in fixed left-to-right order: **Share** (link/embed), **Publish** (draft/post handoff), and **Export** (primary download / Save to Library action).

### 3. Unified Cloud-Autosave + Local-Draft Contract

Every editor MUST make its persistence scope explicit in the header `role="status"` indicator:
- **Cloud-synced documents** (`Screenshot Studio` saved projects, `Canvas`, `Story Sets`, saved `Code Studio`, synced `Store Screenshots`): debounced workspace autosave with optimistic revision conflict resolution, `beforeunload` / link-navigation guards, and explicit `Offline` local recovery.
- **Local-only sessions** (unsaved `/editor` draft, `Code Studio` draft, browser-only `Store Screenshots`, `Tweet Image` URL draft, `Video Studio` source session): clearly labeled (`Local draft`, `Saved on this browser`, `URL draft`, or `Local session · Preserves original`) with an unmistakable one-click path to **Save to Library**, **Save to workspace**, or **Export**.

### 4. Inline Essentials Inside Screenshot Studio

High-frequency preprocessing utilities are wired directly into `/editor` (`AdjustSection.tsx`) rather than forcing a download → `/create/tools/*` → re-upload loop:
- **Inline Crop (`components/editor/tools/InlineCropDialog.tsx`):** Reuses `lib/image-tools` (`clampCropRect`, `applyCropAspectRatio`, `centeredCropForRatio`, `processFile`) to crop the active screenshot at full resolution inside a dialog with aspect ratio presets and drag handles.
- **Inline Background Removal (`components/editor/tools/InlineRemoveBgButton.tsx`):** Reuses `lib/background-removal` (`backgroundRemover`) on-device via WebGPU/WASM with live progress and cancellation.
- **Atomic History & Sync (`components/editor/tools/replace-main-screenshot.ts`):** Both tools commit the replacement PNG inside `withHistoryStep(...)` and keep `uploadedImageUrl`, active slide, and linked device mockup screens synchronized so `⌘Z` cleanly restores the original screenshot.

### 5. Dead Legacy Retirement & Auth Route Policy (`GP-01`)

- **Retired dead editors:** `components/store-screenshots/StoreScreenshotWorkspace.tsx`, `components/code-image/CodeImageEditor.tsx`, and `components/code-image/CodeImageEditorLoader.tsx` have zero external callers and are deleted.
- **Resolved `sign-in-gate.ts` / `proxy.ts` boundary:**
  - Public SEO discovery lives on `/tools` (the tools hub), `/features/*`, `/compare/*`, `/guides/*`, `/landing`, `/pricing`, and `/docs`.
  - Standalone interactive editor paths (`STANDALONE_EDITOR_PATHS`: `/code`, `/tweet`, `/store-screenshots`) and standalone utility/converter paths (`STANDALONE_TOOL_PATHS`: `/compress-video`, `/remove-background`, `/mockup-generator`, plus every `TOOL_SLUGS` image tool) are intentionally gated by `SIGNED_IN_PATHS` in `lib/auth/sign-in-gate.ts` via `proxy.ts` (`GP-01`) and excluded from `app/sitemap.ts`.
  - Signed-in workspace navigation routes users to the canonical in-app shell destinations (`/create/code`, `/create/tweet`, `/create/store`, `/create/video`, `/create/tools/<slug>`), which enforce `requirePaidPageAccess` without weakening `INV-01`–`INV-05`.

## Consequences

- **Positive:** Users can select the right editor on `/create` or Studio Home in `<= 5 seconds`, keep Screenshot Studio as the calm default, crop or cut out screenshots without leaving `/editor`, and encounter predictable header placement and save status across every studio.
- **Trade-offs:** Keeping Store Screenshots, Canvas, Story Sets, Code Studio, and Video Studio as specialized workspaces preserves deep domain capabilities (store localization checks, real-time collaborative artboards, FFmpeg multi-variant video rendering) while unifying chrome and persistence vocabulary instead of collapsing everything into one monolithic editor.
- **Verification:** Enforced by `test/sign-in-gate.test.ts`, `test/editor-sections.test.ts`, `test/studio-home.test.ts`, `test/platform-navigation.test.ts`, and `make verify-golden-paths`.
