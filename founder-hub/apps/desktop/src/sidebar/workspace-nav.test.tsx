import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { writeStoredThemePreference } from "~/shared/theme/apply";
import type { Tab } from "~/store/zustand/tabs";

const mocks = vi.hoisted(() => ({
  currentTab: { type: "empty", slotId: "slot-home" } as {
    type: Tab["type"];
    id?: string;
    slotId?: string;
    returnToSlotId?: string;
    state?: { tab?: string };
  } | null,
  tabs: [] as Array<{ type: Tab["type"]; id?: string; slotId?: string }>,
  openCurrent: vi.fn(),
  openNew: vi.fn(),
  select: vi.fn(),
  updateSettingsTabState: vi.fn(),
  sessionEmail: "founder@shots.so" as string | null,
  applyThemePreference: vi.fn().mockResolvedValue(undefined),
  setSettingValue: vi.fn().mockResolvedValue(undefined),
}));

const lingui = vi.hoisted(() => {
  const t = (
    input: TemplateStringsArray | { message?: string } | string,
    ...values: unknown[]
  ) => {
    if (Array.isArray(input)) {
      return input.reduce(
        (message, part, index) =>
          `${message}${part}${index < values.length ? String(values[index]) : ""}`,
        "",
      );
    }
    if (typeof input === "string") return input;
    return "message" in input ? (input.message ?? "") : "";
  };
  return { t };
});

vi.mock("@lingui/react/macro", () => ({
  Trans: ({ children }: { children?: ReactNode }) => <>{children}</>,
  useLingui: () => ({ t: lingui.t }),
}));

vi.mock("~/auth", () => ({
  useOptionalAuth: () =>
    mocks.sessionEmail !== null
      ? { session: { user: { email: mocks.sessionEmail } } }
      : null,
}));

vi.mock("~/settings/queries", () => ({
  setSettingValue: mocks.setSettingValue,
}));

vi.mock("~/shared/theme/provider", () => ({
  applyThemePreference: mocks.applyThemePreference,
}));

vi.mock("~/store/zustand/tabs", () => {
  const getState = () => ({
    currentTab: mocks.currentTab,
    tabs: mocks.tabs,
    openCurrent: mocks.openCurrent,
    openNew: mocks.openNew,
    select: mocks.select,
    updateSettingsTabState: mocks.updateSettingsTabState,
  });
  const useTabs = Object.assign(
    (selector: (state: ReturnType<typeof getState>) => unknown) =>
      selector(getState()),
    { getState },
  );
  return { useTabs };
});

import {
  resolveActiveWorkspaceArea,
  SidebarUtilityFooter,
  WorkspacePrimaryNav,
} from "./workspace-nav";

describe("WorkspacePrimaryNav", () => {
  beforeEach(() => {
    mocks.currentTab = { type: "empty", slotId: "slot-home" };
    mocks.tabs = [];
    mocks.openCurrent.mockClear();
    mocks.openNew.mockClear();
    mocks.select.mockClear();
    mocks.updateSettingsTabState.mockClear();
  });

  afterEach(cleanup);

  it("renders all primary workspace destinations and marks the active area", () => {
    render(<WorkspacePrimaryNav />);

    expect(
      screen
        .getByRole("button", { name: "Notes" })
        .getAttribute("aria-current"),
    ).toBe("page");
    for (const label of [
      "Calendar",
      "Contacts",
      "Folders",
      "Templates",
      "Automations",
    ]) {
      expect(
        screen
          .getByRole("button", { name: label })
          .getAttribute("aria-current"),
      ).toBeNull();
    }
  });

  it("is a no-op when clicking Notes while already on a note surface", () => {
    render(<WorkspacePrimaryNav />);

    fireEvent.click(screen.getByRole("button", { name: "Notes" }));

    expect(mocks.select).not.toHaveBeenCalled();
    expect(mocks.openNew).not.toHaveBeenCalled();
    expect(mocks.openCurrent).not.toHaveBeenCalled();
  });

  it("navigates via openNew for singleton workspace destinations so return origin refreshes", () => {
    mocks.tabs = [{ type: "calendar", slotId: "slot-cal" }];
    render(<WorkspacePrimaryNav />);

    fireEvent.click(screen.getByRole("button", { name: "Calendar" }));
    expect(mocks.openNew).toHaveBeenCalledWith({ type: "calendar" });
    expect(mocks.select).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Automations" }));
    expect(mocks.openNew).toHaveBeenCalledWith({ type: "automations" });
  });

  it("returns to the originating note tab via returnToSlotId when clicking Notes", () => {
    const firstNote = {
      type: "sessions" as const,
      id: "s-1",
      slotId: "slot-1",
    };
    const secondNote = {
      type: "sessions" as const,
      id: "s-2",
      slotId: "slot-2",
    };
    mocks.currentTab = {
      type: "calendar",
      slotId: "slot-cal",
      returnToSlotId: "slot-2",
    };
    mocks.tabs = [
      firstNote,
      secondNote,
      { type: "calendar", slotId: "slot-cal" },
    ];

    render(<WorkspacePrimaryNav compact />);
    expect(
      screen
        .getByRole("button", { name: "Calendar" })
        .getAttribute("aria-current"),
    ).toBe("page");

    fireEvent.click(screen.getByRole("button", { name: "Notes" }));

    expect(mocks.select).toHaveBeenCalledWith(secondNote);
  });

  it("falls back to an existing empty tab or opens a new empty tab when leaving changelog or null", () => {
    const homeTab = { type: "empty" as const, slotId: "slot-home" };
    mocks.currentTab = { type: "changelog", slotId: "slot-log" };
    mocks.tabs = [homeTab];

    const { rerender } = render(<WorkspacePrimaryNav />);
    fireEvent.click(screen.getByRole("button", { name: "Notes" }));
    expect(mocks.select).toHaveBeenCalledWith(homeTab);

    mocks.select.mockClear();
    mocks.currentTab = null;
    mocks.tabs = [];
    rerender(<WorkspacePrimaryNav />);
    fireEvent.click(screen.getByRole("button", { name: "Notes" }));
    expect(mocks.openNew).toHaveBeenCalledWith({ type: "empty" });
  });

  it.each<
    [Pick<Tab, "type"> | null, ReturnType<typeof resolveActiveWorkspaceArea>]
  >([
    [null, "notes"],
    [{ type: "empty" }, "notes"],
    [{ type: "sessions" }, "notes"],
    [{ type: "calendar" }, "calendar"],
    [{ type: "contacts" }, "contacts"],
    [{ type: "humans" }, "contacts"],
    [{ type: "organizations" }, "contacts"],
    [{ type: "folders" }, "folders"],
    [{ type: "templates" }, "templates"],
    [{ type: "automations" }, "automations"],
    [{ type: "settings" }, "settings"],
    [{ type: "onboarding" }, null],
  ])("maps %o to %s", (tab, expected) => {
    expect(resolveActiveWorkspaceArea(tab)).toBe(expected);
  });
});

describe("SidebarUtilityFooter", () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.documentElement.classList.remove("dark");
    mocks.currentTab = { type: "empty", slotId: "slot-home" };
    mocks.sessionEmail = "founder@shots.so";
    mocks.openCurrent.mockClear();
    mocks.openNew.mockClear();
    mocks.updateSettingsTabState.mockClear();
    mocks.applyThemePreference.mockClear();
    mocks.setSettingValue.mockClear();
  });

  afterEach(cleanup);

  it("opens Settings and Account from the utility footer", () => {
    render(<SidebarUtilityFooter />);

    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(mocks.openNew).toHaveBeenCalledWith({
      type: "settings",
      state: { tab: "app" },
    });

    fireEvent.click(
      screen.getByRole("button", {
        name: /Shots Founder Hub.*founder@shots.so/,
      }),
    );
    expect(mocks.openNew).toHaveBeenCalledWith({
      type: "settings",
      state: { tab: "account" },
    });
  });

  it("hides the duplicate Settings button while in Settings mode and updates Settings sub-tab for Account", () => {
    mocks.currentTab = { type: "settings", state: { tab: "app" } };
    render(<SidebarUtilityFooter />);

    expect(screen.queryByRole("button", { name: "Settings" })).toBeNull();

    fireEvent.click(
      screen.getByRole("button", {
        name: /Shots Founder Hub.*founder@shots.so/,
      }),
    );
    expect(mocks.updateSettingsTabState).toHaveBeenCalledWith(
      mocks.currentTab,
      { tab: "account" },
    );
    expect(mocks.openNew).not.toHaveBeenCalled();
  });

  it("falls back to Account label and S initial when signed out or email is blank", () => {
    mocks.sessionEmail = null;
    const { rerender } = render(<SidebarUtilityFooter />);
    expect(screen.getByText("Account")).toBeTruthy();

    mocks.sessionEmail = "   ";
    rerender(<SidebarUtilityFooter />);
    expect(screen.getByText("Account")).toBeTruthy();
  });

  it("cycles light -> dark -> system -> light and persists to localStorage", () => {
    window.localStorage.setItem("anarlog-theme", "light");
    render(<SidebarUtilityFooter />);

    fireEvent.click(screen.getByRole("button", { name: "Theme: Light" }));
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(window.localStorage.getItem("anarlog-theme")).toBe("dark");
    expect(mocks.applyThemePreference).toHaveBeenCalledWith("dark");
    expect(mocks.setSettingValue).toHaveBeenCalledWith("theme", "dark");

    fireEvent.click(screen.getByRole("button", { name: "Theme: Dark" }));
    expect(window.localStorage.getItem("anarlog-theme")).toBe("system");
    expect(mocks.applyThemePreference).toHaveBeenCalledWith("system");

    fireEvent.click(screen.getByRole("button", { name: "Theme: System" }));
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    expect(window.localStorage.getItem("anarlog-theme")).toBe("light");
  });

  it("stays synced with external theme changes and survives localStorage write errors", () => {
    window.localStorage.setItem("anarlog-theme", "light");
    const { unmount } = render(<SidebarUtilityFooter />);

    act(() => {
      writeStoredThemePreference("dark");
    });
    expect(screen.getByRole("button", { name: "Theme: Dark" })).toBeTruthy();

    const setItemSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new Error("QuotaExceededError");
      });
    try {
      fireEvent.click(screen.getByRole("button", { name: "Theme: Dark" }));
      expect(
        screen.getByRole("button", { name: "Theme: System" }),
      ).toBeTruthy();
    } finally {
      setItemSpy.mockRestore();
    }

    unmount();
  });
});
