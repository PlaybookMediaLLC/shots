import { createHash } from 'node:crypto'
import { describe, expect, it, vi } from 'vitest'
import {
  clearPendingCapture,
  loadPendingCapture,
  PENDING_CAPTURE_TTL_MS,
  savePendingCapture,
  type CaptureStoreAdapter,
  type PendingCapture,
} from '../src/lib/capture/capture-store'
import {
  blobToArrayBuffer,
  buildCaptureFilename,
  clampCropRect,
  cropBlobInDocument,
  dataUrlToBlob,
  renderRedactedPng,
  sha256Hex,
} from '../src/lib/capture/screenshot'
import {
  addVoiceSample,
  clearVoiceTray,
  loadSettings,
  loadVoiceTray,
  removeVoiceSample,
  saveSettings,
} from '../src/lib/storage'

function createMemoryStorage() {
  const map = new Map<string, unknown>()
  return {
    async get(keys: string | string[]) {
      const list = Array.isArray(keys) ? keys : [keys]
      const out: Record<string, unknown> = {}
      for (const key of list) {
        if (map.has(key)) out[key] = map.get(key)
      }
      return out
    },
    async set(items: Record<string, unknown>) {
      for (const [key, value] of Object.entries(items)) {
        map.set(key, value)
      }
    },
    async remove(keys: string | string[]) {
      const list = Array.isArray(keys) ? keys : [keys]
      for (const key of list) map.delete(key)
    },
  }
}

function createMemoryCaptureAdapter(): CaptureStoreAdapter {
  let current: PendingCapture | null = null
  return {
    async get() {
      return current
    },
    async set(capture) {
      current = capture
    },
    async clear() {
      current = null
    },
  }
}

describe('storage & Voice DNA tray', () => {
  it('migrates legacy v0.1.0 keys, recovers from corrupted storage, and persists updated settings', async () => {
    const store = createMemoryStorage()
    await store.set({ shotsOrigin: 'http://localhost:3000', shotsApiKey: 'shots_legacy' })

    const migrated = await loadSettings(store)
    expect(migrated.origin).toBe('http://localhost:3000')
    expect(migrated.apiKey).toBe('shots_legacy')
    expect(migrated.includeFrontmatter).toBe(true)

    const updated = await saveSettings({ obsidianVault: 'MyVault' }, store)
    expect(updated.obsidianVault).toBe('MyVault')
    expect((await loadSettings(store)).obsidianVault).toBe('MyVault')

    await store.set({ shotsClipperVoiceTray: 'corrupted-not-an-array' })
    expect(await loadVoiceTray(store)).toEqual([])
  })

  it('rejects blank samples, deduplicates exact and URL+prefix matches, caps at 20 LIFO, and truncates to 5000 chars', async () => {
    const store = createMemoryStorage()

    const blank = await addVoiceSample(
      { title: 'Empty', text: '   ', sourceUrl: 'https://x.com/me/status/0', platform: 'x' },
      store
    )
    expect(blank.added).toBe(false)

    const longPrefix = 'A'.repeat(90)
    const first = await addVoiceSample(
      {
        title: 'Post 1',
        text: `${longPrefix} ending one`,
        sourceUrl: 'https://x.com/me/status/1',
        platform: 'x',
        authorHandle: '@me',
      },
      store
    )
    expect(first.added).toBe(true)

    const nearDup = await addVoiceSample(
      {
        title: 'Post 1 edited tail',
        text: `${longPrefix} ending two`,
        sourceUrl: 'https://x.com/me/status/1',
        platform: 'x',
      },
      store
    )
    expect(nearDup.added).toBe(false)

    const oversized = await addVoiceSample(
      {
        title: 'Long Post',
        text: 'Z'.repeat(6_000),
        sourceUrl: 'https://x.com/me/status/big',
        platform: 'x',
      },
      store
    )
    expect(oversized.items[0]?.text.length).toBe(5_000)

    for (let i = 2; i <= 25; i += 1) {
      await addVoiceSample(
        {
          title: `Post ${i}`,
          text: `Unique writing sample number ${i}`,
          sourceUrl: `https://x.com/me/status/${i}`,
          platform: 'x',
        },
        store
      )
    }

    const loaded = await loadVoiceTray(store)
    expect(loaded).toHaveLength(20)
    expect(loaded[0]?.title).toBe('Post 25')
    expect(loaded.some((item) => item.title === 'Post 1')).toBe(false)

    const afterRemove = await removeVoiceSample(loaded[0]!.id, store)
    expect(afterRemove).toHaveLength(19)
    expect(afterRemove[0]?.title).toBe('Post 24')

    await clearVoiceTray(store)
    expect(await loadVoiceTray(store)).toEqual([])
  })

  it('stores pending captures with TTL and auto-expires stale captures', async () => {
    const adapter = createMemoryCaptureAdapter()
    const blob = new Blob([new Uint8Array([1, 2, 3])], { type: 'image/png' })
    const startMs = 1_700_000_000_000

    await savePendingCapture(
      {
        blob,
        sourceUrl: 'https://app.example.com/settings',
        width: 1440,
        height: 900,
        capturedAt: '2026-12-04T10:00:00.000Z',
      },
      adapter,
      startMs
    )

    const fresh = await loadPendingCapture(adapter, startMs + 1000)
    expect(fresh?.sourceUrl).toBe('https://app.example.com/settings')

    const expired = await loadPendingCapture(adapter, startMs + PENDING_CAPTURE_TTL_MS + 1)
    expect(expired).toBeNull()
    expect(await adapter.get()).toBeNull()

    await clearPendingCapture(adapter)
  })
})

describe('screenshot helpers & redaction', () => {
  it('scales crop rectangles across Retina and <100% zoom DPR and clamps inside viewport bounds', () => {
    expect(
      clampCropRect(
        { x: 100, y: 50, width: 400, height: 300, devicePixelRatio: 2 },
        1920,
        1080
      )
    ).toEqual({ sx: 200, sy: 100, sw: 800, sh: 600 })

    expect(
      clampCropRect(
        { x: 200, y: 100, width: 400, height: 200, devicePixelRatio: 0.75 },
        1440,
        900
      )
    ).toEqual({ sx: 150, sy: 75, sw: 300, sh: 150 })

    expect(
      clampCropRect(
        { x: 900, y: 500, width: 500, height: 400, devicePixelRatio: 2 },
        1920,
        1080
      )
    ).toEqual({ sx: 1800, sy: 1000, sw: 120, sh: 80 })
  })

  it('computes exact SHA-256 hex digest, converts PNG data URLs, and builds safe filenames', async () => {
    const expected = createHash('sha256').update('shots').digest('hex')
    const digest = await sha256Hex(new TextEncoder().encode('shots').buffer)
    expect(digest).toBe(expected)

    const blob = await dataUrlToBlob('data:image/png;base64,c2hvdHM=')
    expect(blob.type).toBe('image/png')
    expect(new TextDecoder().decode(await blobToArrayBuffer(blob))).toBe('shots')

    expect(buildCaptureFilename('https://app.acme.io/reports')).toMatch(
      /^shots-app-acme-io-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.png$/
    )
  })

  it('fast-paths unredacted PNGs without canvas allocation and bakes #09090b redactions after drawImage', async () => {
    const sourceBlob = new Blob([new TextEncoder().encode('raw-png-bytes')], { type: 'image/png' })
    const fast = await renderRedactedPng(sourceBlob, [])
    expect(fast.blob).toBe(sourceBlob)
    expect(fast.sha256).toBe(createHash('sha256').update('raw-png-bytes').digest('hex'))

    const calls: string[] = []
    const fillRectCalls: [number, number, number, number][] = []
    let fillStyle = ''
    const redactedBytes = new TextEncoder().encode('redacted-png-bytes')

    const originalImage = globalThis.Image
    const originalCreateObjectURL = URL.createObjectURL
    const originalRevokeObjectURL = URL.revokeObjectURL
    const originalCreateElement = document.createElement.bind(document)

    class MockImage {
      naturalWidth = 1000
      naturalHeight = 500
      onload: (() => void) | null = null
      onerror: (() => void) | null = null
      set src(_value: string) {
        queueMicrotask(() => this.onload?.())
      }
    }

    globalThis.Image = MockImage as unknown as typeof Image
    URL.createObjectURL = vi.fn(() => 'blob:mock')
    URL.revokeObjectURL = vi.fn()
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string) => {
      if (tag !== 'canvas') return originalCreateElement(tag)
      const mockCanvas = {
        width: 0,
        height: 0,
        getContext: () => ({
          set fillStyle(value: string) {
            fillStyle = value
          },
          get fillStyle() {
            return fillStyle
          },
          drawImage: () => {
            calls.push('drawImage')
          },
          fillRect: (x: number, y: number, w: number, h: number) => {
            calls.push('fillRect')
            fillRectCalls.push([x, y, w, h])
          },
        }),
        toBlob: (cb: (blob: Blob | null) => void) => {
          cb(new Blob([redactedBytes], { type: 'image/png' }))
        },
      }
      return mockCanvas as unknown as HTMLCanvasElement
    }) as typeof document.createElement)

    try {
      const redacted = await renderRedactedPng(sourceBlob, [
        { x: 0.1, y: 0.2, width: 0.25, height: 0.1 },
      ])
      expect(calls).toEqual(['drawImage', 'fillRect'])
      expect(fillStyle).toBe('#09090b')
      expect(fillRectCalls).toEqual([[100, 100, 250, 50]])
      expect(redacted.sha256).toBe(createHash('sha256').update(redactedBytes).digest('hex'))

      const cropped = await cropBlobInDocument(sourceBlob, {
        x: 100,
        y: 50,
        width: 200,
        height: 100,
        devicePixelRatio: 2,
      })
      expect(cropped.width).toBe(400)
      expect(cropped.height).toBe(200)
    } finally {
      globalThis.Image = originalImage
      URL.createObjectURL = originalCreateObjectURL
      URL.revokeObjectURL = originalRevokeObjectURL
      vi.restoreAllMocks()
    }
  })
})
