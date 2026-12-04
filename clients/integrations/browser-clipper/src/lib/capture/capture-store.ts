import { z } from 'zod'
import { elementRectSchema, type ElementRect } from '../types'

const DB_NAME = 'shots-clipper-captures'
const STORE_NAME = 'pending'
const RECORD_KEY = 'latest'
export const PENDING_CAPTURE_TTL_MS = 30 * 60 * 1000

const pendingCaptureMetaSchema = z.object({
  sourceUrl: z.string(),
  width: z.number().int().positive().optional(),
  height: z.number().int().positive().optional(),
  cropRect: elementRectSchema.optional(),
  capturedAt: z.string(),
  expiresAt: z.number().int().positive(),
})

export type PendingCapture = {
  blob: Blob
  sourceUrl: string
  width?: number
  height?: number
  cropRect?: ElementRect
  capturedAt: string
  expiresAt: number
}

export type CaptureStoreAdapter = {
  get: () => Promise<PendingCapture | null>
  set: (capture: PendingCapture) => Promise<void>
  clear: () => Promise<void>
}

function openCaptureDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1)
    request.onupgradeneeded = () => {
      const db = request.result
      if (!db.objectStoreNames.contains(STORE_NAME)) {
        db.createObjectStore(STORE_NAME)
      }
    }
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error ?? new Error('Could not open capture store.'))
  })
}

async function idbTransaction<T>(
  mode: IDBTransactionMode,
  run: (store: IDBObjectStore) => IDBRequest<T>
): Promise<T> {
  const db = await openCaptureDb()
  try {
    return await new Promise<T>((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, mode)
      const req = run(tx.objectStore(STORE_NAME))
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => reject(req.error ?? new Error('IndexedDB request failed.'))
    })
  } finally {
    db.close()
  }
}

export const indexedDbCaptureStore: CaptureStoreAdapter = {
  async get(): Promise<PendingCapture | null> {
    if (typeof indexedDB === 'undefined') return null
    const raw = await idbTransaction<unknown>('readonly', (store) => store.get(RECORD_KEY))
    if (!raw || typeof raw !== 'object' || !('blob' in raw) || !(raw.blob instanceof Blob)) {
      return null
    }
    const meta = pendingCaptureMetaSchema.safeParse(raw)
    if (!meta.success) return null
    return { ...meta.data, blob: raw.blob }
  },
  async set(capture: PendingCapture): Promise<void> {
    if (typeof indexedDB === 'undefined') return
    await idbTransaction('readwrite', (store) => store.put(capture, RECORD_KEY))
  },
  async clear(): Promise<void> {
    if (typeof indexedDB === 'undefined') return
    await idbTransaction('readwrite', (store) => store.delete(RECORD_KEY))
  },
}

export async function savePendingCapture(
  input: Omit<PendingCapture, 'expiresAt'> & { expiresAt?: number },
  adapter: CaptureStoreAdapter = indexedDbCaptureStore,
  nowMs = Date.now()
): Promise<PendingCapture> {
  const record: PendingCapture = {
    ...input,
    expiresAt: input.expiresAt ?? nowMs + PENDING_CAPTURE_TTL_MS,
  }
  await adapter.set(record)
  return record
}

export async function loadPendingCapture(
  adapter: CaptureStoreAdapter = indexedDbCaptureStore,
  nowMs = Date.now()
): Promise<PendingCapture | null> {
  const record = await adapter.get()
  if (!record) return null
  if (record.expiresAt <= nowMs) {
    await adapter.clear()
    return null
  }
  return record
}

export async function clearPendingCapture(
  adapter: CaptureStoreAdapter = indexedDbCaptureStore
): Promise<void> {
  await adapter.clear()
}
