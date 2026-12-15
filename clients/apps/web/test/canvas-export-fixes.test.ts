import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { computeElementBoxPatch } from '@/components/canvas/elements/ElementLayer'
import { resizedRect } from '@/components/canvas-workspace/CanvasBoard'
import { BackgroundRemovalClient } from '@/lib/background-removal/client'
import {
  BackgroundRemovalError,
  type WorkerRequest,
  type WorkerResponse,
} from '@/lib/background-removal/types'
import { designDocumentSchema } from '@/lib/design/document'
import {
  acquireFFmpegLock,
  cachedToBlobURL,
  encodeWithFFmpeg,
  FFmpegVideoEncoder,
} from '@/lib/export/ffmpeg-encoder'
import { processWithSharp } from '@/lib/export/sharp-client'
import { encodeFramesToMP4, WebCodecsVideoEncoder } from '@/lib/export/webcodecs-encoder'
import { rememberedPublication, rememberPublication } from '@/lib/platform/publish-handoff'
import { pickDesignSources } from '@/lib/render/protocol'
import { createDefaultRecipe, resolveOutputDimensions } from '@/lib/video-studio/recipe'

const WEB_ROOT = process.cwd()

function readWebFile(relPath: string): string {
  return readFileSync(path.join(WEB_ROOT, relPath), 'utf8')
}

test('[R5-4] cachedToBlobURL rejects non-OK HTTP responses, never caches them, and evicts poisoned cache entries', async () => {
  const store = new Map<string, Response>()
  const fakeCache = {
    match: async (key: string) => store.get(key),
    put: async (key: string, value: Response) => {
      store.set(key, value)
    },
    delete: async (key: string) => store.delete(key),
  }

  const origCaches = globalThis.caches
  const origFetch = globalThis.fetch
  const origCreateObjectURL = URL.createObjectURL
  let createdCount = 0

  Object.defineProperty(globalThis, 'caches', {
    configurable: true,
    value: { open: async () => fakeCache },
  })
  URL.createObjectURL = () => `blob:test-${++createdCount}`

  try {
    let fetchAttempt = 0
    globalThis.fetch = (async () => {
      fetchAttempt++
      if (fetchAttempt === 1) {
        return new Response('<html>503</html>', { status: 503 })
      }
      return new Response('wasm-bytes', { status: 200 })
    }) as typeof fetch

    await assert.rejects(
      () => cachedToBlobURL('https://unpkg.com/test/core.wasm', 'application/wasm'),
      /503/
    )
    assert.equal(store.size, 0, '503 response must not be cached')

    const okUrl = await cachedToBlobURL('https://unpkg.com/test/core.wasm', 'application/wasm')
    assert.match(okUrl, /^blob:test-/)
    assert.equal(store.size, 1, '200 response should be cached')

    // Poison cache with a stale 502 entry and verify eviction + refetch.
    store.set('https://unpkg.com/test/poisoned.js', new Response('bad gateway', { status: 502 }))
    let poisonedFetches = 0
    globalThis.fetch = (async () => {
      poisonedFetches++
      return new Response('console.log(1)', { status: 200 })
    }) as typeof fetch

    const recoveredUrl = await cachedToBlobURL(
      'https://unpkg.com/test/poisoned.js',
      'text/javascript'
    )
    assert.match(recoveredUrl, /^blob:test-/)
    assert.equal(poisonedFetches, 1, 'poisoned cached 502 must be evicted and refetched')
    assert.equal(store.get('https://unpkg.com/test/poisoned.js')?.ok, true)
  } finally {
    Object.defineProperty(globalThis, 'caches', { configurable: true, value: origCaches })
    globalThis.fetch = origFetch
    URL.createObjectURL = origCreateObjectURL
  }
})

test('[R5-5] FFmpegVideoEncoder rejects null toBlob, checks exitCode without audio, and always releases exportLock', async () => {
  // 1. Pre-exec failure (GIF + audio) releases exportLock.
  const gifEncoder = new FFmpegVideoEncoder({
    width: 320,
    height: 240,
    fps: 30,
    format: 'gif',
    audio: {} as AudioBuffer,
  })
  const releaseGif = await acquireFFmpegLock()
  Object.assign(gifEncoder, {
    ffmpeg: {
      on() {},
      off() {},
      writeFile: async () => {},
      deleteFile: async () => {},
      exec: async () => 0,
      readFile: async () => new Uint8Array(),
    },
    releaseLock: releaseGif,
  })

  await assert.rejects(() => gifEncoder.encode(), /GIF cannot carry audio/)
  const afterGif = await acquireFFmpegLock()
  afterGif()

  // 2. Non-zero exitCode WITHOUT audio rejects AND releases exportLock.
  const mp4Encoder = new FFmpegVideoEncoder({
    width: 320,
    height: 240,
    fps: 30,
    format: 'mp4',
  })
  const releaseMp4 = await acquireFFmpegLock()
  Object.assign(mp4Encoder, {
    ffmpeg: {
      on() {},
      off() {},
      writeFile: async () => {},
      deleteFile: async () => {},
      exec: async () => 1,
      readFile: async () => new Uint8Array([1, 2, 3]),
    },
    releaseLock: releaseMp4,
  })

  await assert.rejects(() => mp4Encoder.encode(), /exit code 1/)
  const afterMp4 = await acquireFFmpegLock()
  afterMp4()

  // 3. Null canvas.toBlob rejects cleanly.
  const nullBlobEncoder = new FFmpegVideoEncoder({ width: 320, height: 240, fps: 30 })
  Object.assign(nullBlobEncoder, {
    ffmpeg: {
      writeFile: async () => {},
      deleteFile: async () => {},
      on() {},
      off() {},
    },
  })
  const fakeCanvas = {
    toBlob: (cb: (b: Blob | null) => void) => cb(null),
  } as unknown as HTMLCanvasElement
  await assert.rejects(() => nullBlobEncoder.addFrame(fakeCanvas), /Failed to encode frame/)
  await assert.rejects(() => nullBlobEncoder.addSlide(fakeCanvas, 1), /Failed to encode slide/)

  // 4. encodeWithFFmpeg disposes encoder in finally when addFrame fails.
  let disposed = false
  const origInit = FFmpegVideoEncoder.prototype.initialize
  const origAddFrame = FFmpegVideoEncoder.prototype.addFrame
  const origDispose = FFmpegVideoEncoder.prototype.dispose
  FFmpegVideoEncoder.prototype.initialize = async function () {}
  FFmpegVideoEncoder.prototype.addFrame = async function () {
    throw new Error('boom during addFrame')
  }
  FFmpegVideoEncoder.prototype.dispose = async function () {
    disposed = true
  }
  try {
    await assert.rejects(
      () => encodeWithFFmpeg([fakeCanvas], { width: 320, height: 240, fps: 30 }),
      /boom during addFrame/
    )
    assert.equal(disposed, true)
  } finally {
    FFmpegVideoEncoder.prototype.initialize = origInit
    FFmpegVideoEncoder.prototype.addFrame = origAddFrame
    FFmpegVideoEncoder.prototype.dispose = origDispose
  }
})

test('[R5-6] WebCodecsVideoEncoder aborts backpressure on async encoder error and closes encoder on finalize failure', async () => {
  const origVideoEncoder = globalThis.VideoEncoder
  const origVideoFrame = globalThis.VideoFrame
  const origOffscreenCanvas = globalThis.OffscreenCanvas

  let lastErrorCb: ((err: Error) => void) | null = null
  let closeCalls = 0
  let queueSize = 10
  let encoderState: 'configured' | 'closed' = 'configured'

  class FakeVideoEncoder {
    static async isConfigSupported() {
      return { supported: true }
    }
    state: 'configured' | 'closed' = 'configured'
    get encodeQueueSize() {
      return queueSize
    }
    constructor(init: { output: () => void; error: (err: Error) => void }) {
      lastErrorCb = init.error
    }
    configure() {}
    encode() {
      this.state = encoderState
    }
    async flush() {
      throw new Error('flush failed')
    }
    close() {
      closeCalls++
      this.state = 'closed'
      encoderState = 'closed'
    }
  }

  class FakeVideoFrame {
    closed = false
    close() {
      this.closed = true
    }
  }

  class FakeOffscreenCanvas {
    width: number
    height: number
    constructor(w: number, h: number) {
      this.width = w
      this.height = h
    }
    getContext() {
      return { drawImage() {}, putImageData() {} }
    }
  }

  Object.defineProperty(globalThis, 'VideoEncoder', { configurable: true, value: FakeVideoEncoder })
  Object.defineProperty(globalThis, 'VideoFrame', { configurable: true, value: FakeVideoFrame })
  Object.defineProperty(globalThis, 'OffscreenCanvas', {
    configurable: true,
    value: FakeOffscreenCanvas,
  })

  try {
    const encoder = new WebCodecsVideoEncoder({ width: 128, height: 128, fps: 30 })
    await encoder.initialize()

    const canvas = { width: 128, height: 128 } as HTMLCanvasElement
    // Trigger async encoder error shortly after backpressure begins.
    setTimeout(() => {
      lastErrorCb?.(new Error('hardware encoder died'))
    }, 15)

    await assert.rejects(() => encoder.encodeFromCanvas(canvas, 0), /hardware encoder died/)
    // finalize() should reject with encoderError and close the encoder in finally.
    await assert.rejects(() => encoder.finalize(), /hardware encoder died/)
    assert.equal(closeCalls, 1)

    // Verify encodeFramesToMP4 closes encoder on failure.
    closeCalls = 0
    queueSize = 0
    encoderState = 'configured'
    await assert.rejects(
      () => encodeFramesToMP4([{ canvas }], { width: 128, height: 128, fps: 30 }),
      /flush failed/
    )
    assert.equal(closeCalls, 1)
  } finally {
    Object.defineProperty(globalThis, 'VideoEncoder', {
      configurable: true,
      value: origVideoEncoder,
    })
    Object.defineProperty(globalThis, 'VideoFrame', { configurable: true, value: origVideoFrame })
    Object.defineProperty(globalThis, 'OffscreenCanvas', {
      configurable: true,
      value: origOffscreenCanvas,
    })
  }
})

test('[R5-7] processWithSharp does not leak an unrevoked blob URL unless explicitly requested', async () => {
  const origCreateObjectURL = URL.createObjectURL
  let createdUrls = 0
  URL.createObjectURL = () => {
    createdUrls++
    return `blob:sharp-${createdUrls}`
  }
  const fakeCanvas = {
    toBlob: (cb: (b: Blob | null) => void, mimeType?: string) => {
      cb(new Blob(['png-bytes'], { type: mimeType ?? 'image/png' }))
    },
  } as unknown as HTMLCanvasElement

  try {
    const res = await processWithSharp(fakeCanvas, 'png', 'high', { skipApi: true })
    assert.equal(res.dataURL, undefined)
    assert.equal(createdUrls, 0)

    const optIn = await processWithSharp(fakeCanvas, 'png', 'high', {
      skipApi: true,
      createObjectUrl: true,
    })
    assert.equal(optIn.dataURL, 'blob:sharp-1')
    assert.equal(createdUrls, 1)
  } finally {
    URL.createObjectURL = origCreateObjectURL
  }
})

test('[R5-10] BackgroundRemovalClient aborts after startup await and separates concurrent restyle request IDs', async () => {
  const origWindow = globalThis.window
  const origWorker = globalThis.Worker
  const origOffscreenCanvas = globalThis.OffscreenCanvas

  const posted: WorkerRequest[] = []
  let onWorkerMessage: ((event: MessageEvent<WorkerResponse>) => void) | null = null

  class FakeWorker {
    set onmessage(handler: ((event: MessageEvent<WorkerResponse>) => void) | null) {
      onWorkerMessage = handler
    }
    get onmessage() {
      return onWorkerMessage
    }
    onerror: ((event: unknown) => void) | null = null
    postMessage(msg: WorkerRequest) {
      posted.push(msg)
    }
    terminate() {}
  }

  const emitWorker = (data: WorkerResponse) => {
    onWorkerMessage?.({ data } as MessageEvent<WorkerResponse>)
  }

  Object.defineProperty(globalThis, 'window', { configurable: true, value: {} })
  Object.defineProperty(globalThis, 'Worker', { configurable: true, value: FakeWorker })
  Object.defineProperty(globalThis, 'OffscreenCanvas', { configurable: true, value: class {} })

  try {
    const client = new BackgroundRemovalClient()
    const controller = new AbortController()
    const removePromise = client.remove(new Blob(['img'], { type: 'image/png' }), {
      edgeStyle: 'crisp',
      signal: controller.signal,
    })

    // Abort BEFORE worker becomes ready.
    controller.abort()
    emitWorker({ type: 'ready' })

    await assert.rejects(
      () => removePromise,
      (err: unknown) => err instanceof BackgroundRemovalError && err.code === 'aborted'
    )
    assert.equal(
      posted.some((m) => m.type === 'remove'),
      false,
      'aborted remove must not post work to worker after startup resolves'
    )

    // Issue two overlapping restyle() calls for the same cutout ID.
    const cutoutId = 'cutout-42'
    const pSoft = client.restyle(cutoutId, 'soft')
    const pCrisp = client.restyle(cutoutId, 'crisp')
    await Promise.resolve()

    const restyleMsgs = posted.filter(
      (m): m is Extract<WorkerRequest, { type: 'restyle' }> => m.type === 'restyle'
    )
    assert.equal(restyleMsgs.length, 2)
    assert.notEqual(
      restyleMsgs[0]!.id,
      restyleMsgs[1]!.id,
      'restyle calls must have distinct request IDs'
    )
    assert.equal(restyleMsgs[0]!.cutoutId, cutoutId)
    assert.equal(restyleMsgs[1]!.cutoutId, cutoutId)

    // Respond out-of-order: crisp finishes before soft.
    emitWorker({
      type: 'result',
      id: restyleMsgs[1]!.id,
      cutoutId,
      blob: new Blob(['crisp']),
      width: 100,
      height: 100,
      backend: 'wasm',
      edgeStyle: 'crisp',
      elapsedMs: 10,
    })
    emitWorker({
      type: 'result',
      id: restyleMsgs[0]!.id,
      cutoutId,
      blob: new Blob(['soft']),
      width: 100,
      height: 100,
      backend: 'wasm',
      edgeStyle: 'soft',
      elapsedMs: 12,
    })

    const [softRes, crispRes] = await Promise.all([pSoft, pCrisp])
    assert.equal(softRes.edgeStyle, 'soft')
    assert.equal(softRes.id, cutoutId)
    assert.equal(crispRes.edgeStyle, 'crisp')
    assert.equal(crispRes.id, cutoutId)
  } finally {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: origWindow })
    Object.defineProperty(globalThis, 'Worker', { configurable: true, value: origWorker })
    Object.defineProperty(globalThis, 'OffscreenCanvas', {
      configurable: true,
      value: origOffscreenCanvas,
    })
  }
})

test('[R5-11] resolveOutputDimensions returns finite even dimensions when source dimensions are 0', () => {
  const noUpscaleFalse = resolveOutputDimensions(
    { width: 0, height: 0 },
    createDefaultRecipe({ avoidUpscale: false })
  )
  assert.ok(Number.isFinite(noUpscaleFalse.width) && noUpscaleFalse.width >= 2)
  assert.ok(Number.isFinite(noUpscaleFalse.height) && noUpscaleFalse.height >= 2)
  assert.equal(noUpscaleFalse.width % 2, 0)
  assert.equal(noUpscaleFalse.height % 2, 0)

  const verticalPreset = resolveOutputDimensions(
    { width: 0, height: 0 },
    createDefaultRecipe({ avoidUpscale: true, aspectPreset: '9:16', reframeMode: 'blur_pad' })
  )
  assert.ok(verticalPreset.width >= 500 && verticalPreset.height >= 500)
  assert.equal(verticalPreset.width % 2, 0)
  assert.equal(verticalPreset.height % 2, 0)
})

test('[R5-canvas-3] rememberPublication / rememberedPublication ignore empty scope', () => {
  rememberPublication('', { assetId: 'asset-empty', revision: 'rev-empty' })
  rememberPublication('   ', { assetId: 'asset-space', revision: 'rev-empty' })
  assert.equal(rememberedPublication('', 'rev-empty'), undefined)
  assert.equal(rememberedPublication('   ', 'rev-empty'), undefined)

  rememberPublication('org-alpha', { assetId: 'asset-a', revision: 'rev-shared' })
  assert.equal(rememberedPublication('org-alpha', 'rev-shared')?.assetId, 'asset-a')
  assert.equal(rememberedPublication('org-beta', 'rev-shared'), undefined)
})

test('[R5-canvas-5] computeElementBoxPatch guards 0/0 = NaN at Scale=0% keyframes', () => {
  const patch = computeElementBoxPatch(
    { width: 0, height: 0, left: 400, top: 300 },
    { canvasW: 1600, canvasH: 1200 },
    { width: 0.25, height: 0.15, x: 0.5, y: 0.5 },
    { width: 0, height: 0, x: 0.5, y: 0.5 }
  )
  assert.ok(patch !== null)
  assert.equal(patch.width, 0.25)
  assert.equal(patch.height, 0.15)
  assert.ok(Number.isFinite(patch.x) && Number.isFinite(patch.y))

  assert.equal(
    computeElementBoxPatch(
      { width: Number.NaN, height: 100, left: 0, top: 0 },
      { canvasW: 1600, canvasH: 1200 },
      { width: 0.2, height: 0.2, x: 0.5, y: 0.5 },
      { width: 0.2, height: 0.2, x: 0.5, y: 0.5 }
    ),
    null
  )
})

test('[R7B-1] pickDesignSources avoids ZodError on large/background data URLs and scopes per artboard', () => {
  const bgId = '11111111-1111-4111-8111-111111111111'
  const imgId = '22222222-2222-4222-8222-222222222222'
  const otherId = '33333333-3333-4333-8333-333333333333'

  const doc = designDocumentSchema.parse({
    version: 2,
    canvas: { width: 1600, height: 1200 },
    background: { type: 'image', value: `asset:${bgId}` },
    image: { src: `asset:${imgId}` },
  })

  const sources = {
    [`asset:${bgId}`]: `data:image/png;base64,${'A'.repeat(1_000)}`,
    [`asset:${imgId}`]: `data:image/png;base64,${'B'.repeat(4_500_000)}`,
    [`asset:${otherId}`]: `data:image/png;base64,${'C'.repeat(2_000)}`,
  }

  const picked = pickDesignSources(doc, sources)
  assert.deepEqual(Object.keys(picked).sort(), [`asset:${bgId}`, `asset:${imgId}`].sort())
  assert.equal(doc.background?.value, `asset:${bgId}`)
  assert.equal(doc.image?.src, `asset:${imgId}`)
})

test('[R5-canvas-7] resizedRect proportionally clamps keepRatio drags into valid canvas pixel bounds', () => {
  // Wide artboard dragged to minimum width
  const wideMin = resizedRect(
    {
      kind: 'resize',
      pointerId: 1,
      id: 'a1',
      handle: 'e',
      start: { x: 3000, y: 250 },
      rect: { x: 0, y: 0, width: 3000, height: 500 },
      keepRatio: true,
    },
    { x: 64, y: 250 },
    true,
    null
  )
  assert.ok(wideMin.width >= 64 && wideMin.width <= 8192)
  assert.ok(wideMin.height >= 64 && wideMin.height <= 8192)
  assert.equal(wideMin.width, 384)
  assert.equal(wideMin.height, 64)

  // Tall artboard dragged toward oversized width
  const tallMax = resizedRect(
    {
      kind: 'resize',
      pointerId: 1,
      id: 'a2',
      handle: 'e',
      start: { x: 1000, y: 1500 },
      rect: { x: 0, y: 0, width: 1000, height: 3000 },
      keepRatio: true,
    },
    { x: 5000, y: 1500 },
    true,
    null
  )
  assert.ok(tallMax.width >= 64 && tallMax.width <= 8192)
  assert.ok(tallMax.height >= 64 && tallMax.height <= 8192)
  assert.equal(tallMax.height, 8192)
  assert.equal(tallMax.width, 2731)

  // Extreme aspect ratio still obeys final [16, 8192] schema safeguard
  const extreme = resizedRect(
    {
      kind: 'resize',
      pointerId: 1,
      id: 'a3',
      handle: 'e',
      start: { x: 8192, y: 16 },
      rect: { x: 0, y: 0, width: 8192, height: 32 },
      keepRatio: true,
    },
    { x: 64, y: 16 },
    true,
    null
  )
  assert.ok(extreme.width >= 16 && extreme.width <= 8192)
  assert.ok(extreme.height >= 16 && extreme.height <= 8192)
})

test('[R5-canvas-1/2/4/6/8 & R6-3 & R7B-2] UI component lifecycle & event guards stay intact', () => {
  const svgLayer = readWebFile('components/canvas/html/SVGAnnotationLayer.tsx')
  assert.match(svgLayer, /pointerEvents:\s*isToolActive\s*\?\s*'auto'\s*:\s*'none'/)

  const publishBtn = readWebFile('components/editor/publish/PublishButton.tsx')
  assert.match(publishBtn, /hasMotionContent\(state\.motion\)/)
  assert.match(publishBtn, /state\.animationClips\.length\s*>\s*0/)
  assert.match(publishBtn, /scope:\s*workspace\s*\?\?\s*''/)

  const clientCanvas = readWebFile('components/canvas/ClientCanvas.tsx')
  assert.match(clientCanvas, /let cancelled = false/)
  assert.match(clientCanvas, /img\.onload = null/)
  assert.match(clientCanvas, /img\.onerror = null/)

  const canvasPrint = readWebFile('components/canvas-workspace/CanvasPrint.tsx')
  assert.match(canvasPrint, /listenerReady/)
  assert.match(canvasPrint, /type:\s*'ping'/)
  assert.match(canvasPrint, /sources:\s*artboard\.sources/)

  const localHost = readWebFile('components/design/LocalRenderHost.tsx')
  assert.match(localHost, /message\.type === 'ping'/)
  assert.match(localHost, /img\.decode\(\)/)
  assert.match(localHost, /await nextPaint\(\)/)
  assert.match(localHost, /URL\.revokeObjectURL\(url\)/)
  assert.match(localHost, /sources=\{job\.sources\}/)

  const printPage = readWebFile('app/[locale]/render/canvas/[canvasId]/page.tsx')
  assert.doesNotMatch(printPage, /mapDesignSources/)
  assert.match(printPage, /pickDesignSources\(artboard\.document,\s*sources\)/)

  const canvasBoard = readWebFile('components/canvas-workspace/CanvasBoard.tsx')
  assert.match(canvasBoard, /data-local-dropzone=""/)
  assert.match(
    canvasBoard,
    /actions\.resize\(gesture\.id,\s*rect\.width,\s*rect\.height\)\s*!==\s*false/
  )

  const canvasWorkspace = readWebFile('components/canvas-workspace/CanvasWorkspace.tsx')
  assert.match(canvasWorkspace, /document\.addEventListener\('paste',\s*paste\)/)
  assert.match(canvasWorkspace, /document\.removeEventListener\('paste',\s*paste\)/)

  const videoStudio = readWebFile('components/video-studio/VideoStudioApp.tsx')
  assert.match(videoStudio, /batchAbortRef\.current\?\.abort\(\)/)
  assert.match(videoStudio, /probeRunRef\.current !== probeRunId/)

  const mockupRenderer = readWebFile('components/mockups/MockupRenderer.tsx')
  assert.match(mockupRenderer, /cropCleanupRef\.current\?\.\(\)/)
  assert.match(mockupRenderer, /window\.addEventListener\("pointercancel",\s*handleEnd\)/)
  assert.match(mockupRenderer, /window\.addEventListener\("blur",\s*handleEnd\)/)

  const layerSelection = readWebFile('components/canvas-workspace/LayerSelection.tsx')
  assert.match(layerSelection, /stopActivePointer\?\.\(\)/)
  assert.match(layerSelection, /window\.addEventListener\('blur',\s*cancel\)/)

  const storeGroups = readWebFile('components/canvas-workspace/StoreGroups.tsx')
  assert.match(storeGroups, /dragCleanupRef\.current\?\.\(\)/)
  assert.match(storeGroups, /window\.addEventListener\('pointercancel',\s*cancel\)/)
  assert.match(storeGroups, /window\.addEventListener\('blur',\s*cancel\)/)
})
