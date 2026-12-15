import "../../test/dom";
import { AIChatPlugin } from "@platejs/ai/react";
import {
  createPlateEditor,
  Plate,
  PlateContent,
  type PlateProps,
} from "platejs/react";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "../../test/bun-test-compat";
import { createEditorKit } from "../components/create-editor-kit";
import { keepOwnAI } from "./ai-ownership";

// Node 22 ships its own global Event/CustomEvent, which jsdom's EventTarget.dispatchEvent
// rejects when Ariakit's menu popover dispatches toggle/close events.
globalThis.Event = window.Event;
globalThis.CustomEvent = window.CustomEvent;

type ChatMessage = {
  id: string;
  parts: Array<{ text: string; type: "text" }>;
  role: "assistant" | "user";
};

function setChatState(
  editor: ReturnType<typeof createPlateEditor>,
  state: {
    messages: ChatMessage[];
    status: "error" | "ready" | "streaming" | "submitted";
  }
) {
  const current = editor.getOption(AIChatPlugin, "chat");
  editor.setOption(AIChatPlugin, "chat", {
    ...current,
    messages: state.messages as never,
    setMessages: ((next: unknown) => {
      const resolved = typeof next === "function" ? next(state.messages) : next;
      editor.setOption(AIChatPlugin, "chat", {
        ...editor.getOption(AIChatPlugin, "chat"),
        messages: resolved as never,
      });
    }) as never,
    status: state.status as never,
  });
}

function editorText(editor: ReturnType<typeof createPlateEditor>): string {
  return editor.children
    .map((_, index) => editor.api.string([index]))
    .filter(Boolean)
    .join("\n");
}

async function withMountedEditor(
  run: (editor: ReturnType<typeof createPlateEditor>) => Promise<void>
) {
  const editor = createPlateEditor({
    plugins: createEditorKit(),
    value: [{ children: [{ text: "We shipped faster exports" }], type: "p" }],
  });
  editor.tf.select({
    anchor: { offset: 25, path: [0, 0] },
    focus: { offset: 25, path: [0, 0] },
  });

  const container = document.createElement("div");
  document.body.append(container);
  const root = createRoot(container);
  const props = { editor } as PlateProps;

  try {
    await act(async () => {
      root.render(createElement(Plate, props, createElement(PlateContent)));
    });
    await run(editor);
  } finally {
    await act(async () => {
      root.unmount();
    });
    container.remove();
  }
}

describe("editor AI chat chunk streaming", () => {
  it("inserts the second AI draft after a fast single-batch response is discarded", async () => {
    await withMountedEditor(async (editor) => {
      // Request 1: fast scripted response lands as submitted -> ready+content in one commit.
      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, {
          messages: [
            {
              id: "u1",
              parts: [{ text: "Write a closing line", type: "text" }],
              role: "user",
            },
          ],
          status: "submitted",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            {
              id: "u1",
              parts: [{ text: "Write a closing line", type: "text" }],
              role: "user",
            },
            {
              id: "a1",
              parts: [{ text: "Scripted editor draft.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toContain("Scripted editor draft.");
      expect(editor.getOption(AIChatPlugin, "streaming")).toBe(false);
      expect(editor.getOption(AIChatPlugin, "_blockPath")).toBeNull();

      // Discard removes the first draft and clears messages.
      await act(async () => {
        editor.getApi(AIChatPlugin).aiChat.hide({ focus: false, undo: true });
      });

      expect(editorText(editor)).not.toContain("Scripted editor draft.");
      expect(editorText(editor)).toContain("We shipped faster exports");

      // Request 2: re-open and stream the same scripted draft text while status is streaming.
      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, {
          messages: [
            {
              id: "u2",
              parts: [{ text: "Write a closing line", type: "text" }],
              role: "user",
            },
          ],
          status: "submitted",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            {
              id: "u2",
              parts: [{ text: "Write a closing line", type: "text" }],
              role: "user",
            },
            {
              id: "a2",
              parts: [{ text: "Scripted editor draft.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "streaming",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            {
              id: "u2",
              parts: [{ text: "Write a closing line", type: "text" }],
              role: "user",
            },
            {
              id: "a2",
              parts: [{ text: "Scripted editor draft.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toContain("Scripted editor draft.");
      expect(editor.getOption(AIChatPlugin, "streaming")).toBe(false);
      expect(editor.getOption(AIChatPlugin, "_blockPath")).toBeNull();
    });
  });

  it("streams multi-chunk deltas in order without duplicating text", async () => {
    await withMountedEditor(async (editor) => {
      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "Continue", type: "text" }], role: "user" },
          ],
          status: "submitted",
        });
      });

      for (const partial of [
        "Scripted ",
        "Scripted editor ",
        "Scripted editor draft.",
      ]) {
        await act(async () => {
          setChatState(editor, {
            messages: [
              { id: "u1", parts: [{ text: "Continue", type: "text" }], role: "user" },
              {
                id: "a1",
                parts: [{ text: partial, type: "text" }],
                role: "assistant",
              },
            ],
            status: "streaming",
          });
        });
      }

      await act(async () => {
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "Continue", type: "text" }], role: "user" },
            {
              id: "a1",
              parts: [{ text: "Scripted editor draft.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toBe(
        "We shipped faster exports\nScripted editor draft."
      );
      expect(editor.getOption(AIChatPlugin, "streaming")).toBe(false);
    });
  });

  it("does not re-insert the prior assistant turn when a follow-up user turn is submitted", async () => {
    await withMountedEditor(async (editor) => {
      const turn1: ChatMessage[] = [
        { id: "u1", parts: [{ text: "First", type: "text" }], role: "user" },
        { id: "a1", parts: [{ text: "First reply.", type: "text" }], role: "assistant" },
      ];

      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, { messages: [turn1[0]], status: "submitted" });
      });

      await act(async () => {
        setChatState(editor, { messages: turn1, status: "ready" });
      });

      expect(editorText(editor)).toContain("First reply.");

      // Submitting a follow-up user turn before a2 arrives must not re-insert a1.
      await act(async () => {
        setChatState(editor, {
          messages: [
            ...turn1,
            { id: "u2", parts: [{ text: "Second", type: "text" }], role: "user" },
          ],
          status: "submitted",
        });
      });

      const matchesBeforeA2 = editorText(editor).match(/First reply\./g) ?? [];
      expect(matchesBeforeA2.length).toBe(1);
    });
  });

  it("ignores assistant text when toolName is comment", async () => {
    await withMountedEditor(async (editor) => {
      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "comment");
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "Review", type: "text" }], role: "user" },
          ],
          status: "submitted",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "Review", type: "text" }], role: "user" },
            {
              id: "a1",
              parts: [{ text: "Review body should not insert.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toBe("We shipped faster exports");
    });
  });

  it("inserts a shorter second AI draft after accepting a fast single-batch response", async () => {
    await withMountedEditor(async (editor) => {
      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "First", type: "text" }], role: "user" },
          ],
          status: "submitted",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            { id: "u1", parts: [{ text: "First", type: "text" }], role: "user" },
            {
              id: "a1",
              parts: [{ text: "Scripted editor draft.", type: "text" }],
              role: "assistant",
            },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toContain("Scripted editor draft.");

      await act(async () => {
        keepOwnAI(editor);
        editor.getTransforms(AIChatPlugin).aiChat.accept();
      });

      await act(async () => {
        editor.setOption(AIChatPlugin, "open", true);
        editor.setOption(AIChatPlugin, "mode", "insert");
        editor.setOption(AIChatPlugin, "toolName", "generate");
        setChatState(editor, {
          messages: [
            { id: "u2", parts: [{ text: "Short", type: "text" }], role: "user" },
          ],
          status: "submitted",
        });
      });

      await act(async () => {
        setChatState(editor, {
          messages: [
            { id: "u2", parts: [{ text: "Short", type: "text" }], role: "user" },
            { id: "a2", parts: [{ text: "Done.", type: "text" }], role: "assistant" },
          ],
          status: "ready",
        });
      });

      expect(editorText(editor)).toContain("Scripted editor draft.");
      expect(editorText(editor)).toContain("Done.");
      expect(editor.getOption(AIChatPlugin, "streaming")).toBe(false);
    });
  });
});
