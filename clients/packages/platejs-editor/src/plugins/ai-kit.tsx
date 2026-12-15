"use client";

import { withAIBatch } from "@platejs/ai";
import {
  AIChatPlugin,
  AIPlugin,
  applyAISuggestions,
  streamInsertChunk,
} from "@platejs/ai/react";
import { KEYS, PathApi } from "platejs";
import { type PlateEditor } from "platejs/react";
import type React from "react";
import { useEffect } from "react";
import { useStickToBottom } from "use-stick-to-bottom";
import { useOrderedChatChunk } from "./ai-chat-chunk";
import { aiWriter, discardOwnAI, recordAISuggestions } from "./ai-ownership";
import { AIMenu } from "../ui/ai-menu";
import { AIAnchorElement, AILeaf } from "../ui/ai-node";
import { CursorOverlayKit } from "./cursor-overlay-kit";
import { MarkdownKit } from "./markdown-kit";

const applyStreamingEdit = (
  editor: Parameters<typeof applyAISuggestions>[0],
  content: string,
  split: boolean
): void => {
  recordAISuggestions(editor as PlateEditor, () =>
    withAIBatch(editor, () => applyAISuggestions(editor, content), { split })
  );
};

export const aiChatPlugin = AIChatPlugin.extend({
  options: {
    contentRef: null as
      | (React.RefObject<HTMLElement | null> & React.RefCallback<HTMLElement>)
      | null,
    scrollRef: null as
      | (React.RefObject<HTMLElement | null> & React.RefCallback<HTMLElement>)
      | null,
  },
}).configure({
  render: {
    afterEditable: AIMenu,
    node: AIAnchorElement,
  },
  shortcuts: { show: { keys: "mod+j" } },
  useHooks: ({ api, editor, getOption, setOptions }) => {
    const { contentRef, escapedFromLock, scrollRef, scrollToBottom } =
      useStickToBottom({
        /** Replace "bottom of the scroll container" with "top of the anchor" */
        targetScrollTop: (_defaultBottom, { scrollElement }) => {
          const anchorNode = api.aiChat.node({ anchor: true });

          if (!anchorNode) return 0; // fallback: real bottom

          const anchor = api.toDOMNode(anchorNode[0])?.parentElement
            ?.parentElement as HTMLDivElement;

          if (!anchor) return 0; // fallback: real bottom

          const scrollRect = scrollElement.getBoundingClientRect();
          const anchorRect = anchor.getBoundingClientRect();

          // Add a threshold of 100px from the bottom
          const threshold = 100;
          const isVisible =
            anchorRect.top >= scrollRect.top &&
            anchorRect.bottom <= scrollRect.bottom - threshold;

          const anchorTop = anchor.offsetTop - scrollElement.offsetTop;

          return isVisible ? 0 : anchorTop;
        },
      });

    useEffect(() => {
      setOptions({ contentRef, scrollRef });
    }, [contentRef, scrollRef, setOptions]);

    useOrderedChatChunk({
      onChunk: ({ chunk, isFirst, nodes, text }) => {
        const mode = getOption("mode");
        const toolName = getOption("toolName");
        if (isFirst && mode === "insert") {
          editor.setOption(AIChatPlugin, "_blockChunks", "");
          editor.setOption(AIChatPlugin, "_blockPath", null);
          const anchorBasePath =
            editor.selection?.focus.path.slice(0, 1) ?? [
              Math.max(0, editor.children.length - 1),
            ];
          editor.tf.withoutSaving(() => {
            editor.tf.insertNodes(
              {
                children: [{ text: "" }],
                type: KEYS.aiChat,
              },
              {
                at: PathApi.next(anchorBasePath),
              }
            );
          });
          editor.setOption(AIChatPlugin, "streaming", true);
        }
        if (mode === "insert" && nodes.length > 0) {
          withAIBatch(
            editor,
            () => {
              if (!getOption("streaming")) return;

              streamInsertChunk(editor, chunk, {
                textProps: {
                  ai: true,
                  aiBy: aiWriter(editor).id,
                },
              });

              if (!escapedFromLock) {
                Promise.resolve(scrollToBottom("smooth")).catch(() => {
                  // Ignore scroll sync failures while streaming editor content.
                });
              }
            },
            { split: isFirst }
          );
        }
        if (toolName === "edit" && mode === "chat") {
          applyStreamingEdit(editor, text, isFirst);
        }
      },
      onFinish: () => {
        editor.setOption(AIChatPlugin, "streaming", false);
        editor.setOption(AIChatPlugin, "_blockChunks", "");
        editor.setOption(AIChatPlugin, "_blockPath", null);
      },
    });
  },
});

/**
 * Discarding takes back this editor's own unaccepted AI text. Upstream undoes
 * the last history batch, which in a shared document also held typed words.
 */
const DiscardingAIPlugin = AIPlugin.withComponent(AILeaf).extendTransforms(
  ({ editor }) => ({
    undo: () => discardOwnAI(editor),
  })
);

export const AIKit = [
  ...CursorOverlayKit,
  ...MarkdownKit,
  DiscardingAIPlugin,
  aiChatPlugin,
];
