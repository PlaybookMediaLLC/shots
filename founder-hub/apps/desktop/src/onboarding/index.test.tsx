import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { CloudClient, Session } from "@anlg/cloud-client";

const mocks = vi.hoisted(() => ({
  cloudClient: {} as CloudClient | null,
  session: null as Session | null | undefined,
  signIn: vi.fn(() => Promise.resolve()),
  shotsUrl: "https://shots.playbookmedia.io" as string | undefined,
}));

vi.mock("@tauri-apps/plugin-os", () => ({
  platform: () => "linux",
}));

vi.mock("@anlg/plugin-sfx", () => ({
  commands: {
    play: vi.fn(() => Promise.resolve()),
    stop: vi.fn(() => Promise.resolve()),
    setVolume: vi.fn(() => Promise.resolve()),
  },
}));

vi.mock("~/analytics", () => ({
  trackAnalyticsEvent: vi.fn(),
}));

vi.mock("~/env", () => ({
  env: {
    get VITE_SHOTS_URL() {
      return mocks.shotsUrl;
    },
  },
}));

vi.mock("~/auth", async () => {
  const actual = await vi.importActual<typeof import("~/auth/shots-auth-gate")>(
    "~/auth/shots-auth-gate",
  );
  return {
    isShotsAuthRequired: actual.isShotsAuthRequired,
    useAuth: () => ({
      cloudClient: mocks.cloudClient,
      session: mocks.session,
      signIn: mocks.signIn,
    }),
  };
});

vi.mock("./calendar", () => ({
  CalendarSection: () => <div>Calendar Step</div>,
}));

vi.mock("./imports", () => ({
  ImportSection: () => <div>Imports Step</div>,
}));

vi.mock("./permissions", () => ({
  PermissionsSection: () => <div>Permissions Step</div>,
}));

vi.mock("./final", () => ({
  FinalDescription: () => null,
  FinalSection: () => <div>Final Step</div>,
}));

import { StandaloneOnboardingScreen } from "./index";

function renderOnboarding() {
  const queryClient = new QueryClient();
  return render(
    <QueryClientProvider client={queryClient}>
      <StandaloneOnboardingScreen onFinish={vi.fn()} />
    </QueryClientProvider>,
  );
}

describe("StandaloneOnboardingScreen login step gating", () => {
  beforeEach(() => {
    mocks.cloudClient = {} as CloudClient;
    mocks.session = null;
    mocks.shotsUrl = "https://shots.playbookmedia.io";
    mocks.signIn.mockReset();
    mocks.signIn.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
  });

  it("hides Skip for now on the login step when Shots auth is required", () => {
    renderOnboarding();

    expect(
      screen.getByRole("heading", { name: "Create your account" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Skip for now" })).toBeNull();
  });

  it("allows skipping the login step when Shots auth is not configured", async () => {
    mocks.shotsUrl = undefined;
    renderOnboarding();

    const skipButton = screen.getByRole("button", { name: "Skip for now" });
    fireEvent.click(skipButton);

    expect(
      await screen.findByRole("heading", { name: "Connect your calendar" }),
    ).toBeTruthy();
  });
});
