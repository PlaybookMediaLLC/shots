import { z } from 'zod'

/** Supported desktop URL schemes accepted by Shots Founder Hub handoff routes. */
export const FOUNDER_HUB_DESKTOP_SCHEMES = [
  'anarlog',
  'anarlog-staging',
  'anarlog-nightly',
  'anarlog-dev',
  'shots-hub',
  'shots-founder-hub',
  'shots-founder-hub-dev',
] as const

/** Zod schema validating a Founder Hub desktop URL scheme. */
export const founderHubDesktopSchemeSchema = z.enum(FOUNDER_HUB_DESKTOP_SCHEMES)

/** Validated desktop URL scheme type. */
export type FounderHubDesktopScheme = z.infer<typeof founderHubDesktopSchemeSchema>

/** Zod schema for optional local development callback ports (non-privileged TCP ports). */
export const callbackPortSchema = z.coerce.number().int().min(1024).max(65535).optional()

/** Allowed checkout entry sources shared by legacy `/app/*` and `/callback/billing` routes. */
export const FOUNDER_HUB_CHECKOUT_SOURCES = new Set([
  'desktop',
  'mobile',
  'web',
  'account',
  'banner',
  'modal',
  'pricing',
])

const DEV_LOCALHOST_CALLBACK_PROTOCOLS = new Set(['anarlog-dev:', 'shots-founder-hub-dev:'])
const LOOPBACK_FETCH_TIMEOUT_MS = 5000

/** Extract a single string from Next.js searchParams values (handling repeated params). */
export function firstSearchParam(value: string | string[] | undefined): string | undefined {
  return Array.isArray(value) ? value[0] : value
}

/** Validate a Founder Hub desktop deep-link scheme, falling back to `anarlog`. */
export function resolveFounderHubDesktopScheme(
  value: string | string[] | undefined
): FounderHubDesktopScheme {
  const candidate = firstSearchParam(value)?.trim()
  const parsed = founderHubDesktopSchemeSchema.safeParse(candidate)
  return parsed.success ? parsed.data : 'anarlog'
}

/** Parse an optional desktop callback port from query parameters, returning undefined if absent or invalid. */
export function parseCallbackPort(value: string | string[] | undefined): number | undefined {
  const raw = firstSearchParam(value)?.trim()
  if (!raw) return undefined
  const parsed = callbackPortSchema.safeParse(raw)
  return parsed.success ? parsed.data : undefined
}

const INTEGRATION_LABEL_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9 ._-]{0,47}$/
const INTEGRATION_SLUG_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/

/** Map or sanitize a desktop integration query parameter into a safe display label. */
export function formatIntegrationLabel(value: string | string[] | undefined): string {
  const raw = firstSearchParam(value)?.trim()
  if (!raw || !INTEGRATION_LABEL_PATTERN.test(raw)) return 'Integration'
  return raw
}

/** Strictly parse a lowercase integration slug required for Nango OAuth handoffs. */
export function parseIntegrationSlug(value: string | string[] | undefined): string | null {
  const raw = firstSearchParam(value)?.trim()
  if (!raw || !INTEGRATION_SLUG_PATTERN.test(raw)) return null
  return raw
}

/** Parameters for building a desktop integration callback deep link. */
export type IntegrationCallbackDeeplinkParams = {
  scheme?: string
  integrationId: string
  status: string
  disconnectedConnectionId?: string
  returnTo?: string
}

/** Build a `<scheme>://integration/callback?...` deep link for Shots Founder Hub Desktop. */
export function buildIntegrationCallbackDeeplink(
  params: IntegrationCallbackDeeplinkParams
): string {
  const safeScheme = resolveFounderHubDesktopScheme(params.scheme)
  const search = new URLSearchParams({
    integration_id: params.integrationId,
    status: params.status,
  })
  if (params.disconnectedConnectionId) {
    search.set('disconnected_connection_id', params.disconnectedConnectionId)
  }
  if (params.returnTo) {
    search.set('return_to', params.returnTo)
  }
  return `${safeScheme}://integration/callback?${search.toString()}`
}

/**
 * Resolve and validate the return URL for a desktop callback.
 * Always validates the scheme against `FOUNDER_HUB_DESKTOP_SCHEMES`. Development schemes
 * (`anarlog-dev:`, `shots-founder-hub-dev:`) with a valid `callback_port` deliver over
 * loopback HTTP because dev builds do not register OS URL schemes.
 */
export function integrationReturnUrl(deeplink: string, port?: number): string {
  const url = new URL(deeplink)
  const rawScheme = url.protocol.endsWith(':') ? url.protocol.slice(0, -1) : url.protocol
  founderHubDesktopSchemeSchema.parse(rawScheme)

  if (port === undefined || !DEV_LOCALHOST_CALLBACK_PROTOCOLS.has(url.protocol)) {
    return deeplink
  }
  const validPort = callbackPortSchema.parse(port)
  if (url.hostname !== 'integration' || url.pathname !== '/callback') {
    throw new Error('Invalid integration callback')
  }
  return `http://127.0.0.1:${validPort}/integration/callback${url.search}`
}

/**
 * Deliver a desktop integration callback either via bounded loopback fetch (dev mode) or
 * OS URL scheme navigation (production/staging/nightly builds).
 */
export async function returnToDesktop(deeplink: string, port?: number): Promise<void> {
  const destination = integrationReturnUrl(deeplink, port)
  if (destination === deeplink) {
    window.location.assign(deeplink)
    return
  }
  // The native listener emits the callback before closing. Do not navigate to its
  // HTML response, which attempts to open an unregistered development URL scheme.
  await fetch(destination, {
    mode: 'no-cors',
    credentials: 'omit',
    cache: 'no-store',
    signal: AbortSignal.timeout(LOOPBACK_FETCH_TIMEOUT_MS),
  })
}
