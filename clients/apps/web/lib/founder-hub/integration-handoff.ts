import { z } from 'zod'
import { locales } from '@/i18n/routing'
import { parseIntegrationSlug } from './desktop-scheme'

const NANGO_HANDOFF_STORAGE_KEY = 'shots.founder-hub.nango-session-handoff'
const NANGO_HANDOFF_MAX_AGE_MS = 5 * 60 * 1000
const NANGO_SESSION_TOKEN_MAX_LENGTH = 4096
const INTEGRATION_PATH_PATTERN = new RegExp(`^(?:/(?:${locales.join('|')}))?/app/integration$`)

const preparedNangoHandoffSchema = z.object({
  createdAt: z.number(),
  pathname: z.string(),
  integrationId: z.string(),
  action: z.enum(['connect', 'reconnect']),
  token: z.string(),
})

type PreparedNangoHandoff = z.infer<typeof preparedNangoHandoffSchema>

let inMemoryPreparedHandoff: PreparedNangoHandoff | null = null

/** Display copy for each Nango-backed integration supported by Shots Founder Hub. */
export type IntegrationDisplayCopy = {
  name: string
  description: string
  connectingHint: string
}

const INTEGRATION_DISPLAY: Record<string, IntegrationDisplayCopy> = {
  'google-drive': {
    name: 'Google Drive',
    description:
      'Connect Google Drive to save meeting summaries and transcripts to a folder you choose.',
    connectingHint: 'Finish authorization with Google, then return to Shots Founder Hub.',
  },
  'google-calendar': {
    name: 'Google Calendar',
    description: 'See upcoming events and link them to private notes.',
    connectingHint: 'Finish authorization with Google, then return to Shots Founder Hub.',
  },
  outlook: {
    name: 'Outlook Calendar',
    description: 'See upcoming events and link them to private notes.',
    connectingHint: 'Finish authorization with Microsoft, then return to Shots Founder Hub.',
  },
  linear: {
    name: 'Linear',
    description: 'Sync your issues and tasks.',
    connectingHint: 'Follow the prompts to connect your Linear account.',
  },
  github: {
    name: 'GitHub',
    description: 'Sync your issues and pull requests.',
    connectingHint: 'Follow the prompts to connect your GitHub account.',
  },
  slack: {
    name: 'Slack',
    description: 'Send meeting recaps to your channels.',
    connectingHint: 'Finish authorization with Slack, then return to Shots Founder Hub.',
  },
  notion: {
    name: 'Notion',
    description: 'Add meeting updates to your pages.',
    connectingHint: 'Pick the Notion pages to share, then return to Shots Founder Hub.',
  },
  zoom: {
    name: 'Zoom',
    description: 'Sync your Zoom cloud recordings.',
    connectingHint: 'Finish authorization with Zoom, then return to Shots Founder Hub.',
  },
  fathom: {
    name: 'Fathom',
    description: 'Sync your Fathom meeting recordings.',
    connectingHint: 'Finish authorization with Fathom, then return to Shots Founder Hub.',
  },
  webex: {
    name: 'Webex',
    description: 'Sync your Webex meeting transcripts.',
    connectingHint: 'Finish authorization with Webex, then return to Shots Founder Hub.',
  },
  'google-meet': {
    name: 'Google Meet',
    description: 'Sync your Google Meet transcripts.',
    connectingHint: 'Finish authorization with Google, then return to Shots Founder Hub.',
  },
  'microsoft-teams': {
    name: 'Microsoft Teams',
    description: 'Sync your Teams meeting transcripts.',
    connectingHint: 'Finish authorization with Microsoft, then return to Shots Founder Hub.',
  },
  attio: {
    name: 'Attio',
    description: 'Connect Attio to look up your contacts.',
    connectingHint: 'Follow the prompts to connect your Attio workspace.',
  },
  close: {
    name: 'Close',
    description: 'Connect Close to look up your contacts.',
    connectingHint: 'Follow the prompts to connect your Close account.',
  },
  hubspot: {
    name: 'HubSpot',
    description: 'Connect HubSpot to look up your contacts.',
    connectingHint: 'Follow the prompts to connect your HubSpot account.',
  },
  pipedrive: {
    name: 'Pipedrive',
    description: 'Connect Pipedrive to look up your contacts.',
    connectingHint: 'Follow the prompts to connect your Pipedrive account.',
  },
  salesforce: {
    name: 'Salesforce',
    description: 'Connect Salesforce to look up your contacts.',
    connectingHint: 'Follow the prompts to connect your Salesforce account.',
  },
}

/** Return display copy for a Founder Hub integration identifier. */
export function getIntegrationDisplay(integrationId: string): IntegrationDisplayCopy {
  return (
    INTEGRATION_DISPLAY[integrationId] ?? {
      name: integrationId,
      description: `Connect ${integrationId} to sync with Shots Founder Hub.`,
      connectingHint: `Follow the prompts to connect ${integrationId}, then return to Shots Founder Hub.`,
    }
  )
}

const HEADLESS_OAUTH_INTEGRATION_IDS = new Set([
  'google-calendar',
  'outlook',
  'linear',
  'github',
  'slack',
  'notion',
  'zoom',
  'fathom',
  'webex',
  'google-meet',
  'microsoft-teams',
])

/** Whether an integration uses Nango headless popup OAuth (`nango.auth`) instead of Connect UI. */
export function usesHeadlessOAuth(integrationId: string): boolean {
  return HEADLESS_OAUTH_INTEGRATION_IDS.has(integrationId)
}

/** Whether a pathname targets `/app/integration` (with an optional supported locale prefix). */
export function isIntegrationRoutePath(pathname: string): boolean {
  const normalized = pathname.replace(/\/+$/, '')
  return INTEGRATION_PATH_PATTERN.test(normalized)
}

/** Whether a route + query pair represents a Founder Hub Desktop Nango session handoff. */
export function isDesktopIntegrationHandoff({
  pathname,
  search,
}: {
  pathname: string
  search: Record<string, string | undefined>
}): boolean {
  return (
    isIntegrationRoutePath(pathname) &&
    search.flow === 'desktop' &&
    search.handoff === 'nango' &&
    (search.action === 'connect' || search.action === 'reconnect')
  )
}

function hasControlCharacter(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) {
      return true
    }
  }
  return false
}

function validateNangoSessionToken(rawToken: string): string | null {
  const token = rawToken.trim()
  return token &&
    token.length <= NANGO_SESSION_TOKEN_MAX_LENGTH &&
    !hasControlCharacter(token)
    ? token
    : null
}

/** Extract and validate a single `#session_token=...` fragment value. */
export function getNangoSessionToken(hash: string): string | null {
  if (!hash.startsWith('#')) {
    return null
  }
  const entries = [...new URLSearchParams(hash.slice(1)).entries()]
  if (entries.length !== 1 || entries[0]?.[0] !== 'session_token') {
    return null
  }
  return validateNangoSessionToken(entries[0][1])
}

/**
 * Synchronously scrub any `#session_token=` fragment from the address bar before telemetry runs
 * and stash valid desktop Nango handoffs for one-time consumption by `DesktopIntegrationClient`.
 */
export function prepareNangoSessionHandoff(): void {
  if (typeof window === 'undefined') return

  const hasSensitiveFragment = /session(?:_|%5f)token/i.test(window.location.hash)
  if (!hasSensitiveFragment) return

  const tokenFromHash = getNangoSessionToken(window.location.hash)
  try {
    window.history.replaceState(
      window.history.state,
      '',
      `${window.location.pathname}${window.location.search}`
    )
  } catch {
    // Restricted webviews may reject replaceState; continue without leaking the token.
  }

  const query = new URLSearchParams(window.location.search)
  const flow = query.get('flow') ?? undefined
  const handoff = query.get('handoff') ?? undefined
  const action = query.get('action') ?? undefined
  const integrationId = parseIntegrationSlug(
    query.get('integration_id') ?? query.get('provider') ?? undefined
  )

  if (
    !tokenFromHash ||
    !integrationId ||
    (action !== 'connect' && action !== 'reconnect') ||
    !isDesktopIntegrationHandoff({
      pathname: window.location.pathname,
      search: { flow, handoff, action },
    })
  ) {
    return
  }

  const prepared: PreparedNangoHandoff = {
    createdAt: Date.now(),
    pathname: window.location.pathname.replace(/\/+$/, ''),
    integrationId,
    action,
    token: tokenFromHash,
  }
  inMemoryPreparedHandoff = prepared
  try {
    window.sessionStorage.setItem(NANGO_HANDOFF_STORAGE_KEY, JSON.stringify(prepared))
  } catch {
    // sessionStorage may be disabled in private browsing; inMemoryPreparedHandoff still holds it.
  }
}

/**
 * Consume and permanently purge a previously captured Nango session token for the matching
 * `integrationId` and `action` (preventing token retention in `sessionStorage` or cross-provider reuse).
 */
export function consumePreparedNangoSessionToken(expected: {
  integrationId: string
  action: 'connect' | 'reconnect'
}): string | null {
  if (typeof window === 'undefined') return null

  const normalizedPath = window.location.pathname.replace(/\/+$/, '')
  const candidates: (PreparedNangoHandoff | null)[] = [inMemoryPreparedHandoff]
  inMemoryPreparedHandoff = null

  try {
    const raw = window.sessionStorage.getItem(NANGO_HANDOFF_STORAGE_KEY)
    window.sessionStorage.removeItem(NANGO_HANDOFF_STORAGE_KEY)
    if (raw) {
      const parsed = preparedNangoHandoffSchema.safeParse(JSON.parse(raw))
      if (parsed.success) {
        candidates.push(parsed.data)
      }
    }
  } catch {
    // Ignore storage read errors; fall back to in-memory candidate if available.
  }

  for (const candidate of candidates) {
    if (!candidate) continue
    if (
      candidate.pathname === normalizedPath &&
      candidate.integrationId === expected.integrationId &&
      candidate.action === expected.action &&
      Date.now() - candidate.createdAt <= NANGO_HANDOFF_MAX_AGE_MS
    ) {
      return validateNangoSessionToken(candidate.token)
    }
  }

  return null
}

/** Extract a normalized Nango error type string from an unknown thrown value. */
export function getNangoAuthErrorType(error: unknown): string {
  if (
    error &&
    typeof error === 'object' &&
    'type' in error &&
    typeof (error as { type?: unknown }).type === 'string'
  ) {
    return (error as { type: string }).type
  }
  return 'unknown_error'
}

/** Map a Nango error type to user-facing recovery copy. */
export function getConnectionErrorMessage(
  errorType: string,
  providerName: string,
  integrationId?: string
): string {
  if (errorType === 'blocked_by_browser') {
    return `Your browser blocked the ${providerName} sign-in window. Allow pop-ups for Shots Founder Hub and try again.`
  }
  if (errorType === 'window_closed') {
    if (integrationId === 'google-calendar') {
      return 'The Google sign-in window closed before Calendar connected. If Google showed "This app is blocked", that is Google\'s verification gate, not Shots Founder Hub. Email team@playbookmedia.io if you need access.'
    }
    return `The ${providerName} sign-in window closed before the connection finished. Please try again.`
  }
  if (errorType === 'resource_capped') {
    return 'This integration has reached its connection limit. Contact support to connect another account.'
  }
  if (integrationId === 'google-calendar') {
    return 'Google rejected the Calendar connection. If you saw "This app is blocked", Google is still verifying Shots Founder Hub. Email team@playbookmedia.io if you need access.'
  }
  return `${providerName} rejected the connection. Please try again or contact support if it keeps happening.`
}
