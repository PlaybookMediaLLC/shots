import { z } from 'zod'
import { platformArea, safeReturnPath, type PlatformArea } from '@/lib/platform/navigation'
import { withoutLocale } from '@/lib/settings/appearance'

/**
 * The two workspace modes selectable from the sidebar mode switcher and
 * onboarding: Studio (visual creation & social publishing) and Launches
 * (release inbox, launch kits, campaigns & automation).
 */
export const workspaceModeSchema = z.enum(['studio', 'launches'])

/** One of {@link workspaceModeSchema}. */
export type WorkspaceMode = z.infer<typeof workspaceModeSchema>

export const WORKSPACE_MODE_STORAGE_KEY = 'shots:workspace-mode'
export const WORKSPACE_MODE_ROUTES_STORAGE_KEY = 'shots:workspace-mode-routes'
export const WORKSPACE_MODE_COOKIE = 'shots-workspace-mode'

/** Per-user localStorage key for the active workspace mode. */
export function workspaceModeKey(userId?: string): string {
  const id = userId?.trim()
  return id ? `${WORKSPACE_MODE_STORAGE_KEY}:${id}` : WORKSPACE_MODE_STORAGE_KEY
}

/** Per-user localStorage key for last-visited routes per workspace mode. */
export function workspaceModeRoutesKey(userId?: string): string {
  const id = userId?.trim()
  return id ? `${WORKSPACE_MODE_ROUTES_STORAGE_KEY}:${id}` : WORKSPACE_MODE_ROUTES_STORAGE_KEY
}

/** Parse a raw cookie/storage string into a valid workspace mode, defaulting to `'studio'`. */
export function parseWorkspaceMode(raw: string | null | undefined): WorkspaceMode {
  const parsed = workspaceModeSchema.safeParse(raw)
  return parsed.success ? parsed.data : 'studio'
}

/**
 * The mode a route naturally belongs to, or null when the route is shared
 * across both modes (Home, Settings, Activity) and should keep the user's
 * current mode selection.
 */
export function areaDefaultMode(area: PlatformArea | undefined): WorkspaceMode | null {
  if (area === 'campaigns' || area === 'automate') return 'launches'
  if (area === 'create' || area === 'library' || area === 'publish') return 'studio'
  return null
}

/**
 * Validate a remembered route for a workspace mode: must be an internal path
 * belonging to that mode (or `/home`), excluding retired or shared destinations.
 */
export function sanitizeModeRoute(
  mode: WorkspaceMode,
  raw: string | null | undefined
): string | null {
  const safe = safeReturnPath(raw, '')
  if (!safe) return null
  const [rawPath = '', query = ''] = safe.split('#')[0]!.split('?')
  const path = withoutLocale(rawPath).replace(/\/+$/, '') || '/'
  if (path === '/home') return '/home'
  if (path === '/activity' || path === '/canvas' || path === '/creative-sets') return null
  const area = platformArea(path)
  if (!area || area === 'settings' || area === 'activity') return null
  const params = new URLSearchParams(query)
  if (area === 'library' && params.get('view') === 'brand') return null
  if (area === 'create' && params.get('view') === 'recent') return null
  if (areaDefaultMode(area) !== mode) return null
  return query ? `${path}?${query}` : path
}

/**
 * Target href when switching modes from the sidebar: stays on shared routes
 * (`/home`, Brand) so the page updates in place, and restores the target mode's
 * last-visited route (falling back to `/home`) when leaving a mode-owned route.
 */
export function resolveModeSwitchHref(
  nextMode: WorkspaceMode,
  currentArea: PlatformArea | undefined,
  rememberedRoute: string | null
): string | null {
  const owner = areaDefaultMode(currentArea)
  if (!owner || owner === nextMode) return null
  return sanitizeModeRoute(nextMode, rememberedRoute) ?? '/home'
}
