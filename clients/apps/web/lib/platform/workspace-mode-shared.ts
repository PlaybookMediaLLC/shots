import { z } from 'zod'
import type { PlatformArea } from '@/lib/platform/navigation'

/**
 * The two workspace modes selectable from the sidebar mode switcher and
 * onboarding: Studio (visual creation & social publishing) and Launches
 * (release inbox, launch kits, campaigns & automation).
 */
export const workspaceModeSchema = z.enum(['studio', 'launches'])

/** One of {@link workspaceModeSchema}. */
export type WorkspaceMode = z.infer<typeof workspaceModeSchema>

export const WORKSPACE_MODE_STORAGE_KEY = 'shots:workspace-mode'
export const WORKSPACE_MODE_COOKIE = 'shots-workspace-mode'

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
