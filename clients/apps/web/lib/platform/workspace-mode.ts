'use client'

import { useCallback, useSyncExternalStore } from 'react'
import type { PlatformArea } from '@/lib/platform/navigation'
import {
  areaDefaultMode,
  parseWorkspaceMode,
  WORKSPACE_MODE_COOKIE,
  WORKSPACE_MODE_STORAGE_KEY,
  workspaceModeSchema,
  type WorkspaceMode,
} from '@/lib/platform/workspace-mode-shared'

export {
  areaDefaultMode,
  parseWorkspaceMode,
  WORKSPACE_MODE_COOKIE,
  WORKSPACE_MODE_STORAGE_KEY,
  workspaceModeSchema,
  type WorkspaceMode,
}

// `undefined` = not yet read from storage; `null` = read and confirmed unset.
let memoryMode: WorkspaceMode | null | undefined = undefined
const listeners = new Set<() => void>()

function emitChange(): void {
  listeners.forEach((listener) => listener())
}

/**
 * Read the saved workspace mode safely from storage (or cached in-memory value).
 * Returns null when unset, invalid, or storage is inaccessible.
 */
export function readWorkspaceMode(storage?: Pick<Storage, 'getItem'> | null): WorkspaceMode | null {
  if (storage === undefined && memoryMode !== undefined) return memoryMode
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    if (!target) return storage === undefined ? (memoryMode ?? null) : null
    const parsed = workspaceModeSchema.safeParse(target.getItem(WORKSPACE_MODE_STORAGE_KEY))
    const value = parsed.success ? parsed.data : null
    if (storage === undefined) memoryMode = value
    return value
  } catch {
    return storage === undefined ? (memoryMode ?? null) : null
  }
}

/** Persist the active workspace mode safely (localStorage + SSR cookie) and notify subscribers. */
export function writeWorkspaceMode(
  mode: WorkspaceMode,
  storage?: Pick<Storage, 'setItem'> | null
): void {
  const valid = workspaceModeSchema.parse(mode)
  if (storage === undefined && memoryMode === valid) return
  if (storage === undefined) memoryMode = valid
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    target?.setItem(WORKSPACE_MODE_STORAGE_KEY, valid)
  } catch {
    // Storage unavailable; in-memory preference still survives this session.
  }
  if (storage === undefined && typeof document !== 'undefined') {
    try {
      document.cookie = `${WORKSPACE_MODE_COOKIE}=${valid}; Path=/; Max-Age=31536000; SameSite=Lax`
    } catch {
      // Cookie write blocked; localStorage/in-memory state still applies.
    }
  }
  if (storage === undefined) emitChange()
}

/** Reset the in-memory cache; intended for unit tests only. */
export function resetWorkspaceModeMemoryForTests(): void {
  memoryMode = undefined
}

function subscribeWorkspaceMode(listener: () => void): () => void {
  listeners.add(listener)
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === WORKSPACE_MODE_STORAGE_KEY) {
      memoryMode = undefined
      listener()
    }
  }
  if (typeof window !== 'undefined') {
    window.addEventListener('storage', onStorage)
  }
  return () => {
    listeners.delete(listener)
    if (typeof window !== 'undefined') {
      window.removeEventListener('storage', onStorage)
    }
  }
}

/**
 * Subscribe to the user's active workspace mode. Uses `initialMode` (read from
 * the SSR cookie) for the server snapshot and as the fallback when localStorage
 * is unset to prevent hydration layout shifts, and forces `'studio'` whenever
 * campaigns are unavailable.
 */
export function useWorkspaceMode(
  campaignsEnabled: boolean,
  area?: PlatformArea,
  initialMode: WorkspaceMode = 'studio'
): [WorkspaceMode, (next: WorkspaceMode) => void] {
  const getClientSnapshot = useCallback(() => readWorkspaceMode() ?? initialMode, [initialMode])
  const getServerSnapshot = useCallback(() => initialMode, [initialMode])
  const stored = useSyncExternalStore<WorkspaceMode>(
    subscribeWorkspaceMode,
    getClientSnapshot,
    getServerSnapshot
  )
  const routeMode = areaDefaultMode(area)
  const effective: WorkspaceMode = !campaignsEnabled ? 'studio' : (routeMode ?? stored)

  const setMode = useCallback(
    (next: WorkspaceMode) => {
      if (!campaignsEnabled && next === 'launches') return
      writeWorkspaceMode(next)
    },
    [campaignsEnabled]
  )

  return [effective, setMode]
}
