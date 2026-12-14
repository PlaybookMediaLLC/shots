'use client'

import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { z } from 'zod'
import type { PlatformArea } from '@/lib/platform/navigation'
import {
  areaDefaultMode,
  parseWorkspaceMode,
  resolveModeSwitchHref,
  sanitizeModeRoute,
  WORKSPACE_MODE_COOKIE,
  WORKSPACE_MODE_ROUTES_STORAGE_KEY,
  WORKSPACE_MODE_STORAGE_KEY,
  workspaceModeKey,
  workspaceModeRoutesKey,
  workspaceModeSchema,
  type WorkspaceMode,
} from '@/lib/platform/workspace-mode-shared'

export {
  areaDefaultMode,
  parseWorkspaceMode,
  resolveModeSwitchHref,
  sanitizeModeRoute,
  WORKSPACE_MODE_COOKIE,
  WORKSPACE_MODE_ROUTES_STORAGE_KEY,
  WORKSPACE_MODE_STORAGE_KEY,
  workspaceModeKey,
  workspaceModeRoutesKey,
  workspaceModeSchema,
  type WorkspaceMode,
}

const modeRoutesSchema = z.object({
  launches: z.string().optional(),
  studio: z.string().optional(),
})
type ModeRoutes = z.infer<typeof modeRoutesSchema>

// Map key → cached mode (`null` = read and confirmed unset).
const memoryModes = new Map<string, WorkspaceMode | null>()
const memoryRoutes = new Map<string, ModeRoutes>()
const listeners = new Set<() => void>()
let activeUserId: string | undefined = undefined

function emitChange(): void {
  listeners.forEach((listener) => listener())
}

function normalizeUserId(userId?: string): string | undefined {
  const trimmed = userId?.trim()
  return trimmed ? trimmed : undefined
}

function resolveUserId(storage: unknown, userId?: string): string | undefined {
  const explicit = normalizeUserId(userId)
  if (explicit !== undefined) return explicit
  return storage === undefined ? activeUserId : undefined
}

/**
 * Bind the active signed-in user for default browser-storage mode reads/writes
 * so sibling consumers that omit `userId` (such as StudioHomeHero or onboarding)
 * stay synchronized with per-user mode switches in PlatformSidebar.
 */
export function setActiveWorkspaceModeUser(userId?: string): void {
  const next = normalizeUserId(userId)
  if (activeUserId === next) return
  activeUserId = next
  emitChange()
}

/**
 * Read the saved workspace mode safely from storage (or cached in-memory value).
 * Scoped per user when `userId` is provided (or bound via the active signed-in
 * user for default browser storage), falling back to the legacy shared key if
 * the per-user key has not been written yet.
 */
export function readWorkspaceMode(
  storage?: Pick<Storage, 'getItem'> | null,
  userId?: string
): WorkspaceMode | null {
  const key = workspaceModeKey(resolveUserId(storage, userId))
  if (storage === undefined && memoryModes.has(key)) return memoryModes.get(key) ?? null
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    if (!target) return storage === undefined ? (memoryModes.get(key) ?? null) : null
    const raw =
      target.getItem(key) ??
      (key !== WORKSPACE_MODE_STORAGE_KEY ? target.getItem(WORKSPACE_MODE_STORAGE_KEY) : null)
    const parsed = workspaceModeSchema.safeParse(raw)
    const value = parsed.success ? parsed.data : null
    if (storage === undefined) memoryModes.set(key, value)
    return value
  } catch {
    return storage === undefined ? (memoryModes.get(key) ?? null) : null
  }
}

/** Persist the active workspace mode safely (per-user localStorage + SSR cookie) and notify subscribers. */
export function writeWorkspaceMode(
  mode: WorkspaceMode,
  storage?: Pick<Storage, 'setItem'> | null,
  userId?: string
): void {
  const valid = workspaceModeSchema.parse(mode)
  const resolvedUser = resolveUserId(storage, userId)
  if (storage === undefined && resolvedUser !== undefined) activeUserId = resolvedUser
  const key = workspaceModeKey(resolvedUser)
  if (storage === undefined && memoryModes.get(key) === valid) return
  if (storage === undefined) memoryModes.set(key, valid)
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    target?.setItem(key, valid)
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

function readModeRoutesMap(
  storage?: Pick<Storage, 'getItem'> | null,
  userId?: string
): ModeRoutes {
  const key = workspaceModeRoutesKey(resolveUserId(storage, userId))
  if (storage === undefined && memoryRoutes.has(key)) return memoryRoutes.get(key)!
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    if (!target) return storage === undefined ? (memoryRoutes.get(key) ?? {}) : {}
    const raw = target.getItem(key)
    const parsed = raw ? modeRoutesSchema.safeParse(JSON.parse(raw)) : null
    const value: ModeRoutes = parsed?.success ? parsed.data : {}
    if (storage === undefined) memoryRoutes.set(key, value)
    return value
  } catch {
    return storage === undefined ? (memoryRoutes.get(key) ?? {}) : {}
  }
}

/** Read the user's last-visited valid route for a workspace mode, or null if none is stored. */
export function readModeRoute(
  mode: WorkspaceMode,
  storage?: Pick<Storage, 'getItem'> | null,
  userId?: string
): string | null {
  const routes = readModeRoutesMap(storage, userId)
  return sanitizeModeRoute(mode, routes[mode])
}

/** Remember the user's last-visited route for a workspace mode (ignoring invalid/retired paths). */
export function writeModeRoute(
  mode: WorkspaceMode,
  route: string,
  storage?: Pick<Storage, 'getItem' | 'setItem'> | null,
  userId?: string
): void {
  const safe = sanitizeModeRoute(mode, route)
  if (!safe) return
  const resolvedUser = resolveUserId(storage, userId)
  const key = workspaceModeRoutesKey(resolvedUser)
  const current = readModeRoutesMap(storage, resolvedUser)
  if (current[mode] === safe) return
  const next: ModeRoutes = { ...current, [mode]: safe }
  if (storage === undefined) memoryRoutes.set(key, next)
  try {
    const target =
      storage === undefined ? (typeof window !== 'undefined' ? window.localStorage : null) : storage
    target?.setItem(key, JSON.stringify(next))
  } catch {
    // Storage unavailable; in-memory route still survives this session.
  }
}

/** Reset the in-memory caches and bound active user; intended for unit tests only. */
export function resetWorkspaceModeMemoryForTests(): void {
  memoryModes.clear()
  memoryRoutes.clear()
  activeUserId = undefined
}

function subscribeWorkspaceMode(listener: () => void): () => void {
  listeners.add(listener)
  const onStorage = (event: StorageEvent) => {
    if (
      event.key === null ||
      event.key === WORKSPACE_MODE_STORAGE_KEY ||
      event.key.startsWith(`${WORKSPACE_MODE_STORAGE_KEY}:`)
    ) {
      memoryModes.clear()
      listener()
    }
    if (
      event.key === null ||
      event.key === WORKSPACE_MODE_ROUTES_STORAGE_KEY ||
      event.key.startsWith(`${WORKSPACE_MODE_ROUTES_STORAGE_KEY}:`)
    ) {
      memoryRoutes.clear()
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
  initialMode: WorkspaceMode = 'studio',
  userId?: string
): [WorkspaceMode, (next: WorkspaceMode) => void] {
  useEffect(() => {
    const explicit = normalizeUserId(userId)
    if (explicit !== undefined) setActiveWorkspaceModeUser(explicit)
  }, [userId])

  const getClientSnapshot = useCallback(
    () => readWorkspaceMode(undefined, userId) ?? initialMode,
    [initialMode, userId]
  )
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
      writeWorkspaceMode(next, undefined, userId)
    },
    [campaignsEnabled, userId]
  )

  return [effective, setMode]
}
