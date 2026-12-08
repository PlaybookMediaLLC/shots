# Shots Founder Hub Desktop

Tauri 2 desktop client (`@anlg/desktop`) aligned with the Shots console shell architecture.

## Shell and Layout Architecture

- **Unified Console Shell (`src/shared/main/shell-scaffold.tsx`, `src/main/shell-frame.tsx`, `src/main/body.tsx`):** Single `bg-background` shell (`data-platform-shell`) with an in-flow macOS `h-11` collapsed top bar (`!hasWindowsTitleBar`), a `<main data-main-content-panel>` landmark, and unified inset `rounded-2xl border border-border bg-card shadow-2xs` cards for both the primary workspace (`data-workspace-surface`) and the docked right AI chat panel (`src/shared/main/chat-panels.tsx`).
- **Primary Workspace Navigation and Utility Footer (`src/sidebar/workspace-nav.tsx`):** Promotes **Notes, Calendar, Contacts, Folders, Templates, and Automations** into a persistent 1-click sidebar rail (full labeled rows on Notes, compact 6-icon strip with tooltips on other workspace tabs, omitted in Settings mode) paired with a pinned `SidebarUtilityFooter` for Settings, Light/Dark/System theme cycling (preserving macOS Dock icon preferences in `src/shared/theme/apply.ts`), and Account access.
- **Settings Reading Measure and Launchpad (`src/settings/index.tsx`, `src/settings/automations/index.tsx`, `src/main/empty.tsx`):** Centers Settings and Automations panels inside a `max-w-3xl` console reading measure on `bg-card`, and renders the empty-tab Console Launchpad with primary note/recording actions and a responsive 3x2 workspace grid.
