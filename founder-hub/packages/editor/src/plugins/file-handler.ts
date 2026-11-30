import { Plugin, PluginKey } from "prosemirror-state";
import type { EditorView } from "prosemirror-view";

export type FileUploadResult = {
  url: string;
  attachmentId: string;
  path: string;
};

export type FileDropResult = boolean | void | { remainingFiles: File[] };

export type FileHandlerConfig = {
  onDrop?: (
    files: File[],
    pos?: number,
    items?: DataTransferItemList,
  ) => FileDropResult;
  onPaste?: (files: File[], items?: DataTransferItemList) => FileDropResult;
  onFileUpload?: (file: File) => Promise<FileUploadResult>;
  onFileUploadError?: (error: unknown, file: File) => void;
};

const IMAGE_MIME_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];

function isImageFile(file: File) {
  return IMAGE_MIME_TYPES.includes(file.type);
}

function isFileDropRemainder(
  result: FileDropResult,
): result is { remainingFiles: File[] } {
  return Boolean(
    result &&
    typeof result === "object" &&
    "remainingFiles" in result &&
    Array.isArray(result.remainingFiles),
  );
}

export function fileHandlerPlugin(config: FileHandlerConfig) {
  function clampedPos(view: EditorView, pos?: number): number | undefined {
    if (pos == null) return undefined;
    return Math.max(0, Math.min(pos, view.state.doc.content.size));
  }

  function insertImage(
    view: EditorView,
    url: string,
    attachmentId: string | null,
    pos?: number,
  ): number | undefined {
    if (view.isDestroyed) return undefined;
    const imageType = view.state.schema.nodes.image;
    const node = imageType.create({ src: url, attachmentId });
    const safePos = clampedPos(view, pos);
    const tr =
      safePos != null
        ? view.state.tr.insert(safePos, node)
        : view.state.tr.replaceSelectionWith(node);
    view.dispatch(tr);
    return safePos != null ? safePos + node.nodeSize : undefined;
  }

  function insertFileAttachment(
    view: EditorView,
    attrs: {
      attachmentId: string;
      name: string;
      mimeType: string;
      src: string;
      path: string;
      size: number;
    },
    pos?: number,
  ): number | undefined {
    if (view.isDestroyed) return undefined;
    const attachmentType = view.state.schema.nodes.fileAttachment;
    if (!attachmentType) return pos;
    const node = attachmentType.create(attrs);
    const safePos = clampedPos(view, pos);
    const tr =
      safePos != null
        ? view.state.tr.insert(safePos, node)
        : view.state.tr.replaceSelectionWith(node);
    view.dispatch(tr);
    return safePos != null ? safePos + node.nodeSize : undefined;
  }

  async function handleFiles(view: EditorView, files: File[], pos?: number) {
    let nextPos = pos;
    for (const file of files) {
      if (view.isDestroyed) return;
      if (config.onFileUpload) {
        try {
          const result = await config.onFileUpload(file);
          if (view.isDestroyed) return;
          if (isImageFile(file)) {
            nextPos = insertImage(
              view,
              result.url,
              result.attachmentId,
              nextPos,
            );
          } else {
            nextPos = insertFileAttachment(
              view,
              {
                attachmentId: result.attachmentId,
                name: file.name,
                mimeType: file.type,
                src: result.url,
                path: result.path,
                size: file.size,
              },
              nextPos,
            );
          }
        } catch (error) {
          console.error("Failed to upload file:", error);
          config.onFileUploadError?.(error, file);
        }
      } else if (isImageFile(file)) {
        const reader = new FileReader();
        const insertAt = nextPos;
        reader.onload = () => {
          if (view.isDestroyed || typeof reader.result !== "string") return;
          insertImage(view, reader.result, null, insertAt);
        };
        reader.readAsDataURL(file);
      }
    }
  }

  return new Plugin({
    key: new PluginKey("fileHandler"),
    props: {
      handleDrop(view, event) {
        const files = Array.from(event.dataTransfer?.files ?? []);
        if (files.length === 0) return false;

        event.preventDefault();
        const pos = view.posAtCoords({
          left: event.clientX,
          top: event.clientY,
        })?.pos;

        if (config.onDrop) {
          const result = config.onDrop(files, pos, event.dataTransfer?.items);
          if (result === true) return true;
          if (result === false) return false;
          if (isFileDropRemainder(result)) {
            if (result.remainingFiles.length === 0) return true;

            handleFiles(view, result.remainingFiles, pos);
            return true;
          }
        }

        handleFiles(view, files, pos);
        return true;
      },

      handlePaste(view, event) {
        const files = Array.from(event.clipboardData?.files ?? []);
        if (files.length === 0) return false;

        if (config.onPaste) {
          const result = config.onPaste(files, event.clipboardData?.items);
          if (result === true) return true;
          if (result === false) return false;
          if (isFileDropRemainder(result)) {
            if (result.remainingFiles.length === 0) return true;

            handleFiles(view, result.remainingFiles);
            return true;
          }
        }

        handleFiles(view, files);
        return true;
      },
    },
  });
}
