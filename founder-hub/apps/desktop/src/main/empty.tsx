import { Trans, useLingui } from "@lingui/react/macro";
import { platform } from "@tauri-apps/plugin-os";
import { useCallback, useId } from "react";

import { Gear, NotePencil } from "@anlg/ui/components/icons";
import { Button } from "@anlg/ui/components/ui/button";
import { Kbd } from "@anlg/ui/components/ui/kbd";
import { cn } from "@anlg/utils";

import { FloatingChatCTA } from "~/shared/chat-cta";
import { StandardContentWrapper } from "~/shared/main";
import { useNewNote, useNewNoteAndListen } from "~/shared/useNewNote";
import { useWorkspaceDestinations } from "~/sidebar/workspace-nav";
import { type Tab, type TabInput, useTabs } from "~/store/zustand/tabs";

function isMacRuntime(): boolean {
  try {
    return platform() === "macos";
  } catch {
    return false;
  }
}

export function TabContentEmpty({
  tab: _tab,
}: {
  tab: Extract<Tab, { type: "empty" }>;
}) {
  const { t } = useLingui();
  const workspaceHeadingId = useId();
  const isMac = isMacRuntime();
  const newNote = useNewNote({ behavior: "current" });
  const newNoteAndListen = useNewNoteAndListen({ behavior: "current" });
  const openNew = useTabs((state) => state.openNew);
  const destinations = useWorkspaceDestinations();

  const navigate = useCallback(
    (tabInput: TabInput) => {
      openNew(tabInput);
    },
    [openNew],
  );

  const workspaceDestinations = [
    ...destinations.map((item) => ({
      ...item,
      shortcut: undefined as string | undefined,
    })),
    {
      id: "settings" as const,
      icon: Gear,
      label: t`Settings`,
      shortcut: isMac ? "⌘," : "Ctrl+,",
      tabInput: { type: "settings", state: { tab: "app" } } satisfies TabInput,
    },
  ];

  return (
    <StandardContentWrapper floatingButton={<FloatingChatCTA />}>
      <div
        data-testid="home-launchpad"
        className="flex h-full min-h-0 flex-1 flex-col overflow-y-auto px-6 pt-12 pb-24 @xl:px-12 @xl:pt-16"
      >
        <div className="mx-auto flex w-full max-w-2xl flex-col gap-10">
          <header className="flex flex-col gap-4">
            <h1 className="text-muted-foreground text-xs font-medium">
              Shots Founder Hub
            </h1>
            <div className="flex flex-wrap items-center gap-2.5">
              <Button
                type="button"
                size="sm"
                onClick={newNote}
                className="h-9 gap-2 px-3.5 text-[13px] font-medium"
              >
                <NotePencil size={15} aria-hidden="true" />
                <span>
                  <Trans>New Note</Trans>
                </span>
                <Kbd className="bg-primary-foreground/15 text-primary-foreground border-primary-foreground/20 ml-1 shadow-none">
                  {isMac ? "⌘N" : "Ctrl+N"}
                </Kbd>
              </Button>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={newNoteAndListen}
                className="h-9 gap-2 px-3.5 text-[13px] font-medium"
              >
                <span
                  aria-hidden="true"
                  className="bg-destructive size-2 shrink-0 rounded-full"
                />
                <span>
                  <Trans>Start Recording</Trans>
                </span>
                <Kbd className="ml-1">{isMac ? "⌘⇧N" : "Ctrl+Shift+N"}</Kbd>
              </Button>
            </div>
          </header>

          <section
            aria-labelledby={workspaceHeadingId}
            className="border-border flex flex-col gap-3 border-t pt-6"
          >
            <h2
              id={workspaceHeadingId}
              className="text-muted-foreground text-xs font-medium"
            >
              <Trans>Workspace</Trans>
            </h2>
            <div className="grid grid-cols-1 gap-2 @sm:grid-cols-2 @xl:grid-cols-3">
              {workspaceDestinations.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => navigate(item.tabInput)}
                  className={cn([
                    "border-border bg-background/60 hover:bg-background hover:border-foreground/20",
                    "flex h-11 items-center gap-2.5 rounded-lg border px-3 text-left text-[13px] font-medium transition-colors",
                    "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden",
                  ])}
                >
                  <item.icon
                    size={16}
                    className="text-muted-foreground shrink-0"
                    aria-hidden="true"
                  />
                  <span className="text-foreground min-w-0 flex-1 truncate">
                    {item.label}
                  </span>
                  {item.shortcut ? (
                    <Kbd className="shrink-0">{item.shortcut}</Kbd>
                  ) : null}
                </button>
              ))}
            </div>
          </section>
        </div>
      </div>
    </StandardContentWrapper>
  );
}
