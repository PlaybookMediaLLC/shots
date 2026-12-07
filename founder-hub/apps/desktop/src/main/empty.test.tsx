import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  platform: vi.fn(() => "macos"),
  newNote: vi.fn(),
  newNoteAndListen: vi.fn(),
  useNewNoteOptions: [] as Array<unknown>,
  useNewNoteAndListenOptions: [] as Array<unknown>,
  openNew: vi.fn(),
  openCurrent: vi.fn(),
}));

vi.mock("@tauri-apps/plugin-os", () => ({
  platform: mocks.platform,
}));

vi.mock("~/shared/main", () => ({
  StandardContentWrapper: ({
    children,
    floatingButton,
  }: {
    children: React.ReactNode;
    floatingButton?: React.ReactNode;
  }) => (
    <div>
      {children}
      {floatingButton}
    </div>
  ),
}));

vi.mock("~/shared/useNewNote", () => ({
  useNewNote: (options?: unknown) => {
    mocks.useNewNoteOptions.push(options);
    return mocks.newNote;
  },
  useNewNoteAndListen: (options?: unknown) => {
    mocks.useNewNoteAndListenOptions.push(options);
    return mocks.newNoteAndListen;
  },
}));

vi.mock("~/contexts/shell", () => ({
  useShell: () => ({
    chat: {
      mode: "FloatingClosed",
      sendEvent: vi.fn(),
    },
  }),
}));

vi.mock("~/store/zustand/tabs", () => ({
  useTabs: (
    selector: (state: {
      openCurrent: typeof mocks.openCurrent;
      openNew: typeof mocks.openNew;
    }) => unknown,
  ) =>
    selector({
      openCurrent: mocks.openCurrent,
      openNew: mocks.openNew,
    }),
}));

import { TabContentEmpty } from "./empty";

const EMPTY_TAB = {
  active: true,
  pinned: false,
  slotId: "slot-home",
  type: "empty" as const,
};

describe("TabContentEmpty", () => {
  beforeEach(() => {
    mocks.platform.mockReset();
    mocks.platform.mockReturnValue("macos");
    mocks.newNote.mockClear();
    mocks.newNoteAndListen.mockClear();
    mocks.useNewNoteOptions = [];
    mocks.useNewNoteAndListenOptions = [];
    mocks.openNew.mockClear();
    mocks.openCurrent.mockClear();
  });

  afterEach(cleanup);

  it("shows primary actions, heading hierarchy, and global chat CTA", () => {
    render(<TabContentEmpty tab={EMPTY_TAB} />);

    expect(
      screen.getByRole("heading", { level: 1, name: "Shots Founder Hub" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "Ask Shots Founder Hub anything" }),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: /New Note/ }));
    fireEvent.click(screen.getByRole("button", { name: /Start Recording/ }));

    expect(mocks.newNote).toHaveBeenCalledOnce();
    expect(mocks.newNoteAndListen).toHaveBeenCalledOnce();
    expect(mocks.useNewNoteOptions[mocks.useNewNoteOptions.length - 1]).toEqual(
      { behavior: "current" },
    );
    expect(
      mocks.useNewNoteAndListenOptions[
        mocks.useNewNoteAndListenOptions.length - 1
      ],
    ).toEqual({
      behavior: "current",
    });
  });

  it.each([
    ["Calendar", { type: "calendar" }],
    ["Contacts", { type: "contacts" }],
    ["Folders", { type: "folders" }],
    ["Templates", { type: "templates" }],
    ["Automations", { type: "automations" }],
    ["Settings", { type: "settings", state: { tab: "app" } }],
  ] as const)("opens %s from the workspace launchpad", (label, expected) => {
    render(<TabContentEmpty tab={EMPTY_TAB} />);

    fireEvent.click(screen.getByRole("button", { name: new RegExp(label) }));

    expect(mocks.openNew).toHaveBeenCalledWith(expected);
  });

  it("renders Windows shortcut labels and survives missing Tauri os plugin", () => {
    mocks.platform.mockReturnValue("windows");
    const { rerender } = render(<TabContentEmpty tab={EMPTY_TAB} />);

    expect(screen.getByText("Ctrl+N")).toBeTruthy();
    expect(screen.getByText("Ctrl+Shift+N")).toBeTruthy();
    expect(screen.getByText("Ctrl+,")).toBeTruthy();

    mocks.platform.mockImplementation(() => {
      throw new Error("Tauri runtime unavailable");
    });
    rerender(<TabContentEmpty tab={EMPTY_TAB} />);
    expect(screen.getByText("Ctrl+N")).toBeTruthy();
  });
});
