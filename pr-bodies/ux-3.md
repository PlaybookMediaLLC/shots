Closes #811

## Summary
- **Unified `⌘K` / `Ctrl+K` command palette (`lib/platform/palette-context.ts`, `ShellActions.tsx`, `CommandPalette.tsx`, `WriteFrame.tsx`):** Removed the `shots:search-write` hijack so pressing `⌘K` / `Ctrl+K` opens the exact same `ShellSearch` (`data-testid="shell-search-dialog"`) on every signed-in route including `/publish` and `/editor` (preserving Slate link-edit when text is selected). `WritePaletteContext` registers Publish's active-draft, quick-draft, editor, tag, and profile actions into `palette-context.ts` so they appear at the top of `ShellSearch` while preserving global pages, tools, settings, and workspace search without duplicating global commands.
- **Dynamic creation-tool, area & settings indexing (`palette-pages.ts`):** Derived palette targets dynamically from `CREATE_TOOLS`, `IN_APP_TOOLS`, `Tweet image`, `AREA_LINKS` / `createLinks` / `publishLinks` / `campaignLinks` / `automateLinks`, and `partitionSettingsNav()` (filtered by `canManage`, `canManageBilling`, `paidPlan`, `draftsEnabled`, `founderHubConnected`, and `voiceNotes`), deduplicating `Store screenshots` and adding task synonyms (`video`, `code`, `tweet`, `crop`, `remove background`, `canvas`, `story set`, `app store`, `brand colors`, `connect account`, `schedule`) matching in `<= 2` keystrokes.
- **Mobile top header 1-tap Search (`PlatformSidebar.tsx`):** Mounted `<SearchButton testId="mobile-header-search" />` alongside UX-1's `<MobileHeaderTitle />` and passed `canManageBilling` and `userId` into `ShellSearch`.
- **Standardized `<Page> · <Area>` document titles:** Aligned metadata across `/create/*` (`create/page.tsx`, `code`, `code/[projectId]`, `tools/[tool]`, `tweet`, `video`), `/publish/digest`, and `/campaigns/*` (`new`, `[campaignId]`, `assets`, `copy`, `plan`, `spec`), and verified `/library?view=assets&type=video` resolves `Videos · Library`.
- **Tests & E2E coverage:** Added `clients/apps/web/test/palette-pages.test.ts`, expanded `test/e2e/navigation-wayfinding.spec.ts` with cross-route `⌘K`, synonym, and mobile 1-tap Search coverage, and updated `test/e2e/publish-editor.spec.ts` & `test/e2e/write-media.spec.ts` to unified `ShellSearch` selectors.
- **Preserved `UX-1` and `#832`/`#836` behavior:** Preserved `Studio` | `Launches` mode switcher, `<MobileHeaderTitle />`, `<ShellBreadcrumb />`, and zero Wave 2 file collisions.

## Before & After Screenshots
| Surface | Before (`develop`) | After (this PR) |
| --- | --- | --- |
| `⌘K` open inside `/publish` (unified contextual Publish actions at top + global Places/Tools/Settings below) | *(separate `shots:search-write` command modal with no global pages/tools/settings)* | ![after palette in publish](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-3/01-palette-in-publish.png) |
| `⌘K` searching creation tools & synonyms (`"video"`, `"remove background"`, etc.) | ![before create desktop](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/04-create-desktop.png) | ![after palette search tools](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-3/02-palette-search-tools.png) |
| Mobile `390×844` top header with current page title + 1-tap Search trigger | ![before home mobile](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/before/02-home-mobile.png) | ![after mobile header search](https://raw.githubusercontent.com/PlaybookMediaLLC/shots/pr-assets/milestone-4-screenshots/ux-3/03-mobile-header-search.png) |

## Verification
- Branch: `feat/ux-3-unified-command-palette` @ `6b51ef8dac` (stacked on `feat/ux-1-global-navigation` `bbc5c0800f`; 23 files changed, 1121 insertions, 458 deletions)
- `node verification/change-impact.mjs --files ...` → Tier 1 (`failClosed: false`, 0 affected golden paths)
- `npm run build:sdk`, `npm run format:check`, `eslint --max-warnings=0` (all 23 changed/added TS/TSX files), `npm run typecheck` (all workspaces) → PASS (0 errors, 0 warnings)
- `npx tsx --test test/palette-pages.test.ts test/platform-navigation.test.ts` (in `clients/apps/web`) → PASS (33/33)
- `npm run test:server` → PASS (138/138)
- `make verify-golden-paths` → PASS (Registry 14 GP / 16 invariants, Arch 2882 files / 0 violations, SMT 5/5, Agent instructions 313 files / 0 violations, Formal 4/4 + 4/4 defective controls, Integrity 103 files / 0 violations, Self-tests 23/23)
- Live authenticated browser capture verified all 3 screens (`/en/publish`, `"video"` & `"remove background"` search, and `390×844` mobile 1-tap Search opening `shell-search-dialog`); updated `navigation-wayfinding.spec.ts`, `publish-editor.spec.ts`, and `write-media.spec.ts` (full Docker E2E suite not executed in lightweight-mock VM).
- Note: Demo video intentionally omitted per Milestone 4 instruction; before/after screenshots embedded above.
