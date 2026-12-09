import { Trans, useLingui } from "@lingui/react/macro";
import { useEffect, useRef, useState } from "react";

import { json2md, parseJsonContent } from "@anlg/editor/markdown";
import { commands as openerCommands } from "@anlg/plugin-opener2";
import {
  ArrowSquareOut,
  CircleNotch,
  Sparkle,
} from "@anlg/ui/components/icons";
import { Button } from "@anlg/ui/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@anlg/ui/components/ui/popover";

import { useOptionalAuth } from "~/auth";
import { env } from "~/env";
import { extractPlainText } from "~/search/contexts/engine/utils";
import { useAvailableShareWorkspaces } from "~/session-sharing/source";
import { useSession } from "~/session/queries";

type HandoffTarget = "draft_post" | "release_evidence" | "studio_visual";

function extractHandoffMarkdown(rawMd: unknown, fallbackTitle: string): string {
  if (typeof rawMd !== "string") return fallbackTitle;
  const trimmed = rawMd.trim();
  if (!trimmed) return fallbackTitle;
  try {
    const markdown = json2md(parseJsonContent(trimmed)).trim();
    if (markdown) return markdown;
  } catch {
    // Fall back to plain-text extraction if raw_md is not valid ProseMirror JSON.
  }
  const plain = extractPlainText(trimmed).trim();
  return plain || fallbackTitle;
}

function isAllowedShotsUrl(candidate: string): boolean {
  try {
    const parsed = new URL(candidate);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
      return false;
    }
    if (env.VITE_SHOTS_URL) {
      return parsed.origin === new URL(env.VITE_SHOTS_URL).origin;
    }
    return true;
  } catch {
    return false;
  }
}

/**
 * One-click Desktop -> Shots handoff button inside the Session header.
 * Sends the meeting's title and notes to Shots as a reviewable post draft,
 * release brief evidence, or Studio visual handoff.
 */
export function SendToShotsButton({ sessionId }: { sessionId: string }) {
  const { t } = useLingui();
  const auth = useOptionalAuth();
  const session = useSession(sessionId);
  const workspaces = useAvailableShareWorkspaces(auth?.session?.user.id);
  const [selectedWorkspaceId, setSelectedWorkspaceId] = useState<string>("");
  const [open, setOpen] = useState(false);
  const [pendingTarget, setPendingTarget] = useState<HandoffTarget | null>(
    null,
  );
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  const effectiveWorkspaceId =
    selectedWorkspaceId && workspaces.some((w) => w.id === selectedWorkspaceId)
      ? selectedWorkspaceId
      : (workspaces[0]?.id ?? "");

  useEffect(() => {
    setErrorMessage(null);
    setPendingTarget(null);
    return () => {
      abortRef.current?.abort("lifecycle");
      abortRef.current = null;
    };
  }, [sessionId]);

  if (!env.VITE_SHOTS_URL || !env.VITE_API_URL || !auth?.session) {
    return null;
  }

  const handleSend = async (target: HandoffTarget) => {
    if (pendingTarget) return;
    const headers = auth.getHeaders();
    if (!headers?.Authorization) {
      setErrorMessage(t`Sign in to Shots again before sending.`);
      return;
    }

    abortRef.current?.abort("lifecycle");
    const controller = new AbortController();
    abortRef.current = controller;
    const timeoutId = setTimeout(() => controller.abort("timeout"), 35_000);

    setPendingTarget(target);
    setErrorMessage(null);

    try {
      const title = session?.title?.trim() || t`Meeting takeaway`;
      const content = extractHandoffMarkdown(session?.raw_md, title);
      const requestHeaders: Record<string, string> = {
        ...headers,
        "Content-Type": "application/json",
      };
      if (effectiveWorkspaceId) {
        requestHeaders["x-shots-organization-id"] = effectiveWorkspaceId;
      }

      const response = await fetch(`${env.VITE_API_URL}/cloud/shots/handoff`, {
        method: "POST",
        headers: requestHeaders,
        signal: controller.signal,
        body: JSON.stringify({
          target,
          title,
          content: content.slice(0, 20_000),
          sessionId,
        }),
      });
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const data = (await response.json()) as { url?: unknown };
      if (typeof data.url !== "string" || !isAllowedShotsUrl(data.url)) {
        throw new Error("Invalid Shots handoff URL");
      }
      const opened = await openerCommands.openUrl(data.url, null);
      if (opened.status === "error") {
        throw new Error(String(opened.error));
      }
      if (!controller.signal.aborted) {
        setOpen(false);
      }
    } catch {
      if (controller.signal.reason !== "lifecycle") {
        setErrorMessage(t`Could not send to Shots right now. Try again.`);
      }
    } finally {
      clearTimeout(timeoutId);
      if (abortRef.current === controller) {
        abortRef.current = null;
      }
      if (controller.signal.reason !== "lifecycle") {
        setPendingTarget(null);
      }
    }
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="text-muted-foreground hover:text-foreground h-7 gap-1.5 px-2 text-xs"
          data-tauri-drag-region="false"
        >
          <Sparkle className="size-3.5" aria-hidden="true" />
          <Trans>Send to Shots</Trans>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64 p-2">
        <p className="text-muted-foreground px-2 py-1 text-xs font-medium">
          <Trans>Turn this note into</Trans>
        </p>
        {workspaces.length > 1 ? (
          <div className="mt-1 px-2">
            <label className="sr-only" htmlFor="send-to-shots-workspace">
              <Trans>Shots workspace</Trans>
            </label>
            <select
              id="send-to-shots-workspace"
              value={effectiveWorkspaceId}
              onChange={(event) => setSelectedWorkspaceId(event.target.value)}
              disabled={pendingTarget !== null}
              className="border-input bg-background text-foreground h-7 w-full rounded-md border px-2 text-xs"
            >
              {workspaces.map((workspace) => (
                <option key={workspace.id} value={workspace.id}>
                  {workspace.name}
                </option>
              ))}
            </select>
          </div>
        ) : null}
        <div className="mt-1 flex flex-col gap-1">
          {(
            [
              {
                target: "draft_post",
                label: t`Draft post in Publish`,
                hint: t`Pre-fill a reviewable social draft`,
              },
              {
                target: "release_evidence",
                label: t`Release brief evidence`,
                hint: t`Attach takeaways to a Shots release`,
              },
              {
                target: "studio_visual",
                label: t`Branded visual in Studio`,
                hint: t`Open in Shots Editor`,
              },
            ] as const
          ).map((item) => {
            const busy = pendingTarget === item.target;
            return (
              <Button
                key={item.target}
                type="button"
                variant="ghost"
                disabled={pendingTarget !== null}
                onClick={() => void handleSend(item.target)}
                className="h-auto w-full justify-between px-2 py-2 text-left"
              >
                <span className="min-w-0">
                  <span className="text-foreground block truncate text-xs font-medium">
                    {item.label}
                  </span>
                  <span className="text-muted-foreground block truncate text-[11px]">
                    {item.hint}
                  </span>
                </span>
                {busy ? (
                  <CircleNotch
                    className="text-muted-foreground size-3.5 shrink-0 animate-spin"
                    aria-hidden="true"
                  />
                ) : (
                  <ArrowSquareOut
                    className="text-muted-foreground size-3.5 shrink-0"
                    aria-hidden="true"
                  />
                )}
              </Button>
            );
          })}
        </div>
        {errorMessage ? (
          <p className="text-destructive mt-1.5 px-2 text-[11px]" role="alert">
            {errorMessage}
          </p>
        ) : null}
      </PopoverContent>
    </Popover>
  );
}
