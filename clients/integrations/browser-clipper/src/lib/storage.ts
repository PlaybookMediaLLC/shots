import { z } from 'zod'
import {
  storedSettingsSchema,
  voiceSampleItemSchema,
  type StoredSettings,
  type VoiceSampleItem,
} from './types'

const SETTINGS_KEY = 'shotsClipperSettings'
const VOICE_TRAY_KEY = 'shotsClipperVoiceTray'
const MAX_VOICE_SAMPLES = 20

type StorageAreaLike = {
  get: (keys: string | string[]) => Promise<Record<string, unknown>>
  set: (items: Record<string, unknown>) => Promise<void>
  remove: (keys: string | string[]) => Promise<void>
}

function getStorageArea(): StorageAreaLike {
  return browser.storage.local
}

export async function loadSettings(storage: StorageAreaLike = getStorageArea()): Promise<StoredSettings> {
  const raw = await storage.get([SETTINGS_KEY, 'shotsOrigin', 'shotsApiKey'])
  const nested = raw[SETTINGS_KEY]
  if (nested && typeof nested === 'object') {
    const parsed = storedSettingsSchema.safeParse(nested)
    if (parsed.success) return parsed.data
  }
  // Smoothly migrate v0.1.0 storage keys if present.
  return storedSettingsSchema.parse({
    origin: typeof raw.shotsOrigin === 'string' && raw.shotsOrigin ? raw.shotsOrigin : undefined,
    apiKey: typeof raw.shotsApiKey === 'string' ? raw.shotsApiKey : undefined,
  })
}

export async function saveSettings(
  patch: Partial<StoredSettings>,
  storage: StorageAreaLike = getStorageArea()
): Promise<StoredSettings> {
  const current = await loadSettings(storage)
  const next = storedSettingsSchema.parse({ ...current, ...patch })
  await storage.set({ [SETTINGS_KEY]: next })
  return next
}

export async function loadVoiceTray(
  storage: StorageAreaLike = getStorageArea()
): Promise<VoiceSampleItem[]> {
  const raw = await storage.get(VOICE_TRAY_KEY)
  const parsed = z.array(voiceSampleItemSchema).safeParse(raw[VOICE_TRAY_KEY])
  return parsed.success ? parsed.data : []
}

export async function addVoiceSample(
  item: Omit<VoiceSampleItem, 'id' | 'savedAt'> & { id?: string; savedAt?: string },
  storage: StorageAreaLike = getStorageArea()
): Promise<{ items: VoiceSampleItem[]; added: boolean }> {
  const existing = await loadVoiceTray(storage)
  const normalizedText = item.text.trim()
  if (!normalizedText) return { items: existing, added: false }

  const duplicate = existing.some(
    (entry) =>
      entry.text.trim() === normalizedText ||
      (item.sourceUrl &&
        entry.sourceUrl === item.sourceUrl &&
        entry.text.slice(0, 80) === normalizedText.slice(0, 80))
  )
  if (duplicate) return { items: existing, added: false }

  const nextItem: VoiceSampleItem = voiceSampleItemSchema.parse({
    ...item,
    id: item.id ?? crypto.randomUUID(),
    text: normalizedText.slice(0, 5_000),
    savedAt: item.savedAt ?? new Date().toISOString(),
  })
  const next = [nextItem, ...existing].slice(0, MAX_VOICE_SAMPLES)
  await storage.set({ [VOICE_TRAY_KEY]: next })
  return { items: next, added: true }
}

export async function removeVoiceSample(
  id: string,
  storage: StorageAreaLike = getStorageArea()
): Promise<VoiceSampleItem[]> {
  const existing = await loadVoiceTray(storage)
  const next = existing.filter((item) => item.id !== id)
  await storage.set({ [VOICE_TRAY_KEY]: next })
  return next
}

export async function clearVoiceTray(
  storage: StorageAreaLike = getStorageArea()
): Promise<void> {
  await storage.remove(VOICE_TRAY_KEY)
}
