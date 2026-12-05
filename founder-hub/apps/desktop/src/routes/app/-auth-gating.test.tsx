import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { CloudClient, Session } from "@anlg/cloud-client";

const mocks = vi.hoisted(() => ({
  cloudClient: {} as CloudClient | null,
  session: null as Session | null | undefined,
  signIn: vi.fn(() => Promise.resolve()),
  shotsUrl: "https://shots.playbookmedia.io" as string | undefined,
  useClassicMainLifecycle: vi.fn(),
  classicMainLayoutMounted: vi.fn(),
  composerMounted: vi.fn(),
  dismissComposer: vi.fn(() => Promise.resolve()),
}));

vi.mock("@tanstack/react-router", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@tanstack/react-router")>();
  return {
    ...actual,
    createFileRoute: () => (options: { component: React.ComponentType }) => ({
      options,
      useParams: () => ({ sessionId: "session-1" }),
    }),
    Outlet: () => <div>Main Workspace Outlet</div>,
  };
});

vi.mock("@tauri-apps/api/core", () => ({
  isTauri: () => false,
}));

vi.mock("@anlg/plugin-windows", () => ({
  getCurrentWebviewWindowLabel: () => "main",
}));

vi.mock("~/shared/hooks/useWindowControlsGutter", () => ({
  usesWindowsStyleTitleBar: () => false,
}));

vi.mock("~/env", () => ({
  env: {
    get VITE_SHOTS_URL() {
      return mocks.shotsUrl;
    },
  },
}));

vi.mock("~/auth/auth-context", () => ({
  useAuth: () => ({
    cloudClient: mocks.cloudClient,
    session: mocks.session,
    signIn: mocks.signIn,
  }),
}));

vi.mock("~/main/lifecycle", () => ({
  useClassicMainLifecycle: mocks.useClassicMainLifecycle,
}));

vi.mock("~/main/layout", () => ({
  ClassicMainLayout: ({ children }: { children: React.ReactNode }) => {
    mocks.classicMainLayoutMounted();
    return <div>{children}</div>;
  },
}));

vi.mock("~/composer", () => ({
  ComposerScreen: () => {
    mocks.composerMounted();
    return <div>Composer Screen</div>;
  },
  dismissComposer: mocks.dismissComposer,
}));

vi.mock("~/session", () => ({
  TabContentNote: () => <div>Note Body</div>,
}));

vi.mock("~/shared/main", () => ({
  MainChatPanels: ({ children }: { children: React.ReactNode }) => (
    <div>{children}</div>
  ),
}));

import { ComposerRouteComponent } from "./composer";
import { MainLayoutRouteComponent } from "./main/_layout";
import { StandaloneNoteWindow } from "./note.$sessionId";

describe("desktop route auth gating", () => {
  beforeEach(() => {
    mocks.cloudClient = {} as CloudClient;
    mocks.session = null;
    mocks.shotsUrl = "https://shots.playbookmedia.io";
    vi.clearAllMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it("blocks /app/main/_layout and defers useClassicMainLifecycle when unauthenticated", () => {
    render(<MainLayoutRouteComponent />);

    expect(
      screen.getByRole("heading", {
        name: "Sign in to Shots Founder Hub",
      }),
    ).toBeTruthy();
    expect(mocks.useClassicMainLifecycle).not.toHaveBeenCalled();
    expect(mocks.classicMainLayoutMounted).not.toHaveBeenCalled();
    expect(screen.queryByText("Main Workspace Outlet")).toBeNull();
  });

  it("blocks /app/note/$sessionId without mounting ClassicMainLayout when unauthenticated", () => {
    render(<StandaloneNoteWindow />);

    expect(
      screen.getByRole("heading", {
        name: "Sign in to Shots Founder Hub",
      }),
    ).toBeTruthy();
    expect(mocks.classicMainLayoutMounted).not.toHaveBeenCalled();
    expect(screen.queryByText("Note Body")).toBeNull();
  });

  it("renders a compact dismissible auth gate for /app/composer when unauthenticated", () => {
    render(<ComposerRouteComponent />);

    expect(
      screen.getByRole("heading", {
        name: "Sign in to Shots Founder Hub",
      }),
    ).toBeTruthy();
    expect(mocks.composerMounted).not.toHaveBeenCalled();
    expect(mocks.classicMainLayoutMounted).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(mocks.dismissComposer).toHaveBeenCalledTimes(1);
  });
});
