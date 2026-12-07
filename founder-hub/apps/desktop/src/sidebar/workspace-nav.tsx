import { useLingui } from "@lingui/react/macro";
import { memo, useCallback, useEffect, useState } from "react";

import {
  CalendarDots,
  Desktop,
  FileText,
  FolderSimple,
  Gear,
  type Icon,
  Lightning,
  Moon,
  Notebook,
  Sun,
  Users,
} from "@anlg/ui/components/icons";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@anlg/ui/components/ui/tooltip";
import { cn } from "@anlg/utils";

import { useOptionalAuth } from "~/auth";
import { setSettingValue } from "~/settings/queries";
import {
  applyDocumentTheme,
  readStoredThemePreference,
  THEME_PREFERENCE_CHANGED_EVENT,
  writeStoredThemePreference,
} from "~/shared/theme/apply";
import { applyThemePreference } from "~/shared/theme/provider";
import type { ThemePreference } from "~/shared/theme/resolve";
import { type Tab, type TabInput, useTabs } from "~/store/zustand/tabs";

export type WorkspaceArea =
  | "notes"
  | "calendar"
  | "contacts"
  | "folders"
  | "templates"
  | "automations";

export type WorkspaceDestinationItem = {
  id: Exclude<WorkspaceArea, "notes">;
  icon: Icon;
  label: string;
  tabInput: TabInput;
};

type WorkspaceNavItem = {
  id: WorkspaceArea;
  icon: Icon;
  label: string;
  tabInput: TabInput;
};

const NOTE_SURFACE_TAB_TYPES = new Set<Tab["type"]>([
  "empty",
  "sessions",
  "shared_sessions",
  "shared_note_preview",
]);

export function resolveActiveWorkspaceArea(
  tab: Pick<Tab, "type"> | null,
): WorkspaceArea | "settings" | null {
  if (!tab) return "notes";

  switch (tab.type) {
    case "calendar":
      return "calendar";
    case "contacts":
    case "humans":
    case "organizations":
      return "contacts";
    case "folders":
      return "folders";
    case "templates":
      return "templates";
    case "automations":
      return "automations";
    case "settings":
      return "settings";
    case "onboarding":
      return null;
    default:
      return "notes";
  }
}

export const SIDEBAR_NAV_ITEM_CLASS = cn([
  "flex h-8 w-full min-w-0 items-center gap-2.5 rounded-lg border px-2.5 text-left text-[13px] leading-[18px] transition-colors select-none",
  "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden focus-visible:ring-inset",
]);

export const SIDEBAR_LIST_ITEM_CLASS = cn([
  "w-full rounded-lg border px-2.5 py-2 text-left text-[13px] transition-colors select-none",
  "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden focus-visible:ring-inset",
]);

export const SIDEBAR_SEARCH_CONTAINER_CLASS = cn([
  "border-border bg-card flex h-8 w-full shrink-0 items-center gap-2 rounded-md border px-2.5",
  "focus-within:border-foreground/30 focus-within:ring-ring/70 transition-colors focus-within:ring-2 focus-within:ring-inset",
]);

export const SIDEBAR_NAV_ITEM_ACTIVE_CLASS =
  "border-border bg-card text-foreground font-medium shadow-xs";

export const SIDEBAR_NAV_ITEM_INACTIVE_CLASS =
  "border-transparent text-muted-foreground hover:bg-foreground/[0.04] hover:text-foreground";

export function useWorkspaceDestinations(): WorkspaceDestinationItem[] {
  const { t } = useLingui();
  return [
    {
      id: "calendar",
      icon: CalendarDots,
      label: t`Calendar`,
      tabInput: { type: "calendar" },
    },
    {
      id: "contacts",
      icon: Users,
      label: t`Contacts`,
      tabInput: { type: "contacts" },
    },
    {
      id: "folders",
      icon: FolderSimple,
      label: t`Folders`,
      tabInput: { type: "folders" },
    },
    {
      id: "templates",
      icon: FileText,
      label: t`Templates`,
      tabInput: { type: "templates" },
    },
    {
      id: "automations",
      icon: Lightning,
      label: t`Automations`,
      tabInput: { type: "automations" },
    },
  ];
}

export const WorkspacePrimaryNav = memo(function WorkspacePrimaryNav({
  compact = false,
}: {
  compact?: boolean;
} = {}) {
  const { t } = useLingui();
  const activeArea = useTabs((state) =>
    resolveActiveWorkspaceArea(state.currentTab),
  );
  const destinations = useWorkspaceDestinations();

  const items: WorkspaceNavItem[] = [
    {
      id: "notes",
      icon: Notebook,
      label: t`Notes`,
      tabInput: { type: "empty" },
    },
    ...destinations,
  ];

  const handleSelectArea = useCallback((item: WorkspaceNavItem) => {
    const { currentTab, tabs, openNew, select } = useTabs.getState();

    if (item.id === "notes") {
      if (currentTab && NOTE_SURFACE_TAB_TYPES.has(currentTab.type)) {
        return;
      }

      const returnOrigin = currentTab?.returnToSlotId
        ? tabs.find(
            (candidate) =>
              candidate.slotId === currentTab.returnToSlotId &&
              NOTE_SURFACE_TAB_TYPES.has(candidate.type),
          )
        : undefined;
      if (returnOrigin) {
        select(returnOrigin);
        return;
      }

      const existingNoteTab =
        tabs.find((candidate) => candidate.type === "sessions") ??
        tabs.find(
          (candidate) =>
            candidate.type === "shared_sessions" ||
            candidate.type === "shared_note_preview",
        ) ??
        tabs.find((candidate) => candidate.type === "empty");
      if (existingNoteTab) {
        select(existingNoteTab);
        return;
      }

      openNew({ type: "empty" });
      return;
    }

    openNew(item.tabInput);
  }, []);

  if (compact) {
    return (
      <TooltipProvider delayDuration={300}>
        <nav
          aria-label={t`Workspace`}
          data-testid="workspace-primary-nav"
          className="border-border/70 grid shrink-0 grid-cols-6 gap-0.5 border-t px-2 py-1.5"
        >
          {items.map((item) => {
            const isActive = activeArea === item.id;
            return (
              <Tooltip key={item.id}>
                <TooltipTrigger asChild>
                  <button
                    type="button"
                    data-platform-nav
                    aria-label={item.label}
                    aria-current={isActive ? "page" : undefined}
                    onClick={() => handleSelectArea(item)}
                    className={cn([
                      "flex h-8 w-full items-center justify-center rounded-lg border transition-colors select-none",
                      "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden focus-visible:ring-inset",
                      isActive
                        ? SIDEBAR_NAV_ITEM_ACTIVE_CLASS
                        : SIDEBAR_NAV_ITEM_INACTIVE_CLASS,
                    ])}
                  >
                    <item.icon size={15} aria-hidden="true" />
                  </button>
                </TooltipTrigger>
                <TooltipContent side="top">{item.label}</TooltipContent>
              </Tooltip>
            );
          })}
        </nav>
      </TooltipProvider>
    );
  }

  return (
    <nav
      aria-label={t`Workspace`}
      data-testid="workspace-primary-nav"
      className="flex shrink-0 flex-col gap-0.5 px-2 pb-2"
    >
      {items.map((item) => {
        const isActive = activeArea === item.id;
        return (
          <button
            key={item.id}
            type="button"
            data-platform-nav
            aria-current={isActive ? "page" : undefined}
            onClick={() => handleSelectArea(item)}
            className={cn([
              SIDEBAR_NAV_ITEM_CLASS,
              isActive
                ? SIDEBAR_NAV_ITEM_ACTIVE_CLASS
                : SIDEBAR_NAV_ITEM_INACTIVE_CLASS,
            ])}
          >
            <item.icon size={15} className="shrink-0" aria-hidden="true" />
            <span className="min-w-0 flex-1 truncate">{item.label}</span>
          </button>
        );
      })}
    </nav>
  );
});

const THEME_CYCLE: readonly ThemePreference[] = ["light", "dark", "system"];
const THEME_STORAGE_KEYS = new Set(["anarlog-theme", "hypr-theme"]);

function nextThemePreference(current: ThemePreference): ThemePreference {
  const index = THEME_CYCLE.indexOf(current);
  return THEME_CYCLE[(index + 1) % THEME_CYCLE.length] ?? "system";
}

export const SidebarUtilityFooter = memo(function SidebarUtilityFooter() {
  const { t } = useLingui();
  const auth = useOptionalAuth();
  const isSettingsActive = useTabs(
    (state) => state.currentTab?.type === "settings",
  );
  const [theme, setTheme] = useState<ThemePreference>(() => {
    try {
      return readStoredThemePreference();
    } catch {
      return "system";
    }
  });

  useEffect(() => {
    const syncFromCustomEvent = (event: Event) => {
      if (event instanceof CustomEvent && typeof event.detail === "string") {
        const detail = event.detail;
        if (detail === "light" || detail === "dark" || detail === "system") {
          setTheme(detail);
          return;
        }
      }
      try {
        setTheme(readStoredThemePreference());
      } catch {
        // Ignore unavailable storage in restricted contexts.
      }
    };
    const syncFromStorage = (event: StorageEvent) => {
      if (event.key !== null && !THEME_STORAGE_KEYS.has(event.key)) {
        return;
      }
      try {
        setTheme(readStoredThemePreference());
      } catch {
        // Ignore unavailable storage in restricted contexts.
      }
    };
    window.addEventListener(
      THEME_PREFERENCE_CHANGED_EVENT,
      syncFromCustomEvent,
    );
    window.addEventListener("storage", syncFromStorage);
    return () => {
      window.removeEventListener(
        THEME_PREFERENCE_CHANGED_EVENT,
        syncFromCustomEvent,
      );
      window.removeEventListener("storage", syncFromStorage);
    };
  }, []);

  const userEmail = auth?.session?.user?.email?.trim() || null;
  const workspaceInitial = (userEmail?.charAt(0) || "S").toUpperCase();

  const openSettings = useCallback((tab: "app" | "account") => {
    const { currentTab, openNew, updateSettingsTabState } = useTabs.getState();
    if (currentTab?.type === "settings") {
      updateSettingsTabState(currentTab, { tab });
      return;
    }

    openNew({ type: "settings", state: { tab } });
  }, []);

  const cycleTheme = useCallback(() => {
    const next = nextThemePreference(theme);
    const prefersDark =
      typeof window !== "undefined" && typeof window.matchMedia === "function"
        ? window.matchMedia("(prefers-color-scheme: dark)").matches
        : false;
    setTheme(next);
    applyDocumentTheme(next, prefersDark);
    writeStoredThemePreference(next);
    void applyThemePreference(next).catch(() => {});
    void setSettingValue("theme", next).catch(() => {});
  }, [theme]);

  const themeLabel =
    theme === "light" ? t`Light` : theme === "dark" ? t`Dark` : t`System`;
  const themeActionLabel = `${t`Theme`}: ${themeLabel}`;

  return (
    <TooltipProvider delayDuration={300}>
      <div
        data-testid="sidebar-utility-footer"
        className="border-border/80 flex shrink-0 flex-col gap-1.5 border-t px-2 pt-2 pb-2"
      >
        <div
          className={cn([
            "flex items-center gap-1",
            isSettingsActive && "justify-end",
          ])}
        >
          {isSettingsActive ? null : (
            <button
              type="button"
              data-platform-nav
              onClick={() => openSettings("app")}
              className={cn([
                SIDEBAR_NAV_ITEM_CLASS,
                "flex-1",
                SIDEBAR_NAV_ITEM_INACTIVE_CLASS,
              ])}
            >
              <Gear size={15} className="shrink-0" aria-hidden="true" />
              <span className="min-w-0 flex-1 truncate">{t`Settings`}</span>
            </button>
          )}
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                aria-label={themeActionLabel}
                onClick={cycleTheme}
                className={cn([
                  "text-muted-foreground hover:bg-foreground/[0.04] hover:text-foreground",
                  "flex size-8 shrink-0 items-center justify-center rounded-lg border border-transparent transition-colors",
                  "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden focus-visible:ring-inset",
                ])}
              >
                {theme === "light" ? (
                  <Sun size={15} aria-hidden="true" />
                ) : theme === "dark" ? (
                  <Moon size={15} aria-hidden="true" />
                ) : (
                  <Desktop size={15} aria-hidden="true" />
                )}
              </button>
            </TooltipTrigger>
            <TooltipContent side="top">{themeActionLabel}</TooltipContent>
          </Tooltip>
        </div>

        <button
          type="button"
          onClick={() => openSettings("account")}
          className={cn([
            "hover:bg-foreground/[0.04] flex h-10 w-full min-w-0 items-center gap-2.5 rounded-lg px-2 text-left transition-colors",
            "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden focus-visible:ring-inset",
          ])}
        >
          <span
            aria-hidden="true"
            className="bg-foreground text-background grid size-6.5 shrink-0 place-items-center rounded-md text-xs font-medium"
          >
            {workspaceInitial}
          </span>
          <span className="min-w-0 flex-1">
            <span className="text-foreground block truncate text-[13px] leading-tight font-medium">
              Shots Founder Hub
            </span>
            <span className="text-muted-foreground block truncate text-[11px] leading-tight">
              {userEmail ?? t`Account`}
            </span>
          </span>
        </button>
      </div>
    </TooltipProvider>
  );
});
