import { create } from "zustand";

/** Bound in-memory deliverable retention so large videos cannot pin unbounded heap. */
export const MAX_LAST_EXPORT_BYTES = 50 * 1024 * 1024;

export interface LastExportDeliverable {
  blob: Blob;
  fileName: string;
}

export const useExportProgress = create<{
  active: boolean;
  progress: number;
  controller: AbortController | null;
  lastExport: LastExportDeliverable | null;
  /** Begins a new export and returns the signal that cancels it. */
  start: () => AbortSignal;
  set: (v: number) => void;
  done: () => void;
  /** Retain the most recent completed download so users can re-download without re-encoding. */
  recordLastExport: (deliverable: LastExportDeliverable) => void;
  clearLastExport: () => void;
  /** Cancels the in-progress export, if any. */
  abort: () => void;
}>((set, get) => ({
  active: false,
  progress: 0,
  controller: null,
  lastExport: null,
  start: () => {
    const controller = new AbortController();
    set({ active: true, progress: 0, controller, lastExport: null });
    return controller.signal;
  },
  set: (v) => set({ progress: v }),
  done: () => set({ active: false, progress: 100, controller: null }),
  recordLastExport: (deliverable) =>
    set({
      lastExport: deliverable.blob.size <= MAX_LAST_EXPORT_BYTES ? deliverable : null,
    }),
  clearLastExport: () => set({ lastExport: null }),
  abort: () => {
    get().controller?.abort();
    set({ active: false, controller: null });
  },
}));
