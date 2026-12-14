import { z } from 'zod'
import { servedFromLoopbackOrigin } from '@/lib/e2e-hooks'

const ssoRedirectSchema = z.object({ url: z.string().min(1) })
const XML_SSO_LOCATION_PATTERN =
  /<(?:[A-Za-z0-9_-]+:)?SingleSignOnService\b[^>]*\bLocation\s*=\s*(?:"([^"]*)"|'([^']*)')/gi

const OIDC_URL_KEYS = [
  'authorizationEndpoint',
  'discoveryEndpoint',
  'jwksEndpoint',
  'tokenEndpoint',
  'userInfoEndpoint',
] as const

const SAML_URL_KEYS = ['callbackUrl', 'entryPoint'] as const
const TOP_LEVEL_SSO_URL_KEYS = ['authorizationEndpoint', 'entryPoint', 'redirectUrl'] as const

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function parseMaybeJsonObject(value: unknown): Record<string, unknown> | null {
  if (isRecord(value)) return value
  if (typeof value !== 'string') return null
  try {
    const parsed: unknown = JSON.parse(value)
    return isRecord(parsed) ? parsed : null
  } catch {
    return null
  }
}

function decodeBasicXmlEntities(value: string): string {
  return value
    .replaceAll('&amp;', '&')
    .replaceAll('&lt;', '<')
    .replaceAll('&gt;', '>')
    .replaceAll('&quot;', '"')
    .replaceAll('&apos;', "'")
}

function isAllowedSsoProtocol(protocol: string, allowHttp: boolean): boolean {
  return protocol === 'https:' || (allowHttp && protocol === 'http:')
}

/** Validates that an SSO endpoint or redirect URL uses HTTPS (or HTTP outside production). */
export function parseSafeSsoUrl(
  value: string,
  allowHttp = process.env.NODE_ENV !== 'production'
): string | null {
  const trimmed = value.trim()
  if (!trimmed || hasControlChar(trimmed)) return null

  try {
    const parsed = new URL(trimmed)
    if (!isAllowedSsoProtocol(parsed.protocol, allowHttp)) return null
    if (parsed.username || parsed.password || !parsed.hostname) return null
    return parsed.toString()
  } catch {
    return null
  }
}

/**
 * Parses and validates the `{ url }` redirect returned by `/api/auth/sign-in/sso`.
 * HTTP is accepted outside production, or on a page served from loopback (the
 * production-build e2e lane); a deployed origin always requires HTTPS.
 */
export function parseSsoRedirectUrl(
  body: unknown,
  allowHttp = process.env.NODE_ENV !== 'production' || servedFromLoopbackOrigin()
): string {
  const { url } = ssoRedirectSchema.parse(body)
  const safe = parseSafeSsoUrl(url, allowHttp)
  if (!safe) {
    throw new Error('The identity provider returned an unsafe redirect URL.')
  }
  return safe
}

function collectObjectStringUrls(
  record: Record<string, unknown>,
  keys: readonly string[]
): string[] {
  const urls: string[] = []
  for (const key of keys) {
    const candidate = record[key]
    if (typeof candidate === 'string' && candidate.length > 0) {
      urls.push(candidate)
    }
  }
  return urls
}

function collectSamlMetadataUrls(idpMetadata: Record<string, unknown>): string[] {
  const urls: string[] = []
  const services = idpMetadata.singleSignOnService
  const entries = Array.isArray(services) ? services : services ? [services] : []
  for (const entry of entries) {
    if (isRecord(entry)) {
      urls.push(...collectObjectStringUrls(entry, ['Location', 'location']))
    }
  }
  if (typeof idpMetadata.metadata === 'string' && idpMetadata.metadata.length > 0) {
    XML_SSO_LOCATION_PATTERN.lastIndex = 0
    for (const match of idpMetadata.metadata.matchAll(XML_SSO_LOCATION_PATTERN)) {
      urls.push(decodeBasicXmlEntities(match[1] ?? match[2] ?? ''))
    }
  }
  return urls
}

/** Collects every SSO redirect/endpoint URL from a registration or update payload. */
export function extractSsoProviderUrls(rawBody: Record<string, unknown>): string[] {
  const urls = collectObjectStringUrls(rawBody, TOP_LEVEL_SSO_URL_KEYS)
  const oidcConfig = parseMaybeJsonObject(rawBody.oidcConfig)
  if (oidcConfig) {
    urls.push(...collectObjectStringUrls(oidcConfig, OIDC_URL_KEYS))
  }
  const samlConfig = parseMaybeJsonObject(rawBody.samlConfig)
  if (samlConfig) {
    urls.push(...collectObjectStringUrls(samlConfig, SAML_URL_KEYS))
    const idpMetadata = parseMaybeJsonObject(samlConfig.idpMetadata)
    if (idpMetadata) {
      urls.push(...collectSamlMetadataUrls(idpMetadata))
    }
  }
  return urls
}
