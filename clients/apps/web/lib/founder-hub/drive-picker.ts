import { z } from 'zod'
import { locales } from '@/i18n/routing'
import {
  callbackPortSchema,
  founderHubDesktopSchemeSchema,
  parseCallbackPort,
} from './desktop-scheme'

const DRIVE_PICKER_PATH_PATTERN = new RegExp(
  `^(?:/(?:${locales.join('|')}))?/app/google-drive-picker$`
)
const DRIVE_PICKER_TTL_MS = 10 * 60 * 1000
const MAX_OAUTH_PARAM_LENGTH = 8192
const GOOGLE_AUTH_ORIGIN = 'https://accounts.google.com'
const GOOGLE_AUTH_PATHNAME = '/o/oauth2/v2/auth'
const DRIVE_FOLDER_ID_PATTERN = /^[\w-]{1,256}$/

const drivePickerReturnSchema = z.object({
  requestId: z.string().uuid(),
  scheme: founderHubDesktopSchemeSchema,
  port: callbackPortSchema,
  expiresAt: z.number(),
})

/** Prepared Google Drive folder picker handoff state consumed once by the client page. */
export type DrivePickerHandoff = {
  authorizationUrl?: string
  callback?: string
  port?: number
  isError?: boolean
}

let pendingHandoff: DrivePickerHandoff | null = null
let lastPreparedKey: string | null = null

/** Return whether a URL pathname targets `/app/google-drive-picker` (with an optional supported locale prefix). */
export function isDrivePickerPath(pathname: string): boolean {
  const normalized = pathname.replace(/\/+$/, '')
  return DRIVE_PICKER_PATH_PATTERN.test(normalized)
}

/** Build the desktop callback deep link for a completed or cancelled Google Drive folder pick. */
export function drivePickerCallback(
  scheme: string,
  requestId: string,
  result: string | null
): string {
  const validScheme = founderHubDesktopSchemeSchema.parse(scheme)
  z.string().uuid().parse(requestId)
  const params = new URLSearchParams({
    integration_id: 'google-drive',
    status: result ? 'success' : 'cancelled',
    return_to: `drive-picker:${requestId}:${result ?? ''}`,
  })
  return `${validScheme}://integration/callback?${params.toString()}`
}

function isValidGoogleDriveAuthUrl(rawUrl: string, currentOrigin: string): {
  url: URL
  state: string
} | null {
  try {
    const url = new URL(rawUrl)
    if (
      url.origin !== GOOGLE_AUTH_ORIGIN ||
      url.pathname !== GOOGLE_AUTH_PATHNAME ||
      url.username ||
      url.password
    ) {
      return null
    }
    const state = url.searchParams.get('state')
    if (!state || state.length > MAX_OAUTH_PARAM_LENGTH) {
      return null
    }
    if (url.searchParams.get('trigger_onepick') !== 'true') {
      return null
    }
    const redirectUri = url.searchParams.get('redirect_uri')
    if (!redirectUri) {
      return null
    }
    const parsedRedirect = new URL(redirectUri)
    if (
      parsedRedirect.origin !== currentOrigin ||
      !isDrivePickerPath(parsedRedirect.pathname) ||
      parsedRedirect.username ||
      parsedRedirect.password
    ) {
      return null
    }
    return { url, state }
  } catch {
    return null
  }
}

/**
 * Parse and scrub sensitive Google OAuth / `authorization_url` parameters from `window.location`
 * before telemetry runs, persisting the short-lived handoff state in `sessionStorage`.
 * Idempotent: calling again after params have already been scrubbed preserves `pendingHandoff`.
 */
export function prepareDrivePickerHandoff(): void {
  if (typeof window === 'undefined' || !isDrivePickerPath(window.location.pathname)) {
    return
  }

  // Idempotency guard: if instrumentation-client already prepared this exact location
  // (or scrubbed search & hash), keep pendingHandoff intact.
  const locationKey = `${window.location.pathname}${window.location.search}${window.location.hash}`
  if ((!window.location.search && !window.location.hash) || (pendingHandoff !== null && lastPreparedKey === locationKey)) {
    return
  }

  const query = new URLSearchParams(window.location.search)
  const fragment = new URLSearchParams(window.location.hash.slice(1))

  // OAuth codes and authorization URLs must be stripped from the address bar immediately.
  try {
    window.history.replaceState(window.history.state, '', window.location.pathname)
  } catch {
    // Restricted webviews may reject replaceState; continue processing safely.
  }

  pendingHandoff = null
  lastPreparedKey = locationKey

  try {
    const authorizationUrl = fragment.get('authorization_url')
    if (authorizationUrl) {
      const validated = isValidGoogleDriveAuthUrl(authorizationUrl, window.location.origin)
      if (!validated) {
        return
      }
      const destination = drivePickerReturnSchema.parse({
        requestId: fragment.get('request_id'),
        scheme: query.get('scheme') ?? 'anarlog',
        port: parseCallbackPort(query.get('callback_port') ?? undefined),
        expiresAt: Date.now() + DRIVE_PICKER_TTL_MS,
      })
      window.sessionStorage.setItem(
        `drive-picker:${validated.state}`,
        JSON.stringify(destination)
      )
      pendingHandoff = { authorizationUrl: validated.url.toString() }
      return
    }

    const state = query.get('state')
    if (!state || state.length > MAX_OAUTH_PARAM_LENGTH) return

    const storageKey = `drive-picker:${state}`
    const stored = window.sessionStorage.getItem(storageKey)
    window.sessionStorage.removeItem(storageKey)
    if (!stored) return

    const destination = drivePickerReturnSchema.parse(JSON.parse(stored))
    if (destination.expiresAt <= Date.now()) return

    const code = query.get('code') ?? ''
    const folderId = query.get('picked_file_ids') ?? ''
    const error = query.get('error')
    if (
      code.length > MAX_OAUTH_PARAM_LENGTH ||
      (!error && !DRIVE_FOLDER_ID_PATTERN.test(folderId))
    ) {
      return
    }

    const result = encodeURIComponent(
      JSON.stringify({
        state,
        code,
        folder_id: folderId,
        ...(error
          ? {
              error: error === 'access_denied' ? 'access_denied' : 'authorization_failed',
            }
          : {}),
      })
    )
    pendingHandoff = {
      callback: drivePickerCallback(destination.scheme, destination.requestId, result),
      port: destination.port,
      isError: Boolean(error),
    }
  } catch {
    pendingHandoff = null
  }
}

/** Consume and clear the prepared Drive picker handoff state. */
export function consumeDrivePickerHandoff(): DrivePickerHandoff | null {
  const result = pendingHandoff
  pendingHandoff = null
  lastPreparedKey = null
  return result
}
