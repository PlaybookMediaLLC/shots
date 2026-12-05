import { webcrypto } from "node:crypto";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  dismissInstruction: vi.fn(() => Promise.resolve()),
  toastDismiss: vi.fn(),
  toastError: vi.fn(),
}));

vi.mock("@tauri-apps/api/core", () => ({
  isTauri: () => false,
}));

vi.mock("@anlg/plugin-windows", () => ({
  dismissInstruction: mocks.dismissInstruction,
  getCurrentWebviewWindowLabel: () => "main",
}));

vi.mock("@anlg/ui/components/ui/toast", () => ({
  toast: {
    dismiss: mocks.toastDismiss,
    error: mocks.toastError,
  },
}));

import { processAuthCallbackDeepLink } from "./useDeeplinkHandler";

import {
  beginDesktopAuth,
  beginShotsDesktopAuth,
  createAuthCallbackHandler,
  installShotsDesktopAuthSession,
} from "~/auth/deeplink";
import { AUTH_CALLBACK_FAILED_EVENT } from "~/auth/sign-out-coordination";

describe("processAuthCallbackDeepLink", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  afterEach(() => {
    vi.clearAllMocks();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("dismisses any prior error toast and sign-in instruction on success", async () => {
    const search = {
      code: "shots-code",
      state: "state-1",
      raw_url: "anarlog://auth/callback?code=shots-code&state=state-1",
    };
    const handler = vi.fn().mockResolvedValue(true);

    const handled = await processAuthCallbackDeepLink(search, handler);

    expect(handled).toBe(true);
    expect(handler).toHaveBeenCalledWith(search);
    expect(mocks.toastDismiss).toHaveBeenCalledWith("auth-callback-error");
    expect(mocks.dismissInstruction).toHaveBeenCalledTimes(1);
    expect(mocks.toastError).not.toHaveBeenCalled();
  });

  it("surfaces an error toast, clears waiting status, and catches instruction dismissal failures on exchange error", async () => {
    const consoleError = vi
      .spyOn(console, "error")
      .mockImplementation(() => {});
    const consoleWarn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const failedListener = vi.fn();
    window.addEventListener(AUTH_CALLBACK_FAILED_EVENT, failedListener);
    mocks.dismissInstruction.mockRejectedValueOnce(new Error("ipc failed"));

    const search = {
      code: "shots-code",
      state: "state-1",
      raw_url: "anarlog://auth/callback?code=shots-code&state=state-1",
    };
    const handler = vi
      .fn()
      .mockRejectedValue(new Error("Could not complete sign-in."));

    const handled = await processAuthCallbackDeepLink(search, handler);
    await Promise.resolve();

    window.removeEventListener(AUTH_CALLBACK_FAILED_EVENT, failedListener);

    expect(handled).toBe(false);
    expect(handler).toHaveBeenCalledWith(search);
    expect(consoleError).toHaveBeenCalledTimes(1);
    expect(consoleWarn).toHaveBeenCalledTimes(1);
    expect(failedListener).toHaveBeenCalledTimes(1);
    expect(mocks.toastDismiss).not.toHaveBeenCalled();
    expect(mocks.toastError).toHaveBeenCalledWith(
      "Could not complete sign-in. Try signing in again.",
      { id: "auth-callback-error" },
    );
  });

  it("surfaces an error toast and consumes pending state when OAuth returns an error for an active sign-in", async () => {
    const state = beginDesktopAuth();
    const failedListener = vi.fn();
    window.addEventListener(AUTH_CALLBACK_FAILED_EVENT, failedListener);
    const handler = vi.fn().mockResolvedValue(false);
    const search = {
      code: null,
      state,
      raw_url: `anarlog://auth/callback?error=access_denied&state=${state}`,
    };

    const handled = await processAuthCallbackDeepLink(search, handler);

    window.removeEventListener(AUTH_CALLBACK_FAILED_EVENT, failedListener);

    expect(handled).toBe(false);
    expect(handler).toHaveBeenCalledWith(search);
    expect(mocks.dismissInstruction).toHaveBeenCalledTimes(1);
    expect(failedListener).toHaveBeenCalledTimes(1);
    expect(mocks.toastDismiss).not.toHaveBeenCalled();
    expect(mocks.toastError).toHaveBeenCalledWith(
      "Sign-in was canceled or failed. Try signing in again.",
      { id: "auth-callback-error" },
    );

    // Replaying the same canceled callback is now ignored because state was consumed.
    vi.clearAllMocks();
    await processAuthCallbackDeepLink(search, handler);
    expect(mocks.toastError).not.toHaveBeenCalled();
    expect(mocks.dismissInstruction).not.toHaveBeenCalled();
  });

  it("ignores unsolicited OAuth error callbacks, null/malformed raw_url, and whitespace errors", async () => {
    const handler = vi.fn().mockResolvedValue(false);

    for (const search of [
      {
        code: null,
        state: "unsolicited-state",
        raw_url:
          "anarlog://auth/callback?error=access_denied&state=unsolicited-state",
      },
      { code: null, state: "stale-state", raw_url: null },
      { code: null, state: "stale-state", raw_url: "not-a-valid-url" },
      {
        code: null,
        state: beginDesktopAuth(),
        raw_url: "anarlog://auth/callback?error=%20%20",
      },
    ]) {
      const handled = await processAuthCallbackDeepLink(search, handler);
      expect(handled).toBe(false);
    }

    expect(mocks.dismissInstruction).not.toHaveBeenCalled();
    expect(mocks.toastError).not.toHaveBeenCalled();
  });

  it("stays quiet for non-Shots OAuth callbacks (e.g. ChatGPT subscription) while alerting on real Shots exchange failures", async () => {
    vi.stubGlobal("crypto", webcrypto);
    const consoleError = vi
      .spyOn(console, "error")
      .mockImplementation(() => {});

    const authHandler = createAuthCallbackHandler({
      setSessionFromTokens: vi.fn().mockResolvedValue(undefined),
      handleShotsCallback: (url) =>
        installShotsDesktopAuthSession(
          url,
          "https://hub.example/cloud",
          async () => new Response(null, { status: 502 }),
          vi.fn().mockResolvedValue(undefined),
        ),
    });

    // Unrelated OAuth callback with a `code` (e.g. ChatGPT subscription connect)
    const chatGptHandled = await processAuthCallbackDeepLink(
      {
        code: "chatgpt-code",
        state: "chatgpt-state",
        raw_url:
          "anarlog://auth/callback?code=chatgpt-code&state=chatgpt-state",
      },
      authHandler,
    );
    expect(chatGptHandled).toBe(false);
    expect(mocks.toastError).not.toHaveBeenCalled();
    expect(mocks.dismissInstruction).not.toHaveBeenCalled();

    // Active Shots desktop sign-in whose gateway token exchange returns 502
    const authorization = new URL(
      await beginShotsDesktopAuth(
        "https://shots.example",
        "anarlog://auth/callback",
      ),
    );
    const state = authorization.searchParams.get("state")!;
    const shotsHandled = await processAuthCallbackDeepLink(
      {
        code: "shots-code",
        state,
        raw_url: `anarlog://auth/callback?code=shots-code&state=${state}&iss=${encodeURIComponent("https://shots.example/api/auth")}`,
      },
      authHandler,
    );
    expect(shotsHandled).toBe(false);
    expect(consoleError).toHaveBeenCalledTimes(1);
    expect(mocks.dismissInstruction).toHaveBeenCalledTimes(1);
    expect(mocks.toastError).toHaveBeenCalledWith(
      "Could not complete sign-in. Try signing in again.",
      { id: "auth-callback-error" },
    );
  });
});
