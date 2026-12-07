import { useLingui } from "@lingui/react/macro";
import { type ReactNode } from "react";

import { cn } from "@anlg/utils";

import { AutomationsNav } from "./automations";
import { CalendarNav } from "./calendar";
import { ContactsNav } from "./contacts";
import { FolderMaterialsPanel } from "./folder-materials";
import { FoldersNav } from "./folders";
import type { SidebarNoteFilter } from "./note-filter";
import { SettingsNav } from "./settings";
import { SharedNotesNav } from "./shared-notes";
import { TemplatesNav } from "./templates";
import { TimelineView } from "./timeline";
import { hasOwnSidebarHeaderTab } from "./use-custom-sidebar";
import { SidebarUtilityFooter, WorkspacePrimaryNav } from "./workspace-nav";

import { usesTitleBarSidebarActions } from "~/shared/hooks/useWindowControlsGutter";
import { useTabs } from "~/store/zustand/tabs";

export function LeftSidebar({
  folderFilter = null,
  noteFilter = "mine",
  timelineHeader,
  showIgnoredTimelineEvents,
  onShowIgnoredTimelineEventsChange,
}: {
  folderFilter?: string | null;
  noteFilter?: SidebarNoteFilter;
  timelineHeader?: ReactNode;
  showIgnoredTimelineEvents?: boolean;
  onShowIgnoredTimelineEventsChange?: (showIgnored: boolean) => void;
} = {}) {
  const { t } = useLingui();
  const currentTabType = useTabs((state) => state.currentTab?.type ?? null);

  const isSettingsMode = currentTabType === "settings";
  const isCalendarMode = currentTabType === "calendar";
  const isContactsMode = currentTabType === "contacts";
  const isTemplatesMode = currentTabType === "templates";
  const isAutomationsMode = currentTabType === "automations";
  const isFoldersMode = currentTabType === "folders";
  const isSpecialMode =
    isSettingsMode ||
    isCalendarMode ||
    isContactsMode ||
    isTemplatesMode ||
    isAutomationsMode ||
    isFoldersMode;
  const isTimelineSidebarLayout = !isSpecialMode;
  const needsChromeRowGutter =
    isSpecialMode &&
    !hasOwnSidebarHeaderTab(
      currentTabType
        ? ({ type: currentTabType } as { type: typeof currentTabType })
        : null,
    );

  return (
    <aside
      aria-label={t`Workspace`}
      data-platform-sidebar
      className={cn([
        "bg-background text-foreground flex h-full w-full shrink-0 flex-col overflow-hidden",
        needsChromeRowGutter ? "pt-11" : "pt-0",
      ])}
    >
      {isTimelineSidebarLayout ? (
        <div className="shrink-0">{timelineHeader}</div>
      ) : null}

      {isSettingsMode ? (
        <div className="relative min-h-0 flex-1 overflow-hidden px-2">
          <SettingsNav />
        </div>
      ) : (
        <>
          {isTimelineSidebarLayout ? (
            <div className="border-border/70 mb-1.5 shrink-0 border-b pt-1">
              <WorkspacePrimaryNav />
            </div>
          ) : null}

          <div
            className={cn([
              "relative min-h-0 flex-1 overflow-hidden",
              isSpecialMode ? "px-2" : "px-1.5",
            ])}
          >
            {isCalendarMode ? (
              <CalendarNav />
            ) : isContactsMode ? (
              <ContactsNav />
            ) : isTemplatesMode ? (
              <TemplatesNav />
            ) : isAutomationsMode ? (
              <AutomationsNav />
            ) : isFoldersMode ? (
              <FoldersNav />
            ) : (
              <div className="flex h-full min-h-0 flex-col pt-1">
                {noteFilter === "mine" ? (
                  <>
                    {folderFilter ? (
                      <FolderMaterialsPanel folderPath={folderFilter} />
                    ) : null}
                    <div className="relative min-h-0 flex-1">
                      <TimelineView
                        folderFilter={folderFilter}
                        showIgnoredEvents={showIgnoredTimelineEvents}
                        onShowIgnoredEventsChange={
                          onShowIgnoredTimelineEventsChange
                        }
                        topChromeInset={
                          isTimelineSidebarLayout &&
                          !timelineHeader &&
                          !usesTitleBarSidebarActions()
                        }
                      />
                    </div>
                  </>
                ) : (
                  <SharedNotesNav />
                )}
              </div>
            )}
          </div>

          {isSpecialMode ? <WorkspacePrimaryNav compact /> : null}
        </>
      )}

      <SidebarUtilityFooter />
    </aside>
  );
}
