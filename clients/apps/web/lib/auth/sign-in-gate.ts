import { getSessionCookie } from 'better-auth/cookies'
import { locales } from '@/i18n/routing'

/**
 * Standalone editor routes that require a signed-in operational paid workspace.
 * Inside the app shell, these correspond to `/create/code`, `/create/tweet`,
 * and `/create/store`.
 */
export const STANDALONE_EDITOR_PATHS = ['/code', '/tweet', '/store-screenshots'] as const

/**
 * Standalone browser utility and format-converter routes gated behind sign-in
 * and a paid plan (`GP-01`). Public SEO discovery lives on `/tools` and
 * `/features/*`; interactive tool pages stay out of `app/sitemap.ts`, and
 * signed-in navigation opens `/create/tools/<slug>` inside the app shell.
 */
export const STANDALONE_TOOL_PATHS = [
  '/compress-video',
  '/remove-background',
  '/mockup-generator',
  '/compress-image',
  '/convert-image',
  '/resize-image',
  '/crop-image',
  '/rotate-image',
  '/png-to-jpg',
  '/jpg-to-png',
  '/png-to-webp',
  '/webp-to-png',
  '/jpg-to-webp',
  '/webp-to-jpg',
  '/avif-to-jpg',
  '/avif-to-png',
  '/png-to-avif',
  '/jpg-to-avif',
  '/webp-to-avif',
  '/avif-to-webp',
] as const

/**
 * Product pages that need a signed-in account on a paid plan: standalone
 * editors and every standalone image/video tool. The editor at `/` and in-app
 * `/create/*` routes enforce `requirePaidPageAccess` directly. Public marketing,
 * `/tools` hub, docs, and legal pages stay public for search discovery.
 */
export const SIGNED_IN_PATHS = [...STANDALONE_EDITOR_PATHS, ...STANDALONE_TOOL_PATHS] as const

const CANONICAL_IN_APP_PATHS: Readonly<Record<string, string>> = {
  '/code': '/create/code',
  '/tweet': '/create/tweet',
  '/store-screenshots': '/create/store',
  '/compress-image': '/create/tools/compress-image',
  '/convert-image': '/create/tools/convert-image',
  '/resize-image': '/create/tools/resize-image',
  '/crop-image': '/create/tools/crop-image',
  '/rotate-image': '/create/tools/rotate-image',
  '/remove-background': '/create/tools/remove-background',
  '/compress-video': '/create/tools/compress-video',
}

const LOCALE_PREFIX = new RegExp(`^/(${locales.join('|')})(?=/|$)`)

/** The path without its locale prefix, so `/de/code` checks as `/code`. */
function unlocalized(pathname: string): string {
  return pathname.replace(LOCALE_PREFIX, '') || '/'
}

/** Whether a page path belongs to a gated standalone product page that needs an account. */
export function needsSignIn(pathname: string): boolean {
  const path = unlocalized(pathname)
  return SIGNED_IN_PATHS.some((gated) => path === gated || path.startsWith(`${gated}/`))
}

/** Canonical in-app shell destination for a standalone editor or tool path, or null. */
export function inAppCanonicalPath(pathname: string): string | null {
  const path = unlocalized(pathname)
  return CANONICAL_IN_APP_PATHS[path] ?? null
}

/** What the gate needs to know about the signed-in visitor, or null without a session. */
export type GateAccess = {
  hasOrganization: boolean
  isWorkspaceOperational: boolean
  hasPaidPlan: boolean
} | null

/**
 * Where to send a visitor who asks for a product page without everything it
 * needs: sign-in (then back to the page), onboarding, workspace recovery, or
 * the in-app plan page for these image tools. Basic scheduling has its own page guard. Null lets the request through.
 * `loadAccess` reads the session and workspace; it runs only on product pages
 * that carry a session cookie.
 */
export async function productPageRedirect(
  request: { headers: Headers; nextUrl: URL },
  loadAccess: (headers: Headers) => Promise<GateAccess>
): Promise<URL | null> {
  if (!needsSignIn(request.nextUrl.pathname)) return null
  const locale = LOCALE_PREFIX.exec(request.nextUrl.pathname)?.[0] ?? ''
  const to = (path: string) => new URL(`${locale}${path}`, request.nextUrl)
  const access = getSessionCookie(request.headers) ? await loadAccess(request.headers) : null
  if (!access) {
    const target = to('/sign-in')
    target.searchParams.set('callbackURL', request.nextUrl.pathname + request.nextUrl.search)
    return target
  }
  if (!access.hasOrganization) return to('/onboarding')
  if (!access.isWorkspaceOperational) return to('/settings')
  if (!access.hasPaidPlan) {
    // The in-app plan page names the tool and returns to it; public pricing drops both.
    const target = to('/upgrade')
    target.searchParams.set('from', unlocalized(request.nextUrl.pathname) + request.nextUrl.search)
    return target
  }
  return null
}
