import { t } from "@lingui/core/macro";
import { Trans } from "@lingui/react/macro";
import { isTauri } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { type ReactNode, useEffect, useRef, useState } from "react";

import type { CloudClient } from "@anlg/cloud-client";
import { getCurrentWebviewWindowLabel } from "@anlg/plugin-windows";
import { CircleNotch, X } from "@anlg/ui/components/icons";
import { Button } from "@anlg/ui/components/ui/button";

import { useAuth } from "./auth-context";
import { AUTH_CALLBACK_FAILED_EVENT } from "./sign-out-coordination";

import { env } from "~/env";
import { WindowsWindowControls } from "~/main/windows-window-controls";
import { BrandLoadingView } from "~/shared/brand-loading-view";
import { usesWindowsStyleTitleBar } from "~/shared/hooks/useWindowControlsGutter";
import { StandaloneWindowShell } from "~/shared/window-shell";

const SHOTS_ICON_SRC = "/assets/shots-icon.png";

type SignInStatus = "idle" | "opening" | "awaiting" | "failed";

export function isShotsAuthRequired(cloudClient: CloudClient | null): boolean {
  return Boolean(env.VITE_SHOTS_URL && cloudClient);
}

export function ShotsAuthGate({
  children,
  compact = false,
  onDismiss,
}: {
  children: ReactNode;
  compact?: boolean;
  onDismiss?: () => void;
}) {
  const auth = useAuth();

  if (!isShotsAuthRequired(auth.cloudClient)) {
    return <>{children}</>;
  }

  if (auth.session === undefined) {
    return compact ? (
      <div
        role="status"
        aria-label={t`Loading`}
        className="bg-card/95 border-border flex h-full w-full items-center justify-center rounded-2xl border"
      >
        <CircleNotch
          className="text-muted-foreground size-5 animate-spin motion-reduce:animate-none"
          aria-hidden="true"
        />
      </div>
    ) : (
      <BrandLoadingView />
    );
  }

  if (auth.session === null) {
    return (
      <ShotsSignInScreen
        compact={compact}
        onDismiss={onDismiss}
        onSignIn={auth.signIn}
      />
    );
  }

  return <>{children}</>;
}

function ShotsSignInScreen({
  compact,
  onDismiss,
  onSignIn,
}: {
  compact: boolean;
  onDismiss?: () => void;
  onSignIn: () => Promise<void>;
}) {
  const [status, setStatus] = useState<SignInStatus>("idle");
  const openingRef = useRef(false);

  useEffect(() => {
    const clearAwaiting = () => {
      setStatus((current) => (current === "awaiting" ? "idle" : current));
    };

    window.addEventListener(AUTH_CALLBACK_FAILED_EVENT, clearAwaiting);

    let active = true;
    let unlisten: (() => void) | null = null;
    if (isTauri()) {
      void listen(AUTH_CALLBACK_FAILED_EVENT, clearAwaiting)
        .then((fn) => {
          if (active) {
            unlisten = fn;
          } else {
            fn();
          }
        })
        .catch(() => {});
    }

    return () => {
      active = false;
      window.removeEventListener(AUTH_CALLBACK_FAILED_EVENT, clearAwaiting);
      unlisten?.();
    };
  }, []);

  useEffect(() => {
    if (!onDismiss) {
      return;
    }

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") {
        return;
      }
      event.preventDefault();
      onDismiss();
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [onDismiss]);

  const isOpening = status === "opening";

  const handleSignIn = () => {
    if (openingRef.current) {
      return;
    }

    openingRef.current = true;
    setStatus("opening");

    void onSignIn()
      .then(() => {
        setStatus("awaiting");
      })
      .catch(() => {
        setStatus("failed");
      })
      .finally(() => {
        openingRef.current = false;
      });
  };

  if (compact) {
    return (
      <main
        data-shots-auth-gate
        data-shots-auth-gate-compact
        data-tauri-drag-region
        className="bg-card text-foreground border-border dark:bg-popover flex h-full min-h-0 w-full flex-col justify-center overflow-y-auto rounded-2xl border px-5 py-4 shadow-lg"
      >
        <div className="flex items-center justify-between gap-4">
          <div className="flex min-w-0 items-center gap-3.5">
            <img
              src={SHOTS_ICON_SRC}
              alt=""
              className="size-10 shrink-0 rounded-xl"
            />
            <div className="min-w-0">
              <h1 className="text-sm font-medium tracking-tight">
                <Trans>Sign in to Shots Founder Hub</Trans>
              </h1>
              <p className="text-muted-foreground mt-0.5 text-xs">
                <Trans>
                  Sign in with your Shots account to access your workspace.
                </Trans>
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Button
              type="button"
              size="sm"
              className="gap-2 aria-disabled:pointer-events-none aria-disabled:opacity-60"
              aria-busy={isOpening}
              aria-disabled={isOpening}
              onClick={handleSignIn}
              data-tauri-drag-region="false"
            >
              {isOpening ? (
                <CircleNotch
                  className="size-3.5 animate-spin motion-reduce:animate-none"
                  aria-hidden="true"
                />
              ) : null}
              {isOpening ? (
                <Trans>Opening browser…</Trans>
              ) : (
                <Trans>Sign in with Shots</Trans>
              )}
            </Button>
            {onDismiss ? (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                className="size-8"
                onClick={onDismiss}
                aria-label={t`Close`}
                data-tauri-drag-region="false"
              >
                <X className="size-4" aria-hidden="true" />
              </Button>
            ) : null}
          </div>
        </div>
        <div className="mt-2 min-h-4 pl-[3.375rem]">
          <p role="status" className="text-muted-foreground text-xs">
            {status === "awaiting" ? (
              <Trans>
                Finish in your browser, then return to Shots Founder Hub.
              </Trans>
            ) : null}
          </p>
          <p role="alert" className="text-alert-foreground text-xs">
            {status === "failed" ? (
              <Trans>Couldn&apos;t open sign-in. Try again.</Trans>
            ) : null}
          </p>
        </div>
      </main>
    );
  }

  const showWindowsControls =
    usesWindowsStyleTitleBar() && getCurrentWebviewWindowLabel() === "main";

  return (
    <StandaloneWindowShell topDragRegion={!showWindowsControls}>
      {showWindowsControls ? (
        <div
          data-tauri-drag-region
          className="absolute inset-x-0 top-0 z-20 flex h-10 justify-end"
        >
          <WindowsWindowControls />
        </div>
      ) : null}
      <main
        data-shots-auth-gate
        data-tauri-drag-region
        className="bg-background text-foreground relative flex h-full min-h-0 w-full flex-1 flex-col items-center justify-center overflow-y-auto px-6 py-12"
      >
        <div className="bg-card border-border/80 dark:border-border/50 dark:bg-popover flex w-full max-w-md flex-col gap-7 rounded-2xl border p-8 shadow-sm sm:p-10">
          <header className="flex flex-col gap-4">
            <img
              src={SHOTS_ICON_SRC}
              alt=""
              className="size-11 rounded-xl shadow-xs"
            />
            <div className="flex flex-col gap-1.5">
              <h1 className="text-foreground text-2xl font-medium tracking-tight">
                <Trans>Sign in to Shots Founder Hub</Trans>
              </h1>
              <p className="text-muted-foreground text-sm leading-relaxed text-balance">
                <Trans>
                  Sign in with your Shots account to access Shots Founder Hub.
                  Audio capture and local SQLite notes stay private on your
                  device; CloudSync and hosted AI are opt-in.
                </Trans>
              </p>
            </div>
          </header>
          <div className="flex flex-col gap-3">
            <Button
              type="button"
              className="h-10 w-full gap-2 aria-disabled:pointer-events-none aria-disabled:opacity-60"
              aria-busy={isOpening}
              aria-disabled={isOpening}
              onClick={handleSignIn}
              data-tauri-drag-region="false"
            >
              {isOpening ? (
                <CircleNotch
                  className="size-4 animate-spin motion-reduce:animate-none"
                  aria-hidden="true"
                />
              ) : null}
              {isOpening ? (
                <Trans>Opening browser…</Trans>
              ) : (
                <Trans>Sign in with Shots</Trans>
              )}
            </Button>
            <div className="min-h-4 text-center">
              <p role="status" className="text-muted-foreground text-xs">
                {status === "awaiting" ? (
                  <Trans>
                    Finish in your browser, then return to Shots Founder Hub.
                  </Trans>
                ) : null}
              </p>
              <p role="alert" className="text-alert-foreground text-xs">
                {status === "failed" ? (
                  <Trans>Couldn&apos;t open sign-in. Try again.</Trans>
                ) : null}
              </p>
            </div>
          </div>
        </div>
      </main>
    </StandaloneWindowShell>
  );
}
