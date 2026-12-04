import type { ClipPlatform } from '../types'

export const DEFAULT_SHOTS_ORIGIN = 'https://shots.playbookmedia.io'

const TRACKING_PARAMS = new Set([
  'utm_source',
  'utm_medium',
  'utm_campaign',
  'utm_term',
  'utm_content',
  'fbclid',
  'gclid',
  'mc_cid',
  'mc_eid',
])

const X_TRACKING_PARAMS = new Set(['s', 't'])

export function detectPlatform(rawUrl: string): ClipPlatform {
  try {
    const host = new URL(rawUrl).hostname.toLowerCase().replace(/^www\./, '')
    if (
      host === 'x.com' ||
      host === 'twitter.com' ||
      host.endsWith('.x.com') ||
      host.endsWith('.twitter.com')
    ) {
      return 'x'
    }
    if (host === 'linkedin.com' || host.endsWith('.linkedin.com')) return 'linkedin'
    if (host === 'bsky.app' || host.endsWith('.bsky.app')) return 'bluesky'
    if (host === 'news.ycombinator.com') return 'hackernews'
    if (host === 'reddit.com' || host.endsWith('.reddit.com')) return 'reddit'
    if (host === 'github.com' || host.endsWith('.github.com')) return 'github'
    return 'web'
  } catch {
    return 'web'
  }
}

export function cleanSourceUrl(rawUrl: string): string {
  try {
    const parsed = new URL(rawUrl)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return ''
    const platform = detectPlatform(rawUrl)
    for (const key of [...parsed.searchParams.keys()]) {
      if (TRACKING_PARAMS.has(key.toLowerCase())) {
        parsed.searchParams.delete(key)
      } else if (platform === 'x' && X_TRACKING_PARAMS.has(key.toLowerCase())) {
        parsed.searchParams.delete(key)
      }
    }
    return parsed.toString()
  } catch {
    return ''
  }
}

export function isLocalDevOrigin(url: URL): boolean {
  return (
    url.protocol === 'http:' && (url.hostname === 'localhost' || url.hostname === '127.0.0.1')
  )
}

export function normalizeShotsOrigin(raw: string, fallback = DEFAULT_SHOTS_ORIGIN): string {
  const candidate = raw.trim() || fallback
  const url = new URL(candidate)
  if (url.protocol !== 'https:' && !isLocalDevOrigin(url)) {
    throw new Error('Use an https:// Shots origin (or http://localhost / http://127.0.0.1 for local dev).')
  }
  return url.origin
}

/**
 * WebExtension host match patterns forbid explicit port numbers (e.g. `:3000`),
 * so strip ports when requesting or checking optional host permissions.
 */
export function originToHostPattern(origin: string): string {
  const parsed = new URL(normalizeShotsOrigin(origin))
  return `${parsed.protocol}//${parsed.hostname}/*`
}

export function platformLabel(platform: ClipPlatform): string {
  switch (platform) {
    case 'x':
      return 'X'
    case 'linkedin':
      return 'LinkedIn'
    case 'bluesky':
      return 'Bluesky'
    case 'hackernews':
      return 'Hacker News'
    case 'reddit':
      return 'Reddit'
    case 'github':
      return 'GitHub'
    case 'web':
      return 'Web'
  }
}
