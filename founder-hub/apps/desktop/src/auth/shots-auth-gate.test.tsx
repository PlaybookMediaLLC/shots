import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { CloudClient, Session } from "@anlg/cloud-client";

const mocks = vi.hoisted(() => ({
  cloudClient: {} as CloudClient | null,
  session: undefined as Session | null | undefined,
  signIn: vi.fn(() => Promise.resolve()),
  shotsUrl: "https://shots.playbookmedia.io" as string | undefined,
  usesWindowsTitleBar: false,
  windowLabel: "main",
}));

vi.mock("@tauri-apps/api/core", () => ({
  isTauri: () => false,
}));

vi.mock("@anlg/plugin-windows", () => ({
  getCurrentWebviewWindowLabel: () => mocks.windowLabel,
}));

vi.mock("~/main/windows-window-controls", () => ({
  WindowsWindowControls: () => <div data-testid="windows-window-controls" />,
}));

vi.mock("~/shared/hooks/useWindowControlsGutter", () => ({
  usesWindowsStyleTitleBar: () => mocks.usesWindowsTitleBar,
}));

vi.mock("~/env", () => ({
  env: {
    get VITE_SHOTS_URL() {
      return mocks.shotsUrl;
    },
  },
}));

vi.mock("./auth-context", () => ({
  useAuth: () => ({
    cloudClient: mocks.cloudClient,
    session: mocks.session,
    signIn: mocks.signIn,
  }),
}));

import { isShotsAuthRequired, ShotsAuthGate } from "./shots-auth-gate";
import { AUTH_CALLBACK_FAILED_EVENT } from "./sign-out-coordination";

const authenticatedSession = {
  access_token: "access",
  refresh_token: "refresh",
  token_type: "bearer",
  expires_in: 3600,
  user: { id: "user-1", email: "founder@example.com" },
} as Session;

describe("ShotsAuthGate", () => {
  beforeEach(() => {
    mocks.cloudClient = {} as CloudClient;
    mocks.session = undefined;
    mocks.shotsUrl = "https://shots.playbookmedia.io";
    mocks.usesWindowsTitleBar = false;
    mocks.windowLabel = "main";
    mocks.signIn.mockReset();
    mocks.signIn.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
  });

  it("renders children directly when Shots auth is not configured", () => {
    mocks.shotsUrl = undefined;
    expect(isShotsAuthRequired(mocks.cloudClient)).toBe(false);

    render(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );

    expect(screen.getByText("Workspace Notes")).toBeTruthy();
  });

  it("renders children directly when cloudClient is unavailable", () => {
    mocks.cloudClient = null;
    expect(isShotsAuthRequired(null)).toBe(false);

    render(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );

    expect(screen.getByText("Workspace Notes")).toBeTruthy();
  });

  it("shows loading screen without mounting children while session resolves", () => {
    const childEffect = vi.fn();
    function ProtectedWorkspace() {
      childEffect();
      return <div>Workspace Notes</div>;
    }

    mocks.session = undefined;
    render(
      <ShotsAuthGate>
        <ProtectedWorkspace />
      </ShotsAuthGate>,
    );

    expect(screen.getByRole("status", { name: "Loading" })).toBeTruthy();
    expect(screen.queryByText("Workspace Notes")).toBeNull();
    expect(childEffect).not.toHaveBeenCalled();
  });

  it("blocks unauthenticated workspace access, guards double-clicks, and unlocks on sign-in", async () => {
    const childEffect = vi.fn();
    function ProtectedWorkspace() {
      childEffect();
      return <div>Workspace Notes</div>;
    }

    let resolveSignIn!: () => void;
    mocks.signIn.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          resolveSignIn = resolve;
        }),
    );

    mocks.session = null;
    const { rerender } = render(
      <ShotsAuthGate>
        <ProtectedWorkspace />
      </ShotsAuthGate>,
    );

    expect(screen.queryByText("Workspace Notes")).toBeNull();
    expect(childEffect).not.toHaveBeenCalled();
    expect(screen.getByRole("main")).toBeTruthy();
    expect(
      screen.getByRole("heading", { name: "Sign in to Shots Founder Hub" }),
    ).toBeTruthy();

    const button = screen.getByRole("button", { name: "Sign in with Shots" });
    fireEvent.click(button);
    fireEvent.click(button);

    expect(mocks.signIn).toHaveBeenCalledTimes(1);
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(button.textContent).toContain("Opening browser…");

    await act(async () => {
      resolveSignIn();
    });

    await waitFor(() => {
      expect(button.getAttribute("aria-busy")).toBe("false");
      expect(screen.getByRole("status").textContent).toContain(
        "Finish in your browser, then return to Shots Founder Hub.",
      );
    });

    mocks.session = authenticatedSession;
    rerender(
      <ShotsAuthGate>
        <ProtectedWorkspace />
      </ShotsAuthGate>,
    );

    expect(screen.getByText("Workspace Notes")).toBeTruthy();
    expect(childEffect).toHaveBeenCalledTimes(1);
  });

  it("clears awaiting status when a callback failure event arrives or retry fails", async () => {
    mocks.session = null;

    render(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Sign in with Shots" }));

    await waitFor(() => {
      expect(screen.getByRole("status").textContent).toContain(
        "Finish in your browser, then return to Shots Founder Hub.",
      );
    });

    act(() => {
      window.dispatchEvent(new Event(AUTH_CALLBACK_FAILED_EVENT));
    });

    expect(screen.getByRole("status").textContent).toBe("");

    mocks.signIn.mockRejectedValueOnce(new Error("opener failed"));
    fireEvent.click(screen.getByRole("button", { name: "Sign in with Shots" }));

    await waitFor(() => {
      expect(screen.getByRole("alert").textContent).toContain(
        "Couldn't open sign-in. Try again.",
      );
      expect(screen.getByRole("status").textContent).toBe("");
    });

    mocks.signIn.mockResolvedValueOnce(undefined);
    fireEvent.click(screen.getByRole("button", { name: "Sign in with Shots" }));

    await waitFor(() => {
      expect(screen.getByRole("alert").textContent).toBe("");
      expect(screen.getByRole("status").textContent).toContain(
        "Finish in your browser, then return to Shots Founder Hub.",
      );
    });
    expect(mocks.signIn).toHaveBeenCalledTimes(3);
  });

  it("hides workspace again immediately when signed out", () => {
    mocks.session = authenticatedSession;
    const { rerender } = render(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );

    expect(screen.getByText("Workspace Notes")).toBeTruthy();

    mocks.session = null;
    rerender(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );

    expect(screen.queryByText("Workspace Notes")).toBeNull();
    expect(
      screen.getByRole("heading", { name: "Sign in to Shots Founder Hub" }),
    ).toBeTruthy();
  });

  it("supports compact mode with Escape and close-button dismissal", () => {
    const onDismiss = vi.fn();
    mocks.session = null;

    render(
      <ShotsAuthGate compact onDismiss={onDismiss}>
        <div>Composer</div>
      </ShotsAuthGate>,
    );

    expect(screen.queryByText("Composer")).toBeNull();
    expect(
      screen.getByRole("main").hasAttribute("data-shots-auth-gate-compact"),
    ).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onDismiss).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "Escape" });
    expect(onDismiss).toHaveBeenCalledTimes(2);
  });

  it("renders Windows window controls only on the frameless main window", () => {
    mocks.session = null;
    mocks.usesWindowsTitleBar = true;
    mocks.windowLabel = "main";

    const { rerender } = render(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );
    expect(screen.getByTestId("windows-window-controls")).toBeTruthy();

    mocks.windowLabel = "note-1";
    rerender(
      <ShotsAuthGate>
        <div>Workspace Notes</div>
      </ShotsAuthGate>,
    );
    expect(screen.queryByTestId("windows-window-controls")).toBeNull();
  });
});
