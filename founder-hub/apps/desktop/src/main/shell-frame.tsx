import { memo } from "react";

import { ClassicMainBody } from "./body";
import { WindowsTitleBar } from "./windows-title-bar";

import { useShell } from "~/contexts/shell";
import { DevtoolsStatusBar } from "~/devtools-bar";
import { usesWindowsStyleTitleBar } from "~/shared/hooks/useWindowControlsGutter";
import { MainShellBodyFrame, MainShellScaffold } from "~/shared/main";
import { ToastNotifications } from "~/sidebar/toast";
import {
  hasCustomSidebarTab,
  useCustomSidebarEffect,
} from "~/sidebar/use-custom-sidebar";
import { useTabs } from "~/store/zustand/tabs";

const ClassicMainBodyHost = memo(function ClassicMainBodyHost() {
  return (
    <MainShellBodyFrame>
      <ClassicMainBody />
    </MainShellBodyFrame>
  );
});

export function ClassicMainShellFrame() {
  const { leftsidebar } = useShell();
  const currentTabType = useTabs((state) => state.currentTab?.type ?? null);
  const hasCustomSidebar = hasCustomSidebarTab(
    currentTabType
      ? ({ type: currentTabType } as { type: typeof currentTabType })
      : null,
  );
  const isOnboarding = currentTabType === "onboarding";
  const showSidebarTimelineChrome = !isOnboarding && !hasCustomSidebar;
  const showCustomTitleBar = usesWindowsStyleTitleBar();

  useCustomSidebarEffect(hasCustomSidebar, leftsidebar);

  return (
    <MainShellScaffold>
      {showCustomTitleBar ? (
        <WindowsTitleBar
          showSidebarTimelineChrome={showSidebarTimelineChrome}
        />
      ) : null}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <ClassicMainBodyHost />
      </div>
      <ToastNotifications />
      <DevtoolsStatusBar />
    </MainShellScaffold>
  );
}
