import { z } from 'zod'
import { isLocalDevOrigin, normalizeShotsOrigin } from '../extractors/platform'

const REQUEST_TIMEOUT_MS = 20_000
const CLIENT_HEADER = 'browser-clipper'
const MAX_ENCODED_QUERY_CHARS = 4_000

export const keyInfoSchema = z.object({
  key: z.object({
    expiresAt: z.string().nullable(),
    id: z.string(),
    name: z.string().nullable(),
    prefix: z.string().nullable(),
    scopes: z.array(z.string()),
    start: z.string().nullable(),
  }),
  workspace: z.object({
    id: z.string(),
    name: z.string(),
    slug: z.string(),
  }),
})

export type KeyInfo = z.infer<typeof keyInfoSchema>

export const socialSetSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
})

export const socialSetListResponseSchema = z.object({
  items: z.array(socialSetSummarySchema),
})

export type SocialSetSummary = z.infer<typeof socialSetSummarySchema>

export const releaseSummarySchema = z.object({
  id: z.string(),
  productSurfaceId: z.string().nullable().optional(),
  status: z.string(),
  title: z.string(),
})

export const releaseListResponseSchema = z.object({
  releases: z.array(releaseSummarySchema),
})

export type ReleaseSummary = z.infer<typeof releaseSummarySchema>

export const swipeItemInputSchema = z.object({
  authorHandle: z.string().max(80).nullish(),
  content: z.string().trim().min(1).max(5_000),
  platform: z.string().max(40).nullish(),
  socialSetId: z.string().max(128).nullish(),
  sourceUrl: z.string().max(500).nullish(),
  tags: z.array(z.string().max(40)).max(10).optional(),
  title: z.string().max(140).optional(),
})

export type SwipeItemInput = z.infer<typeof swipeItemInputSchema>

export const swipeItemResponseSchema = z.object({
  id: z.string(),
  title: z.string(),
  content: z.string(),
})

const uploadUrlResponseSchema = z.object({
  asset: z.object({
    id: z.string(),
    objectKey: z.string(),
    status: z.string(),
  }),
  uploadUrl: z.string().url(),
})

const completeAssetResponseSchema = z.object({
  asset: z.object({
    id: z.string(),
    objectKey: z.string(),
    status: z.string(),
  }),
})

export class ShotsApiError extends Error {
  readonly status: number
  constructor(message: string, status: number) {
    super(message)
    this.name = 'ShotsApiError'
    this.status = status
  }
}

function assertSafeUploadUrl(uploadUrl: string, apiOrigin: string): string {
  const parsedUpload = new URL(uploadUrl)
  const parsedApi = new URL(apiOrigin)
  if (parsedUpload.protocol === 'https:') return parsedUpload.toString()
  if (isLocalDevOrigin(parsedApi) && isLocalDevOrigin(parsedUpload)) {
    return parsedUpload.toString()
  }
  throw new ShotsApiError('Refused signed upload URL with non-HTTPS scheme.', 400)
}

function encodeBoundedParam(raw: string, maxEncodedChars = MAX_ENCODED_QUERY_CHARS): string {
  const trimmed = raw.trim()
  const full = encodeURIComponent(trimmed)
  if (full.length <= maxEncodedChars) return full
  // Split by Unicode code points so binary search never cuts a UTF-16 surrogate pair.
  const chars = Array.from(trimmed)
  let lo = 0
  let hi = chars.length
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2)
    if (encodeURIComponent(chars.slice(0, mid).join('')).length <= maxEncodedChars) {
      lo = mid
    } else {
      hi = mid - 1
    }
  }
  return encodeURIComponent(chars.slice(0, lo).join(''))
}

async function requestJson<T>(
  origin: string,
  apiKey: string,
  path: string,
  schema: z.ZodType<T>,
  init: { method?: 'GET' | 'POST'; body?: unknown; fetchImpl?: typeof fetch } = {}
): Promise<T> {
  const safeOrigin = normalizeShotsOrigin(origin)
  const trimmedKey = apiKey.trim()
  if (!trimmedKey) {
    throw new ShotsApiError('Paste a workspace API key first.', 401)
  }

  const fetchFn = init.fetchImpl ?? fetch
  const response = await fetchFn(`${safeOrigin}${path}`, {
    method: init.method ?? 'GET',
    credentials: 'omit',
    headers: {
      'content-type': 'application/json',
      'x-api-key': trimmedKey,
      'x-playbook-client': CLIENT_HEADER,
    },
    body: init.body === undefined ? undefined : JSON.stringify(init.body),
    redirect: 'error',
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })

  const payload = await response.json().catch(() => null)
  if (!response.ok) {
    const message =
      payload && typeof payload === 'object' && 'message' in payload && typeof payload.message === 'string'
        ? payload.message
        : payload && typeof payload === 'object' && 'error' in payload && typeof payload.error === 'string'
          ? payload.error
          : `Shots returned HTTP ${response.status}`
    throw new ShotsApiError(message, response.status)
  }

  const parsed = schema.safeParse(payload)
  if (!parsed.success) {
    throw new ShotsApiError('Shots returned an unexpected response format.', response.status)
  }
  return parsed.data
}

export async function getCurrentKeyInfo(
  origin: string,
  apiKey: string,
  fetchImpl?: typeof fetch
): Promise<KeyInfo> {
  return requestJson(origin, apiKey, '/api/v1/auth/me', keyInfoSchema, { fetchImpl })
}

export async function listSocialSets(
  origin: string,
  apiKey: string,
  fetchImpl?: typeof fetch
): Promise<SocialSetSummary[]> {
  const data = await requestJson(origin, apiKey, '/api/v1/social-sets', socialSetListResponseSchema, {
    fetchImpl,
  })
  return data.items
}

export async function listReleases(
  origin: string,
  apiKey: string,
  limit = 15,
  fetchImpl?: typeof fetch
): Promise<ReleaseSummary[]> {
  const safeLimit = Math.max(1, Math.min(50, Math.floor(limit)))
  const data = await requestJson(
    origin,
    apiKey,
    `/api/v1/releases?limit=${safeLimit}`,
    releaseListResponseSchema,
    { fetchImpl }
  )
  return data.releases
}

export async function createSwipeItem(
  origin: string,
  apiKey: string,
  input: SwipeItemInput,
  fetchImpl?: typeof fetch
): Promise<z.infer<typeof swipeItemResponseSchema>> {
  const parsed = swipeItemInputSchema.parse(input)
  return requestJson(origin, apiKey, '/api/v1/swipe-items', swipeItemResponseSchema, {
    method: 'POST',
    body: parsed,
    fetchImpl,
  })
}

export async function uploadScreenshotAsset(
  origin: string,
  apiKey: string,
  input: {
    blob: Blob
    fileName: string
    sha256: string
  },
  fetchImpl?: typeof fetch
): Promise<{ assetId: string; studioUrl: string }> {
  const safeOrigin = normalizeShotsOrigin(origin)
  const safeName = input.fileName.replace(/[^A-Za-z0-9._-]/g, '-').slice(0, 128) || 'capture.png'
  const signed = await requestJson(
    safeOrigin,
    apiKey,
    '/api/v1/assets/upload-url',
    uploadUrlResponseSchema,
    {
      method: 'POST',
      body: {
        bytes: input.blob.size,
        classification: 'input',
        contentType: 'image/png',
        fileName: safeName,
        sha256: input.sha256,
      },
      fetchImpl,
    }
  )

  const validatedUploadUrl = assertSafeUploadUrl(signed.uploadUrl, safeOrigin)
  const fetchFn = fetchImpl ?? fetch
  const putRes = await fetchFn(validatedUploadUrl, {
    method: 'PUT',
    credentials: 'omit',
    headers: {
      'content-type': 'image/png',
      'if-none-match': '*',
    },
    body: input.blob,
    redirect: 'error',
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (!putRes.ok) {
    throw new ShotsApiError(`Asset upload failed with HTTP ${putRes.status}.`, putRes.status)
  }

  const completed = await requestJson(
    safeOrigin,
    apiKey,
    `/api/v1/assets/${encodeURIComponent(signed.asset.id)}/complete`,
    completeAssetResponseSchema,
    {
      method: 'POST',
      body: { sha256: input.sha256 },
      fetchImpl,
    }
  )

  return {
    assetId: completed.asset.id,
    studioUrl: buildStudioAssetUrl(safeOrigin, completed.asset.id),
  }
}

export function buildStudioAssetUrl(origin: string, assetId: string): string {
  const safeOrigin = normalizeShotsOrigin(origin)
  return `${safeOrigin}/editor?asset=${encodeURIComponent(assetId)}`
}

export function buildReleaseEvidenceUrl(
  origin: string,
  releaseId: string,
  assetId: string,
  sourceUrl?: string
): string {
  const safeOrigin = normalizeShotsOrigin(origin)
  const params = new URLSearchParams({ attachAssetId: assetId })
  if (sourceUrl && /^https?:\/\//i.test(sourceUrl)) {
    params.set('attachSourceUrl', sourceUrl.slice(0, 500))
  }
  return `${safeOrigin}/releases/${encodeURIComponent(releaseId)}?${params.toString()}`
}

export function buildPublishDraftUrl(origin: string, text: string): string {
  const safeOrigin = normalizeShotsOrigin(origin)
  const trimmed = text.trim()
  return trimmed ? `${safeOrigin}/publish?new=${encodeBoundedParam(trimmed)}` : `${safeOrigin}/publish`
}

export function buildRepurposeUrl(origin: string, sourceUrl: string): string {
  const safeOrigin = normalizeShotsOrigin(origin)
  return `${safeOrigin}/publish?repurpose=${encodeURIComponent(sourceUrl.slice(0, 500))}`
}

export function buildVoiceSampleImportUrl(
  origin: string,
  socialSetId: string,
  sampleText: string
): string {
  const safeOrigin = normalizeShotsOrigin(origin)
  return `${safeOrigin}/settings/publishing-brands/${encodeURIComponent(socialSetId)}/writing-assistant?sample=${encodeBoundedParam(sampleText)}`
}
