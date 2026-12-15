"use client";

import { AIChatPlugin } from "@platejs/ai/react";
import type { TText } from "platejs";
import { usePluginOption } from "platejs/react";
import { useEffect, useRef } from "react";

type ChatChunkCallback = (chunk: {
  chunk: string;
  isFirst: boolean;
  nodes: TText[];
  text: string;
}) => void;

type ChatFinishCallback = (options: { content: string }) => void;

/**
 * Streams assistant text deltas from `AIChatPlugin`'s `chat` option in strict
 * order (`onChunk` before `onFinish`) and resets cursor state whenever messages
 * clear or a new assistant message starts.
 *
 * Upstream `@platejs/ai`'s `useChatChunk` runs its `[isLoading]` effect before
 * `[content]` and only resets `insertedTextRef` on `!isLoading`. When a fast
 * response transitions `submitted` -> `ready` with its full text in one React
 * commit, `onFinish` fires before `onChunk` (leaving `streaming: true`) and
 * `insertedTextRef` stays populated across discard/re-open, causing the next
 * request's identical or shorter response to slice to `""` and insert nothing.
 */
export const useOrderedChatChunk = ({
  onChunk,
  onFinish,
}: {
  onChunk: ChatChunkCallback;
  onFinish?: ChatFinishCallback;
}) => {
  const chat = usePluginOption(AIChatPlugin, "chat");
  const toolName = usePluginOption(AIChatPlugin, "toolName");
  const status = chat.status;
  const isLoading = status === "streaming" || status === "submitted";

  const lastMessage =
    toolName === "comment" ? undefined : chat.messages?.at(-1);
  const lastAssistantMessage =
    lastMessage?.role === "assistant" ? lastMessage : undefined;
  const messageId = lastAssistantMessage?.id ?? null;
  const content =
    lastAssistantMessage?.parts
      ?.filter(
        (part): part is { text: string; type: "text" } =>
          part.type === "text" && typeof part.text === "string"
      )
      .map((part) => part.text)
      .join("") || undefined;

  const insertedTextRef = useRef("");
  const lastMessageIdRef = useRef<string | null>(null);
  const prevIsLoadingRef = useRef(isLoading);
  const onChunkRef = useRef(onChunk);
  const onFinishRef = useRef(onFinish);
  onChunkRef.current = onChunk;
  onFinishRef.current = onFinish;

  useEffect(() => {
    if (!content) {
      insertedTextRef.current = "";
      lastMessageIdRef.current = null;
    } else {
      const isNewMessage =
        messageId !== lastMessageIdRef.current ||
        !content.startsWith(insertedTextRef.current);
      if (isNewMessage) {
        insertedTextRef.current = "";
        lastMessageIdRef.current = messageId;
      }

      const chunk = content.slice(insertedTextRef.current.length);
      if (chunk) {
        const isFirst = insertedTextRef.current === "";
        onChunkRef.current({
          chunk,
          isFirst,
          nodes: [{ text: chunk }],
          text: content,
        });
        insertedTextRef.current = content;
      }
    }

    if (prevIsLoadingRef.current && !isLoading) {
      onFinishRef.current?.({ content: content ?? "" });
    }

    prevIsLoadingRef.current = isLoading;
  }, [content, isLoading, messageId]);
};
