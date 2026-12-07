import { Trans, useLingui } from "@lingui/react/macro";
import { useCallback, useState } from "react";

import { Lock, MagnifyingGlass, X } from "@anlg/ui/components/icons";
import { cn } from "@anlg/utils";

import { CustomSidebarHeader } from "./custom-sidebar-header";
import { useSettingsNavGroups } from "./settings-nav-groups";
import {
  SIDEBAR_NAV_ITEM_ACTIVE_CLASS,
  SIDEBAR_NAV_ITEM_CLASS,
  SIDEBAR_NAV_ITEM_INACTIVE_CLASS,
  SIDEBAR_SEARCH_CONTAINER_CLASS,
} from "./workspace-nav";

import { useBillingAccess } from "~/auth/billing-context";
import { type SettingsTab, useTabs } from "~/store/zustand/tabs";

export function SettingsNav() {
  const { t } = useLingui();
  const { isPro } = useBillingAccess();
  const groups = useSettingsNavGroups();
  const [search, setSearch] = useState("");
  const currentTab = useTabs((state) => state.currentTab);
  const updateSettingsTabState = useTabs(
    (state) => state.updateSettingsTabState,
  );
  const openNew = useTabs((state) => state.openNew);

  const requestedTab =
    currentTab?.type === "settings" ? (currentTab.state.tab ?? "app") : "app";
  const activeTab =
    requestedTab === "audio"
      ? "meetings"
      : requestedTab === "stats"
        ? "insights"
        : requestedTab;

  const setActiveTab = useCallback(
    (tab: SettingsTab) => {
      if (currentTab?.type === "settings") {
        updateSettingsTabState(currentTab, { tab });
      }
    },
    [currentTab, updateSettingsTabState],
  );

  const query = search.trim().toLowerCase();
  const terms = query.split(/\s+/);
  const visibleGroups = query
    ? groups
        .map((group) => ({
          ...group,
          items: group.items.filter((item) => {
            const text = [group.label, item.label, ...(item.searchTerms ?? [])]
              .join(" ")
              .toLowerCase();
            return terms.every((term) => text.includes(term));
          }),
        }))
        .filter((group) => group.items.length > 0)
    : groups;

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      <CustomSidebarHeader />
      <div className="pb-2">
        <div className={SIDEBAR_SEARCH_CONTAINER_CLASS}>
          <MagnifyingGlass
            aria-hidden="true"
            className="text-muted-foreground size-3.5 shrink-0"
          />
          <input
            type="text"
            aria-label={t`Search settings...`}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                setSearch("");
              }
            }}
            placeholder={t`Search settings...`}
            className="placeholder:text-muted-foreground min-w-0 flex-1 bg-transparent text-[13px] placeholder:text-[13px] focus:outline-hidden"
          />
          {search ? (
            <button
              type="button"
              onClick={() => setSearch("")}
              className={cn([
                "size-4 shrink-0 rounded-xs",
                "text-muted-foreground hover:text-foreground",
                "focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-hidden",
                "transition-colors",
              ])}
              aria-label={t`Clear search`}
            >
              <X className="size-4" aria-hidden="true" />
            </button>
          ) : null}
        </div>
      </div>
      <div className="scrollbar-hide flex-1 overflow-y-auto">
        <div className="flex flex-col gap-4 pb-6">
          {visibleGroups.length === 0 ? (
            <div className="text-muted-foreground px-3 py-8 text-center">
              <MagnifyingGlass
                size={32}
                className="text-muted-foreground/70 mx-auto mb-2"
              />
              <p className="text-sm">
                <Trans>No results found.</Trans>
              </p>
            </div>
          ) : null}
          {visibleGroups.map((group) => (
            <div key={group.label} className="flex flex-col gap-0.5">
              <span className="text-muted-foreground px-2.5 pb-1 text-xs font-medium">
                {group.label}
              </span>
              {group.items.map((item) => {
                const requiresPro = Boolean(item.requiresPro && !isPro);
                const isActive = activeTab === item.id;

                return (
                  <div key={item.id} className="relative">
                    <button
                      type="button"
                      data-platform-nav
                      aria-current={isActive ? "page" : undefined}
                      onClick={() => {
                        if ("destination" in item) {
                          openNew(item.destination);
                          return;
                        }

                        setActiveTab(item.id);
                      }}
                      className={cn([
                        SIDEBAR_NAV_ITEM_CLASS,
                        isActive
                          ? SIDEBAR_NAV_ITEM_ACTIVE_CLASS
                          : SIDEBAR_NAV_ITEM_INACTIVE_CLASS,
                      ])}
                    >
                      <item.icon
                        size={15}
                        className="shrink-0"
                        data-testid={`settings-nav-icon-${item.id}`}
                      />
                      <span className="flex min-w-0 flex-1 items-center gap-2">
                        <span className="min-w-0 flex-1 truncate">
                          {item.label}
                        </span>
                        {requiresPro ? (
                          <Lock
                            aria-label={t`Requires Shots Founder Hub Pro`}
                            className="size-3.5 shrink-0"
                          />
                        ) : null}
                      </span>
                    </button>
                  </div>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
