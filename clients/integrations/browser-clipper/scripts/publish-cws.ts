#!/usr/bin/env node
/**
 * Publishes the built Chrome MV3 extension package to the Chrome Web Store via
 * the Chrome Web Store API v2 (`chromewebstore.googleapis.com/v2`), using a
 * short-lived OAuth2 access token from Google Cloud Workload Identity
 * Federation (OIDC) in GitHub Actions.
 *
 * Environment variables:
 *   CWS_PUBLISHER_ID   Chrome Web Store publisher UUID
 *   CWS_ITEM_ID        32-character Chrome Web Store item ID
 *   CWS_ACCESS_TOKEN   Short-lived Bearer token with chromewebstore scope
 *   CWS_ZIP_PATH       Path to built .zip archive (required unless mode=check)
 *   CWS_VERSION        Expected manifest/package version (defaults to package.json)
 *   CWS_MODE           check | upload-only | publish | staged-publish (default: check)
 */
import { appendFile, readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const API_BASE_URL = 'https://chromewebstore.googleapis.com'
const VALID_MODES = new Set(['check', 'upload-only', 'publish', 'staged-publish'])
const SAFE_PUBLISHER_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9_-]*$/
const SAFE_ITEM_ID_RE = /^[a-z]{32}$/
const SAFE_STATE_RE = /^[A-Z0-9_]+$/
// Chrome extension manifest versions are 1 to 4 dot-separated integers (0..65535), not all zero.
const CHROME_VERSION_RE = /^(?:0|[1-9]\d{0,4})(?:\.(?:0|[1-9]\d{0,4})){0,3}$/
const ACTIVE_SUBMITTED_STATES = new Set([
  'PENDING_REVIEW',
  'STAGED',
  'PUBLISHED',
  'PUBLISHED_TO_TESTERS',
])
const BLOCKING_SUBMISSION_STATES = new Set(['PENDING_REVIEW', 'STAGED'])
const REQUEST_TIMEOUT_MS = 30_000
const UPLOAD_TIMEOUT_MS = 120_000
const DEFAULT_POLL_INTERVAL_MS = 5_000
const DEFAULT_MAX_POLL_DURATION_MS = 300_000
const FETCH_STATUS_MAX_RETRIES = 3
const FETCH_STATUS_RETRY_BASE_MS = 1_000

export type PublishMode = 'check' | 'upload-only' | 'publish' | 'staged-publish'
export type PublishType = 'DEFAULT_PUBLISH' | 'STAGED_PUBLISH'

export interface PublishConfigInput {
  publisherId?: string
  itemId?: string
  accessToken?: string
  zipPath?: string
  version?: string
  mode?: string
}

export interface ValidatedPublishConfig {
  mode: PublishMode
  publisherId: string
  itemId: string
  accessToken: string
  version: string
  zipPath: string
}

export interface DistributionChannelStatus {
  crxVersion?: string
  deployPercentage?: number
}

export interface ItemRevisionStatus {
  state?: string
  distributionChannels?: DistributionChannelStatus[]
}

export interface FetchStatusResponse {
  name?: string
  itemId?: string
  publishedItemRevisionStatus?: ItemRevisionStatus
  submittedItemRevisionStatus?: ItemRevisionStatus
  lastAsyncUploadState?: string
  takenDown?: boolean
  warned?: boolean
}

export interface RevisionInfo {
  publishedState: string | null
  publishedVersions: string[]
  submittedState: string | null
  submittedVersions: string[]
  lastAsyncUploadState: string | null
  takenDown: boolean
  warned: boolean
}

export interface ActionDecision {
  action: 'skip' | PublishMode
  reason: string
  state: string
  info: RevisionInfo
}

export interface PublishResult {
  action: 'skip' | PublishMode
  published: boolean
  uploaded: boolean
  version: string
  state: string
  reason: string
}

export interface PublishDependencies {
  fetchImpl?: (input: string, init?: RequestInit) => Promise<Response>
  readFileImpl?: (path: string) => Promise<Uint8Array>
  sleepImpl?: (ms: number) => Promise<void>
  nowImpl?: () => number
  log?: (message: string) => void
  pollIntervalMs?: number
  maxPollDurationMs?: number
  fetchRetryBaseMs?: number
}

interface UploadResponse {
  name?: string
  itemId?: string
  crxVersion?: string
  uploadState?: string
}

interface PublishApiResponse {
  name?: string
  itemId?: string
  state?: string
}

class PartialPublishError extends Error {
  readonly partialResult: PublishResult

  constructor(message: string, partialResult: PublishResult) {
    super(message)
    this.name = 'PartialPublishError'
    this.partialResult = partialResult
  }
}

class HttpStatusError extends Error {
  readonly status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'HttpStatusError'
    this.status = status
  }
}

/**
 * Validates Chrome extension version syntax (1-4 integers in 0..65535, at least one non-zero).
 */
export function isValidChromeVersion(version: string): boolean {
  if (typeof version !== 'string' || !CHROME_VERSION_RE.test(version)) return false
  const parts = version.split('.').map(Number)
  return parts.every((part) => part <= 65535) && parts.some((part) => part > 0)
}

/**
 * Compares two Chrome manifest versions numerically (padding to 4 segments with zeros).
 * Returns -1 if a < b, 0 if equivalent, 1 if a > b.
 */
export function compareChromeVersions(a: string, b: string): -1 | 0 | 1 {
  const partsA = a.split('.').map(Number)
  const partsB = b.split('.').map(Number)
  for (let i = 0; i < 4; i += 1) {
    const numA = partsA[i] ?? 0
    const numB = partsB[i] ?? 0
    if (numA < numB) return -1
    if (numA > numB) return 1
  }
  return 0
}

function sanitizeState(raw: unknown, fallback = 'UNKNOWN'): string {
  if (typeof raw === 'string' && SAFE_STATE_RE.test(raw)) {
    return raw
  }
  return fallback
}

export function sanitizeWorkflowAnnotation(message: string, secretToRedact = ''): string {
  const scrubbed = secretToRedact ? message.split(secretToRedact).join('[REDACTED]') : message
  return scrubbed.replace(/%/g, '%25').replace(/\r/g, '%0D').replace(/\n/g, '%0A')
}

/**
 * Validates required configuration before making any network calls.
 */
export function validateConfig(raw: PublishConfigInput): ValidatedPublishConfig {
  const mode = raw.mode ?? 'check'
  if (!VALID_MODES.has(mode)) {
    throw new Error(
      `Invalid CWS mode "${mode}". Expected one of: ${[...VALID_MODES].join(', ')}.`
    )
  }

  const publisherId = String(raw.publisherId ?? '').trim()
  if (!SAFE_PUBLISHER_ID_RE.test(publisherId)) {
    throw new Error('CWS_PUBLISHER_ID must be a non-empty Chrome Web Store publisher ID.')
  }

  const itemId = String(raw.itemId ?? '').trim()
  if (!SAFE_ITEM_ID_RE.test(itemId)) {
    throw new Error('CWS_ITEM_ID must be a 32-character lowercase Chrome Web Store item ID.')
  }

  const accessToken = String(raw.accessToken ?? '').trim()
  if (!accessToken || /\s/.test(accessToken)) {
    throw new Error('CWS_ACCESS_TOKEN must be a non-empty Bearer token with no whitespace.')
  }

  const version = String(raw.version ?? '').trim()
  if (!isValidChromeVersion(version)) {
    throw new Error(
      `Version "${version}" is not a valid Chrome extension version (1-4 integers in 0..65535, not all zero).`
    )
  }

  const trimmedZip = String(raw.zipPath ?? '').trim()
  const zipPath = trimmedZip ? resolve(trimmedZip) : ''
  if (mode !== 'check' && !zipPath) {
    throw new Error(`CWS_ZIP_PATH is required for mode "${mode}".`)
  }

  return {
    mode: mode as PublishMode,
    publisherId,
    itemId,
    accessToken,
    version,
    zipPath,
  }
}

/**
 * Extracts normalized revision versions and lifecycle states from a fetchStatus payload.
 */
export function extractRevisionInfo(status: FetchStatusResponse): RevisionInfo {
  const publishedChannels = status?.publishedItemRevisionStatus?.distributionChannels ?? []
  const submittedChannels = status?.submittedItemRevisionStatus?.distributionChannels ?? []

  return {
    publishedState: status?.publishedItemRevisionStatus?.state ?? null,
    publishedVersions: publishedChannels
      .map((channel) => channel?.crxVersion)
      .filter((v): v is string => typeof v === 'string' && v.length > 0),
    submittedState: status?.submittedItemRevisionStatus?.state ?? null,
    submittedVersions: submittedChannels
      .map((channel) => channel?.crxVersion)
      .filter((v): v is string => typeof v === 'string' && v.length > 0),
    lastAsyncUploadState: status?.lastAsyncUploadState ?? null,
    takenDown: Boolean(status?.takenDown),
    warned: Boolean(status?.warned),
  }
}

function hasEquivalentVersion(versions: string[], target: string): boolean {
  return versions.some((v) =>
    isValidChromeVersion(v) ? compareChromeVersions(v, target) === 0 : v === target
  )
}

/**
 * Determines whether the target version should be skipped, checked, uploaded, or published.
 */
export function decideAction(params: {
  status: FetchStatusResponse
  version: string
  mode: PublishMode
}): ActionDecision {
  const { status, version, mode } = params
  const info = extractRevisionInfo(status)

  if (info.takenDown) {
    throw new Error(
      'Chrome Web Store item is currently taken down. Resolve policy issues in the Developer Dashboard before publishing.'
    )
  }

  if (hasEquivalentVersion(info.publishedVersions, version)) {
    return {
      action: 'skip',
      reason: 'already_published',
      state: sanitizeState(info.publishedState, 'PUBLISHED'),
      info,
    }
  }

  if (
    hasEquivalentVersion(info.submittedVersions, version) &&
    info.submittedState &&
    ACTIVE_SUBMITTED_STATES.has(info.submittedState)
  ) {
    return {
      action: 'skip',
      reason: 'already_submitted',
      state: sanitizeState(info.submittedState),
      info,
    }
  }

  for (const published of info.publishedVersions) {
    if (isValidChromeVersion(published) && compareChromeVersions(version, published) < 0) {
      throw new Error(
        `Version ${version} is lower than the currently published Chrome Web Store version (${published}). Bump package.json version before publishing.`
      )
    }
  }

  if (info.lastAsyncUploadState === 'IN_PROGRESS') {
    throw new Error(
      'Chrome Web Store has an asynchronous upload currently IN_PROGRESS. Wait for it to finish before starting another upload.'
    )
  }

  if (info.submittedState && BLOCKING_SUBMISSION_STATES.has(info.submittedState)) {
    const pendingLabel = info.submittedVersions.join(', ') || 'unknown'
    throw new Error(
      `Item already has a ${info.submittedState} submission (version ${pendingLabel}). Wait for completion or cancel/publish it in the Chrome Web Store Dashboard before uploading ${version}.`
    )
  }

  return {
    action: mode,
    reason: 'version_not_published',
    state: sanitizeState(info.publishedState, 'UNPUBLISHED'),
    info,
  }
}

async function parseApiResponse<T extends object>(
  response: Response,
  operation: string
): Promise<T> {
  const text = await response.text()
  let parsed: unknown = null
  let parseError = false
  if (text.trim().length > 0) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parseError = true
    }
  }

  if (!response.ok) {
    const errObj =
      parsed && typeof parsed === 'object' && !Array.isArray(parsed)
        ? (parsed as { error?: { message?: unknown; status?: unknown }; message?: unknown })
        : null
    const statusCode = typeof errObj?.error?.status === 'string' ? ` (${errObj.error.status})` : ''
    const apiMessage =
      (typeof errObj?.error?.message === 'string' ? errObj.error.message : null) ??
      (typeof errObj?.message === 'string' ? errObj.message : null) ??
      text.slice(0, 400)
    throw new HttpStatusError(
      `Chrome Web Store ${operation} failed with HTTP ${response.status}${statusCode}: ${apiMessage || response.statusText}`,
      response.status
    )
  }

  if (text.trim().length === 0) {
    return {} as T
  }

  if (parseError || typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    throw new Error(
      `Chrome Web Store ${operation} returned HTTP ${response.status} with an invalid non-JSON object body.`
    )
  }

  return parsed as T
}

function isTransientFetchError(error: unknown): boolean {
  if (error instanceof HttpStatusError) {
    return error.status === 429 || (error.status >= 500 && error.status <= 599)
  }
  return error instanceof TypeError || (error instanceof Error && error.name === 'TimeoutError')
}

async function fetchItemStatus(params: {
  fetchImpl: (input: string, init?: RequestInit) => Promise<Response>
  sleepImpl: (ms: number) => Promise<void>
  publisherId: string
  itemId: string
  accessToken: string
  retryBaseMs: number
}): Promise<FetchStatusResponse> {
  const url = `${API_BASE_URL}/v2/publishers/${encodeURIComponent(params.publisherId)}/items/${encodeURIComponent(params.itemId)}:fetchStatus`
  let lastError: unknown
  for (let attempt = 1; attempt <= FETCH_STATUS_MAX_RETRIES; attempt += 1) {
    try {
      const response = await params.fetchImpl(url, {
        method: 'GET',
        headers: {
          Authorization: `Bearer ${params.accessToken}`,
          Accept: 'application/json',
        },
        redirect: 'error',
        signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
      })
      return await parseApiResponse<FetchStatusResponse>(response, 'fetchStatus')
    } catch (error) {
      lastError = error
      if (attempt < FETCH_STATUS_MAX_RETRIES && isTransientFetchError(error)) {
        await params.sleepImpl(params.retryBaseMs * attempt)
        continue
      }
      throw error
    }
  }
  throw lastError
}

function assertValidZipBytes(zipBytes: Uint8Array): void {
  if (!zipBytes || zipBytes.byteLength < 4) {
    throw new Error('Cannot upload an empty or truncated Chrome extension archive.')
  }
  // ZIP local file header magic bytes: PK\x03\x04
  if (zipBytes[0] !== 0x50 || zipBytes[1] !== 0x4b || zipBytes[2] !== 0x03 || zipBytes[3] !== 0x04) {
    throw new Error('Chrome extension archive does not start with valid ZIP magic bytes (PK\\x03\\x04).')
  }
}

async function uploadPackage(params: {
  fetchImpl: (input: string, init?: RequestInit) => Promise<Response>
  sleepImpl: (ms: number) => Promise<void>
  nowImpl: () => number
  publisherId: string
  itemId: string
  accessToken: string
  zipBytes: Uint8Array
  expectedVersion: string
  pollIntervalMs: number
  maxPollDurationMs: number
  fetchRetryBaseMs: number
}): Promise<UploadResponse> {
  assertValidZipBytes(params.zipBytes)

  const url = `${API_BASE_URL}/upload/v2/publishers/${encodeURIComponent(params.publisherId)}/items/${encodeURIComponent(params.itemId)}:upload`
  const response = await params.fetchImpl(url, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${params.accessToken}`,
      'Content-Type': 'application/zip',
      Accept: 'application/json',
    },
    body: params.zipBytes as unknown as BodyInit,
    redirect: 'error',
    signal: AbortSignal.timeout(UPLOAD_TIMEOUT_MS),
  })
  const uploadResult = await parseApiResponse<UploadResponse>(response, 'upload')

  if (uploadResult.uploadState === 'SUCCEEDED') {
    if (!uploadResult.crxVersion || uploadResult.crxVersion !== params.expectedVersion) {
      throw new Error(
        `Uploaded archive manifest version (${uploadResult.crxVersion ?? 'missing'}) does not match expected version (${params.expectedVersion}). Aborting before publish.`
      )
    }
    return uploadResult
  }

  if (uploadResult.uploadState === 'IN_PROGRESS') {
    if (uploadResult.crxVersion && uploadResult.crxVersion !== params.expectedVersion) {
      throw new Error(
        `Uploaded archive manifest version (${uploadResult.crxVersion}) does not match expected version (${params.expectedVersion}). Aborting before publish.`
      )
    }

    const deadline = params.nowImpl() + params.maxPollDurationMs
    let lastObservedState = 'IN_PROGRESS'
    let consecutiveNotFound = 0

    while (params.nowImpl() < deadline) {
      const remaining = deadline - params.nowImpl()
      await params.sleepImpl(Math.min(params.pollIntervalMs, Math.max(0, remaining)))
      if (params.nowImpl() >= deadline) break

      const status = await fetchItemStatus({
        fetchImpl: params.fetchImpl,
        sleepImpl: params.sleepImpl,
        publisherId: params.publisherId,
        itemId: params.itemId,
        accessToken: params.accessToken,
        retryBaseMs: params.fetchRetryBaseMs,
      })

      lastObservedState = status.lastAsyncUploadState ?? 'MISSING'
      if (lastObservedState === 'SUCCEEDED') {
        return { ...uploadResult, uploadState: 'SUCCEEDED' }
      }
      if (lastObservedState === 'FAILED') {
        throw new Error('Chrome Web Store asynchronous package upload failed.')
      }
      if (lastObservedState === 'IN_PROGRESS') {
        consecutiveNotFound = 0
        continue
      }
      if (lastObservedState === 'NOT_FOUND') {
        consecutiveNotFound += 1
        if (consecutiveNotFound < 2) continue
      }
      throw new Error(
        `Chrome Web Store asynchronous upload entered unexpected state "${lastObservedState}".`
      )
    }

    throw new Error(
      `Timed out waiting for Chrome Web Store asynchronous upload after ${params.maxPollDurationMs}ms (lastAsyncUploadState=${lastObservedState}).`
    )
  }

  throw new Error(
    `Chrome Web Store package upload did not succeed (uploadState=${uploadResult.uploadState ?? 'UNKNOWN'}).`
  )
}

async function publishItem(params: {
  fetchImpl: (input: string, init?: RequestInit) => Promise<Response>
  publisherId: string
  itemId: string
  accessToken: string
  publishType: PublishType
}): Promise<PublishApiResponse> {
  const url = `${API_BASE_URL}/v2/publishers/${encodeURIComponent(params.publisherId)}/items/${encodeURIComponent(params.itemId)}:publish`
  const response = await params.fetchImpl(url, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${params.accessToken}`,
      'Content-Type': 'application/json',
      Accept: 'application/json',
    },
    body: JSON.stringify({ publishType: params.publishType }),
    redirect: 'error',
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  return parseApiResponse<PublishApiResponse>(response, 'publish')
}

export async function runPublish(
  rawConfig: PublishConfigInput,
  deps: PublishDependencies = {}
): Promise<PublishResult> {
  const fetchImpl = deps.fetchImpl ?? fetch
  const readFileImpl = deps.readFileImpl ?? readFile
  const sleepImpl =
    deps.sleepImpl ?? ((ms: number) => new Promise<void>((res) => setTimeout(res, ms)))
  const nowImpl = deps.nowImpl ?? Date.now
  const log = deps.log ?? ((message: string) => process.stdout.write(`${message}\n`))
  const pollIntervalMs = deps.pollIntervalMs ?? DEFAULT_POLL_INTERVAL_MS
  const maxPollDurationMs = deps.maxPollDurationMs ?? DEFAULT_MAX_POLL_DURATION_MS
  const fetchRetryBaseMs = deps.fetchRetryBaseMs ?? FETCH_STATUS_RETRY_BASE_MS

  const config = validateConfig(rawConfig)

  const status = await fetchItemStatus({
    fetchImpl,
    sleepImpl,
    publisherId: config.publisherId,
    itemId: config.itemId,
    accessToken: config.accessToken,
    retryBaseMs: fetchRetryBaseMs,
  })

  const decision = decideAction({
    status,
    version: config.version,
    mode: config.mode,
  })

  if (decision.info.warned) {
    log(
      '::warning::Chrome Web Store item has an active policy warning; inspect the Developer Dashboard.'
    )
  }

  if (decision.action === 'skip') {
    log(
      `Shots Capture & Clipper v${config.version} is already in Chrome Web Store (${decision.reason}, state=${decision.state}). Skipping.`
    )
    return {
      action: 'skip',
      published: false,
      uploaded: false,
      version: config.version,
      state: decision.state,
      reason: decision.reason,
    }
  }

  if (decision.action === 'check') {
    log(
      `Chrome Web Store check passed for v${config.version} (published=${decision.info.publishedVersions.join(',') || 'none'}, submitted=${decision.info.submittedVersions.join(',') || 'none'}). Ready to publish.`
    )
    return {
      action: 'check',
      published: false,
      uploaded: false,
      version: config.version,
      state: decision.state,
      reason: decision.reason,
    }
  }

  const zipBytes = await readFileImpl(config.zipPath)
  const uploadResult = await uploadPackage({
    fetchImpl,
    sleepImpl,
    nowImpl,
    publisherId: config.publisherId,
    itemId: config.itemId,
    accessToken: config.accessToken,
    zipBytes,
    expectedVersion: config.version,
    pollIntervalMs,
    maxPollDurationMs,
    fetchRetryBaseMs,
  })
  log(
    `Uploaded Chrome extension package v${uploadResult.crxVersion ?? config.version} to draft (uploadState=${uploadResult.uploadState}).`
  )

  if (decision.action === 'upload-only') {
    return {
      action: 'upload-only',
      published: false,
      uploaded: true,
      version: config.version,
      state: 'DRAFT_UPLOADED',
      reason: 'uploaded_draft',
    }
  }

  const publishType: PublishType =
    decision.action === 'staged-publish' ? 'STAGED_PUBLISH' : 'DEFAULT_PUBLISH'
  let publishResult: PublishApiResponse
  try {
    publishResult = await publishItem({
      fetchImpl,
      publisherId: config.publisherId,
      itemId: config.itemId,
      accessToken: config.accessToken,
      publishType,
    })
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    throw new PartialPublishError(
      `Draft v${config.version} was uploaded, but :publish failed: ${message}`,
      {
        action: decision.action,
        published: false,
        uploaded: true,
        version: config.version,
        state: 'UPLOADED_PUBLISH_FAILED',
        reason: 'publish_failed',
      }
    )
  }

  if (publishResult.state && !ACTIVE_SUBMITTED_STATES.has(publishResult.state)) {
    throw new PartialPublishError(
      `Chrome Web Store :publish returned non-active state "${publishResult.state}" for v${config.version}.`,
      {
        action: decision.action,
        published: false,
        uploaded: true,
        version: config.version,
        state: sanitizeState(publishResult.state),
        reason: 'publish_rejected',
      }
    )
  }

  const finalState = sanitizeState(publishResult.state, 'SUBMITTED')
  log(
    `Submitted Chrome extension v${config.version} with publishType=${publishType} (state=${finalState}).`
  )

  return {
    action: decision.action,
    published: true,
    uploaded: true,
    version: config.version,
    state: finalState,
    reason: 'submitted',
  }
}

function sanitizeOutputValue(value: string): string {
  return value.replace(/[\r\n]+/g, ' ').trim()
}

export async function writeGitHubOutputs(
  result: PublishResult,
  outputPath = process.env.GITHUB_OUTPUT
): Promise<void> {
  if (!outputPath) return
  const lines = [
    `action=${sanitizeOutputValue(result.action)}`,
    `uploaded=${result.uploaded ? 'true' : 'false'}`,
    `published=${result.published ? 'true' : 'false'}`,
    `state=${sanitizeOutputValue(sanitizeState(result.state))}`,
  ]
  await appendFile(outputPath, `${lines.join('\n')}\n`, 'utf8')
}

async function readDefaultVersion(): Promise<string> {
  const scriptDir = dirname(fileURLToPath(import.meta.url))
  const pkgPath = resolve(scriptDir, '../package.json')
  const pkg = JSON.parse(await readFile(pkgPath, 'utf8')) as { version?: unknown }
  return String(pkg.version ?? '')
}

async function main(): Promise<void> {
  const version = process.env.CWS_VERSION || (await readDefaultVersion())
  const result = await runPublish({
    publisherId: process.env.CWS_PUBLISHER_ID,
    itemId: process.env.CWS_ITEM_ID,
    accessToken: process.env.CWS_ACCESS_TOKEN,
    zipPath: process.env.CWS_ZIP_PATH,
    version,
    mode: process.env.CWS_MODE || 'check',
  })
  await writeGitHubOutputs(result)
}

const isMain = Boolean(
  process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)
)
if (isMain) {
  main().catch(async (error: unknown) => {
    if (error instanceof PartialPublishError) {
      await writeGitHubOutputs(error.partialResult).catch(() => {})
    }
    const rawMessage = error instanceof Error ? error.message : String(error)
    const safe = sanitizeWorkflowAnnotation(rawMessage, process.env.CWS_ACCESS_TOKEN ?? '')
    console.error(`::error::${safe}`)
    process.exit(1)
  })
}
