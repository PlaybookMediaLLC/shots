/**
 * Removes capability tokens from URLs before analytics leave the browser.
 * Share links (/s/<token>), review links (/review/<token>), invitations and
 * reset links carry secrets in their path or query.
 */

/**
 * The post-management use event (`lib/plan/feature-use.ts`). It loses its URL
 * queries and fragments, where the library keeps filter values.
 */
export const POST_MANAGEMENT_USED = 'post_management_used'

const TOKEN_PATH = /\/(s|review|t|invite)\/[^/?#]+/g
const NESTED_TOKEN_PATH = /\/(share\/(?:public|link|invite)|team\/invite)\/[^/?#]+/g
const DIRECT_SHARE_PATH = /\/(share)\/(?!(?:public|link|invite)(?:\/|$))[^/?#]+/g
const SENSITIVE_FRAGMENT_ROUTE =
  /\/(?:s|review|t|invite|share|team\/invite)\/|\/app\/(?:google-drive-picker|integration)(?:[/?#]|$)/
// `ask` is a person's own words for the editor copilot (Create's prompt bar).
const SECRET_PARAMS = [
  'token',
  'invitationId',
  'callbackURL',
  'ask',
  'code',
  'state',
  'picked_file_ids',
  'return_to',
  'session_token',
  'authorization_url',
  'request_id',
]

/** Returns the string with share/review/invite tokens, sensitive URL fragments, and secret query values redacted. */
export function scrubUrl(value: string): string {
  // Strip fragments carrying key=value secrets (#session_token=, #authorization_url=, #token=)
  // or attached to sensitive share/invite/handoff routes, while preserving harmless anchors (#top)
  // and non-URL strings (e.g. "Release #12").
  let scrubbed = value
  const hashIndex = scrubbed.indexOf('#')
  if (hashIndex >= 0) {
    const beforeHash = scrubbed.slice(0, hashIndex)
    const fragment = scrubbed.slice(hashIndex + 1)
    if (/(?:=|%3d)/i.test(fragment) || SENSITIVE_FRAGMENT_ROUTE.test(beforeHash)) {
      scrubbed = beforeHash
    }
  }
  scrubbed = scrubbed
    .replace(NESTED_TOKEN_PATH, '/$1/[redacted]')
    .replace(DIRECT_SHARE_PATH, '/$1/[redacted]')
    .replace(TOKEN_PATH, '/$1/[redacted]')
  for (const param of SECRET_PARAMS) {
    scrubbed = scrubbed.replace(new RegExp(`([?&]${param}=)[^&#]*`, 'gi'), '$1[redacted]')
  }
  return scrubbed
}

/** Scrubs every string property of an analytics event in place and returns it. */
export function scrubEvent<
  T extends {
    event?: string
    properties?: Record<string, unknown>
    $set?: Record<string, unknown>
  } | null,
>(event: T): T {
  const bare = event?.event === POST_MANAGEMENT_USED
  for (const bag of [event?.properties, event?.$set]) {
    if (!bag) continue
    for (const [key, value] of Object.entries(bag)) {
      if (typeof value === 'string') bag[key] = scrubUrl(bare ? value.split(/[?#]/)[0]! : value)
    }
  }
  return event
}
