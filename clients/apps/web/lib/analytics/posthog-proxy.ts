import { RequestBodyTooLargeError, readBoundedBody } from '@/lib/security/request-body'

const POSTHOG_ASSETS_ORIGIN = 'https://us-assets.i.posthog.com'
const POSTHOG_API_ORIGIN = 'https://us.i.posthog.com'
const MAX_PROXY_BODY_BYTES = 2 * 1024 * 1024
const MAX_PATH_SEGMENTS = 16
const UPSTREAM_TIMEOUT_MS = 15_000

const ALLOWED_REQUEST_HEADERS = [
  'accept',
  'accept-encoding',
  'accept-language',
  'content-encoding',
  'content-type',
  'user-agent',
] as const

const ALLOWED_RESPONSE_HEADERS = [
  'cache-control',
  'content-type',
  'etag',
  'expires',
  'last-modified',
  'vary',
  'x-content-type-options',
] as const

const FORBIDDEN_SEGMENT_PATTERN = /[/\\?#@:]/
const ENCODED_TRAVERSAL_PATTERN = /%(?:2e|2f|5c)/i

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

function isValidPathSegment(segment: string): boolean {
  if (!segment || segment === '.' || segment === '..') return false
  if (hasControlChar(segment)) return false
  if (FORBIDDEN_SEGMENT_PATTERN.test(segment)) return false
  if (ENCODED_TRAVERSAL_PATTERN.test(segment)) return false
  return true
}

/**
 * Resolves a validated `/svc/[...path]` request to its hardcoded PostHog origin.
 * Returns `null` for traversal attempts, empty segments, or origin mismatches.
 */
export function buildPosthogUpstreamUrl(
  segments: readonly string[],
  requestUrl: string
): URL | null {
  if (segments.length === 0 || segments.length > MAX_PATH_SEGMENTS) {
    return null
  }
  if (!segments.every(isValidPathSegment)) {
    return null
  }

  let incoming: URL
  try {
    incoming = new URL(requestUrl)
  } catch {
    return null
  }

  const upstreamOrigin = segments[0] === 'static' ? POSTHOG_ASSETS_ORIGIN : POSTHOG_API_ORIGIN
  const encodedPath = segments.map((segment) => encodeURIComponent(segment)).join('/')
  const trailingSlash = incoming.pathname.endsWith('/') ? '/' : ''
  const target = new URL(`/${encodedPath}${trailingSlash}${incoming.search}`, upstreamOrigin)

  if (target.origin !== upstreamOrigin) {
    return null
  }
  return target
}

/**
 * Proxies first-party `/svc/*` analytics traffic to PostHog while stripping all
 * credential and internal headers (`Cookie`, `Authorization`, `x-api-key`, etc.)
 * outbound and `Set-Cookie` inbound.
 */
export async function proxyPosthogRequest(
  request: Request,
  segments: readonly string[],
  fetchImpl: typeof fetch = fetch
): Promise<Response> {
  const target = buildPosthogUpstreamUrl(segments, request.url)
  if (!target) {
    return Response.json({ error: 'Invalid analytics path.' }, { status: 400 })
  }

  const outboundHeaders = new Headers()
  for (const name of ALLOWED_REQUEST_HEADERS) {
    const value = request.headers.get(name)
    if (value !== null) {
      outboundHeaders.set(name, value)
    }
  }

  let body: BodyInit | undefined
  if (request.method === 'POST') {
    try {
      const bytes = await readBoundedBody(request, MAX_PROXY_BODY_BYTES)
      if (bytes.byteLength > 0) {
        body = new Uint8Array(bytes)
      }
    } catch (error) {
      if (error instanceof RequestBodyTooLargeError) {
        return Response.json({ error: error.message }, { status: 413 })
      }
      throw error
    }
  }

  let upstream: Response
  try {
    upstream = await fetchImpl(target, {
      body,
      headers: outboundHeaders,
      method: request.method,
      redirect: 'error',
      signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
    })
  } catch {
    return Response.json({ error: 'Analytics proxy request failed.' }, { status: 502 })
  }

  const responseHeaders = new Headers()
  for (const name of ALLOWED_RESPONSE_HEADERS) {
    const value = upstream.headers.get(name)
    if (value !== null) {
      responseHeaders.set(name, value)
    }
  }

  return new Response(request.method === 'HEAD' ? null : upstream.body, {
    headers: responseHeaders,
    status: upstream.status,
  })
}
