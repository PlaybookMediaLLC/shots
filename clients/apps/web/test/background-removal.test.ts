import test from "node:test";
import assert from "node:assert/strict";
import {
  MAX_FILE_BYTES,
  assessMask,
  checkFile,
  cutoutFileName,
  forwardOnly,
  maskToAlpha,
  sharpenAlpha,
} from "../lib/background-removal/mask";

test("checkFile accepts PNG, JPG, WebP, and AVIF up to 50 MB", () => {
  assert.equal(checkFile({ type: "image/png", size: 1024 }), null);
  assert.equal(checkFile({ type: "image/jpeg", size: MAX_FILE_BYTES }), null);
  assert.equal(checkFile({ type: "image/webp", size: 1 }), null);
  assert.equal(checkFile({ type: "image/avif", size: 1 }), null);
  assert.equal(checkFile({ type: "image/gif", size: 1 }), "invalid-type");
  assert.equal(checkFile({ type: "", size: 1 }), "invalid-type");
  assert.equal(checkFile({ type: "image/png", size: MAX_FILE_BYTES + 1 }), "file-too-large");
});

test("assessMask rejects wrong lengths and non-finite values", () => {
  assert.deepEqual(assessMask(new Float32Array(0), 0), { wellFormed: false, hasSubject: false });
  assert.deepEqual(assessMask(new Float32Array(3), 4), { wellFormed: false, hasSubject: false });
  assert.deepEqual(assessMask(Float32Array.from([0, Infinity]), 2), { wellFormed: false, hasSubject: false });
});

test("assessMask flags empty or flat masks that a faulty GPU can return", () => {
  assert.deepEqual(assessMask(new Float32Array(4), 4), { wellFormed: true, hasSubject: false });
  assert.deepEqual(assessMask(Float32Array.from([0.6, 0.62, 0.61]), 3), { wellFormed: true, hasSubject: false });
  assert.deepEqual(assessMask(Float32Array.from([0.1, 0.3, 0.45]), 3), { wellFormed: true, hasSubject: false });
  assert.deepEqual(assessMask(Float32Array.from([0, 0.4, 0.97]), 3), { wellFormed: true, hasSubject: true });
});

test("maskToAlpha converts confidence to 8-bit alpha untouched", () => {
  const mask = Float32Array.from([0, 0.25, 0.5, 1]);
  assert.deepEqual(Array.from(maskToAlpha(mask)), [0, 64, 128, 255]);
});

test("sharpenAlpha hardens the edge and leaves colour channels alone", () => {
  // One RGBA pixel per alpha value, with colour set so we can prove it survives.
  const alphas = [0, 100, 107, 128, 150, 255];
  const rgba = new Uint8ClampedArray(alphas.length * 4);
  alphas.forEach((a, i) => {
    rgba[i * 4] = 10;
    rgba[i * 4 + 1] = 20;
    rgba[i * 4 + 2] = 30;
    rgba[i * 4 + 3] = a;
  });

  sharpenAlpha(rgba);
  const out = alphas.map((_, i) => rgba[i * 4 + 3]);

  assert.equal(out[0], 0, "fully transparent stays transparent");
  assert.equal(out[1], 0, "just below the band is pushed to transparent");
  assert.ok(Math.abs(out[3] - 128) <= 5, "the midpoint stays roughly half transparent");
  assert.equal(out[4], 255, "just above the band is pushed to opaque");
  assert.equal(out[5], 255, "fully opaque stays opaque");
  assert.ok(out[2] < out[3] && out[3] < out[4], "the band still ramps, so edges stay anti-aliased");

  assert.deepEqual([rgba[0], rgba[1], rgba[2]], [10, 20, 30], "colour channels untouched");
});

test("cutoutFileName swaps the extension for -transparent.png", () => {
  assert.equal(cutoutFileName("holiday photo.jpg"), "holiday photo-transparent.png");
  assert.equal(cutoutFileName("archive.v2.webp"), "archive.v2-transparent.png");
  assert.equal(cutoutFileName("no-extension"), "no-extension-transparent.png");
  assert.equal(cutoutFileName(".png"), "image-transparent.png");
});

test("forwardOnly clamps and never moves backwards", () => {
  const report = forwardOnly();
  assert.equal(report(0.4), 0.4);
  assert.equal(report(0.2), 0.4);
  assert.equal(report(1.5), 1);
  assert.equal(report(-1), 1);
});

test("BackgroundRemovalClient supports dispose(), idle termination, unique concurrent restyle IDs, and post-startup abort (AI-28)", async () => {
  const { BackgroundRemovalClient } = await import("../lib/background-removal/client");

  const posted: Array<Record<string, unknown>> = [];
  let terminated = 0;

  class FakeWorker {
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: ((event: unknown) => void) | null = null;
    constructor() {
      queueMicrotask(() => this.onmessage?.({ data: { type: "ready" } } as MessageEvent));
    }
    postMessage(msg: Record<string, unknown>) {
      posted.push(msg);
      if (msg.type === "restyle") {
        // Respond asynchronously so concurrent restyle calls stay in-flight simultaneously.
        setTimeout(() => {
          this.onmessage?.({
            data: {
              type: "result",
              id: msg.id,
              cutoutId: msg.cutoutId,
              blob: new Blob(["png"]),
              width: 10,
              height: 10,
              backend: "wasm",
              edgeStyle: msg.edgeStyle,
              elapsedMs: 1,
            },
          } as MessageEvent);
        }, 5);
      }
    }
    terminate() {
      terminated += 1;
    }
  }

  const prevGlobals = {
    window: (globalThis as Record<string, unknown>).window,
    Worker: (globalThis as Record<string, unknown>).Worker,
    OffscreenCanvas: (globalThis as Record<string, unknown>).OffscreenCanvas,
  };
  (globalThis as Record<string, unknown>).window = globalThis;
  (globalThis as Record<string, unknown>).Worker = FakeWorker;
  (globalThis as Record<string, unknown>).OffscreenCanvas = class {};

  try {
    const client = new BackgroundRemovalClient({
      createWorker: () => new FakeWorker() as unknown as Worker,
      idleTerminateMs: 30,
    });

    // Concurrent restyle calls must get distinct request IDs and both resolve with the cutoutId.
    const [r1, r2] = await Promise.all([
      client.restyle("cutout-1", "crisp"),
      client.restyle("cutout-1", "soft"),
    ]);
    assert.equal(r1.id, "cutout-1");
    assert.equal(r2.id, "cutout-1");
    assert.equal(r1.edgeStyle, "crisp");
    assert.equal(r2.edgeStyle, "soft");
    assert.notEqual(posted[0]?.id, posted[1]?.id);

    // Idle termination releases the worker automatically after idleTerminateMs.
    await new Promise((resolve) => setTimeout(resolve, 60));
    assert.equal(terminated, 1);

    // Explicit dispose() terminates an active worker immediately.
    await client.restyle("cutout-1", "crisp");
    client.dispose();
    assert.equal(terminated, 2);

    // Aborting during worker startup must reject without posting a remove message.
    const ac = new AbortController();
    const slowClient = new BackgroundRemovalClient({
      createWorker: () => {
        const w = new FakeWorker();
        queueMicrotask(() => ac.abort());
        return w as unknown as Worker;
      },
      idleTerminateMs: 0,
    });
    const beforeCount = posted.length;
    await assert.rejects(
      () => slowClient.remove(new Blob(["img"]), { edgeStyle: "crisp", signal: ac.signal }),
      (err: unknown) => err instanceof Error && (err as { code?: string }).code === "aborted"
    );
    assert.equal(posted.length, beforeCount);
    slowClient.dispose();

    // dispose() during startup rejects callers immediately and ignores late "ready" from the
    // stale worker epoch without overwriting a newly started worker.
    const createdWorkers: Array<{
      emitReady: () => void;
      onmessage: ((event: MessageEvent) => void) | null;
      onerror: ((event: unknown) => void) | null;
      postMessage: (msg: Record<string, unknown>) => void;
      terminate: () => void;
      terminated: boolean;
    }> = [];
    const epochClient = new BackgroundRemovalClient({
      createWorker: () => {
        const w = {
          onmessage: null as ((event: MessageEvent) => void) | null,
          onerror: null as ((event: unknown) => void) | null,
          terminated: false,
          emitReady() {
            this.onmessage?.({ data: { type: "ready" } } as MessageEvent);
          },
          postMessage(msg: Record<string, unknown>) {
            if (msg.type === "restyle") {
              queueMicrotask(() => {
                this.onmessage?.({
                  data: {
                    type: "result",
                    id: msg.id,
                    cutoutId: msg.cutoutId,
                    blob: new Blob(["png"]),
                    width: 10,
                    height: 10,
                    backend: "wasm",
                    edgeStyle: msg.edgeStyle,
                    elapsedMs: 1,
                  },
                } as MessageEvent);
              });
            }
          },
          terminate() {
            this.terminated = true;
          },
        };
        createdWorkers.push(w);
        return w as unknown as Worker;
      },
      idleTerminateMs: 0,
    });
    const firstCall = epochClient.restyle("cutout-stale", "crisp");
    assert.equal(createdWorkers.length, 1);
    epochClient.dispose();
    await assert.rejects(
      () => firstCall,
      (err: unknown) => err instanceof Error && (err as { code?: string }).code === "aborted"
    );
    assert.equal(createdWorkers[0]?.terminated, true);

    // Start a fresh worker, then simulate a late "ready" from the disposed first worker.
    const secondCall = epochClient.restyle("cutout-fresh", "soft");
    assert.equal(createdWorkers.length, 2);
    createdWorkers[0]!.emitReady();
    createdWorkers[1]!.emitReady();
    const freshResult = await secondCall;
    assert.equal(freshResult.id, "cutout-fresh");
    assert.equal(freshResult.edgeStyle, "soft");
    epochClient.dispose();
  } finally {
    (globalThis as Record<string, unknown>).window = prevGlobals.window;
    (globalThis as Record<string, unknown>).Worker = prevGlobals.Worker;
    (globalThis as Record<string, unknown>).OffscreenCanvas = prevGlobals.OffscreenCanvas;
  }
});
