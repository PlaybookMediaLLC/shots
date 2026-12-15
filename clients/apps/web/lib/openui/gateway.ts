import 'server-only'

import { lookup } from 'node:dns/promises'
import type { LibraryJSONSchema, LibrarySpec } from '@openuidev/lang-core'
import { aiCreditMeter } from '@/lib/ai/metering'
import type { ModelCallMeter } from '@/lib/ai/models/middleware'
import { testHooksAllowed } from '@/lib/e2e-hooks'
import { isBlockedAddressOrHost, isPublicAddress, type Resolver } from '@/lib/launch/safe-fetch'
import { buildShotsCloudOpenUiConfig } from './prompt'
import {
  hasOpenUiContent,
  parseOpenUiReply,
  replaceOpenUiBlockAt,
  sanitizeOpenUiModelOutput,
  stripOpenUiCodeFences,
  validateOpenUiProgram,
} from './protocol'
import { shotsOpenUiJsonSchema, shotsOpenUiLibrarySpec } from './spec'

const defaultDnsResolver: Resolver = async (hostname) =>
  lookup(hostname, { all: true, verbatim: true })

/**
 * Server-only production reliability layer for OpenUI Lang generations in Shots:
 *
 * 1. Validates every generated OpenUI block against the canonical library JSON
 *    Schema using `@openuidev/lang-core`'s parser.
 * 2. When optional OpenUI Autofix credentials (`OPENUI_GATEWAY_API_KEY` or
 *    `THESYS_API_KEY`) are configured (and the turn is not BYOK), repairs
 *    invalid blocks via OpenUI's Autofix API (`https://api.thesys.dev/v1/autofix`)
 *    with strict SSRF DNS checks, `redirect: 'error'`, and a 256 KB response cap.
 * 3. Emits non-PII structured reliability counts without logging customer text.
 */

const DEFAULT_OPENUI_AUTOFIX_URL = 'https://api.thesys.dev/v1/autofix'
const AUTOFIX_TIMEOUT_MS = 12_000
const AUTOFIX_MAX_RESPONSE_BYTES = 256 * 1024
const AUTOFIX_FALLBACK_COST_USD = 0.01
const MAX_AUTOFIX_ATTEMPTS_PER_REPLY = 1

/** Environment source injected in tests or read from `process.env`. */
export type OpenUiEnvSource = Record<string, string | undefined>

/** Outcome of validating (and optionally repairing) an OpenUI Lang reply. */
export type OpenUiReliabilityStatus =
  | 'no_openui'
  | 'already_valid'
  | 'fixed'
  | 'invalid_unrepaired'

/** Structured report from {@link validateAndMaybeRepairOpenUiReply}. */
export type OpenUiReliabilityResult = {
  autofixAttempted: boolean
  errorCodes: string[]
  errorCount: number
  reply: string
  status: OpenUiReliabilityStatus
}

/** Resolve the configured OpenUI Gateway / Autofix API key, if present. */
export function resolveOpenUiApiKey(env: OpenUiEnvSource = process.env): string | undefined {
  const raw = env.OPENUI_GATEWAY_API_KEY?.trim() || env.THESYS_API_KEY?.trim()
  return raw || undefined
}

/**
 * Validate an OpenUI endpoint base URL against SSRF rules: rejects credentials,
 * query/hash fragments, non-web ports, non-HTTPS schemes, and private/reserved
 * hostnames (localhost/HTTP allowed only under test hooks).
 */
export function resolveSafeOpenUiBaseUrl(
  override: string | undefined,
  fallback: string
): string {
  const candidate = override?.trim() || fallback
  let parsed: URL
  try {
    parsed = new URL(candidate)
  } catch {
    return fallback
  }
  const allowLocalTest = testHooksAllowed()
  if (parsed.username || parsed.password || parsed.search || parsed.hash) {
    return fallback
  }
  if (parsed.protocol !== 'https:' && !(allowLocalTest && parsed.protocol === 'http:')) {
    return fallback
  }
  if (!allowLocalTest && parsed.port && parsed.port !== '443') {
    return fallback
  }
  if (!allowLocalTest && isBlockedAddressOrHost(parsed.hostname)) {
    return fallback
  }
  return `${parsed.origin}${parsed.pathname}`.replace(/\/+$/, '')
}

/** Resolved OpenUI Autofix endpoint URL. */
export function resolveOpenUiAutofixUrl(env: OpenUiEnvSource = process.env): string {
  return resolveSafeOpenUiBaseUrl(env.OPENUI_AUTOFIX_BASE_URL, DEFAULT_OPENUI_AUTOFIX_URL)
}

async function assertPublicAutofixHost(
  baseUrl: string,
  resolveHostImpl: Resolver = defaultDnsResolver
): Promise<boolean> {
  let parsed: URL
  try {
    parsed = new URL(baseUrl)
  } catch {
    return false
  }
  if (parsed.username || parsed.password || parsed.search || parsed.hash) return false
  const allowLocalTest = testHooksAllowed()
  if (parsed.protocol !== 'https:' && !(allowLocalTest && parsed.protocol === 'http:')) return false
  if (allowLocalTest) return true
  if (parsed.port && parsed.port !== '443') return false
  if (isBlockedAddressOrHost(parsed.hostname)) return false
  try {
    const resolved = await resolveHostImpl(parsed.hostname)
    return resolved.length > 0 && resolved.every((entry) => isPublicAddress(entry.address))
  } catch {
    return false
  }
}

async function readBoundedText(response: Response, maxBytes: number): Promise<string | null> {
  if (!response.body) {
    const text = await response.text()
    return new TextEncoder().encode(text).byteLength <= maxBytes ? text : null
  }
  const reader = response.body.getReader()
  const chunks: Uint8Array[] = []
  let total = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      total += value.byteLength
      if (total > maxBytes) {
        await reader.cancel().catch(() => undefined)
        return null
      }
      chunks.push(value)
    }
  } catch {
    return null
  }
  const merged = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    merged.set(chunk, offset)
    offset += chunk.byteLength
  }
  return new TextDecoder().decode(merged)
}

type AutofixChatResponse = {
  choices?: Array<{ message?: { content?: string | null } }>
  fix_summary?: { status?: string }
  usage?: { cost?: unknown }
}

type AutofixValidationError = {
  code: string
  hint?: string
  message: string
}

function formatAutofixErrors(errors: readonly AutofixValidationError[] | undefined): string {
  if (!errors || errors.length === 0) {
    return 'Fix syntax and schema validation errors in the OpenUI Lang block below. Preserve existing text and data.'
  }
  const lines = errors.slice(0, 12).map((error) => {
    const cleanCode = sanitizeOpenUiModelOutput(error.code).slice(0, 80)
    const cleanMsg = sanitizeOpenUiModelOutput(error.message).slice(0, 200)
    const cleanHint = error.hint ? ` (${sanitizeOpenUiModelOutput(error.hint).slice(0, 120)})` : ''
    return `- [${cleanCode}] ${cleanMsg}${cleanHint}`
  })
  return [
    'Fix only the OpenUI Lang syntax/schema validation errors listed below. Preserve existing labels and data; do not invent content.',
    ...lines,
  ].join('\n')
}

async function admitAutofixMeter(
  meter: ModelCallMeter | null | undefined
): Promise<((costUsd: number) => Promise<void>) | null | 'refused'> {
  if (meter === null) return null
  const activeMeter = meter ?? aiCreditMeter
  try {
    return await activeMeter.admit()
  } catch {
    return 'refused'
  }
}

/**
 * Call OpenUI's Autofix API (`POST /chat/completions`, `model: "openui/autofix"`)
 * with cached `]]>openui:config` header, SSRF DNS checks, `redirect: 'error'`,
 * credit metering, and bounded response reading. Never sends raw customer prompts.
 */
export async function callOpenUiAutofix({
  apiKey,
  baseUrl,
  fetchImpl = fetch,
  generation,
  librarySpec,
  meter,
  resolveHostImpl = defaultDnsResolver,
  signal,
  validationErrors,
}: {
  apiKey: string
  baseUrl: string
  fetchImpl?: typeof fetch
  generation: string
  librarySpec: LibrarySpec
  /** Credit meter to charge; defaults to `aiCreditMeter` when inside a credit scope, or `null` to disable. */
  meter?: ModelCallMeter | null
  resolveHostImpl?: Resolver
  signal?: AbortSignal
  /** Deprecated and ignored: raw customer prompts are never sent to external Autofix. */
  userPrompt?: string
  validationErrors?: readonly AutofixValidationError[]
}): Promise<{ content: string; status: string } | null> {
  const safeBase = resolveSafeOpenUiBaseUrl(baseUrl, '')
  if (!safeBase || !(await assertPublicAutofixHost(safeBase, resolveHostImpl))) return null

  const recordCost = await admitAutofixMeter(meter)
  if (recordCost === 'refused') return null

  const cloudConfig = buildShotsCloudOpenUiConfig(librarySpec)
  const cleanGeneration = sanitizeOpenUiModelOutput(generation)

  const messages: Array<{ content: string; role: 'system' | 'user' | 'assistant' }> = [
    { content: cloudConfig, role: 'system' },
    { content: formatAutofixErrors(validationErrors), role: 'user' },
    { content: cleanGeneration, role: 'assistant' },
  ]

  const timeoutController = new AbortController()
  const timer = setTimeout(() => timeoutController.abort(), AUTOFIX_TIMEOUT_MS)
  const combinedSignal = signal
    ? AbortSignal.any([signal, timeoutController.signal])
    : timeoutController.signal

  try {
    const response = await fetchImpl(`${safeBase}/chat/completions`, {
      body: JSON.stringify({
        messages,
        model: 'openui/autofix',
        stream: false,
      }),
      headers: {
        authorization: `Bearer ${apiKey}`,
        'content-type': 'application/json',
      },
      method: 'POST',
      redirect: 'error',
      signal: combinedSignal,
    })
    if (!response.ok) return null
    const rawBody = await readBoundedText(response, AUTOFIX_MAX_RESPONSE_BYTES)
    if (!rawBody) return null
    const payload = JSON.parse(rawBody) as AutofixChatResponse
    const reportedCost = payload.usage?.cost
    const costUsd =
      typeof reportedCost === 'number' && Number.isFinite(reportedCost) && reportedCost > 0
        ? reportedCost
        : AUTOFIX_FALLBACK_COST_USD
    if (recordCost) {
      await recordCost(costUsd)
    }
    const content = payload.choices?.[0]?.message?.content?.trim()
    if (!content) return null
    return {
      content,
      status: payload.fix_summary?.status ?? 'fixed',
    }
  } catch {
    return null
  } finally {
    clearTimeout(timer)
  }
}

/**
 * Validate every OpenUI Lang block in `reply` against `librarySchema` and, when
 * invalid and Autofix is configured (non-BYOK), attempt repair before returning.
 */
export async function validateAndMaybeRepairOpenUiReply({
  allowExternalAutofix = true,
  env = process.env,
  fetchImpl = fetch,
  librarySchema = shotsOpenUiJsonSchema,
  librarySpec = shotsOpenUiLibrarySpec,
  meter,
  reply,
  resolveHostImpl = defaultDnsResolver,
  rootName = 'Stack',
  signal,
  surface = 'assistant',
}: {
  allowExternalAutofix?: boolean
  env?: OpenUiEnvSource
  fetchImpl?: typeof fetch
  librarySchema?: LibraryJSONSchema
  librarySpec?: LibrarySpec
  meter?: ModelCallMeter | null
  reply: string
  resolveHostImpl?: Resolver
  rootName?: string
  signal?: AbortSignal
  surface?: string
  /** Deprecated and ignored: raw customer prompts are never forwarded to external Autofix. */
  userPrompt?: string
}): Promise<OpenUiReliabilityResult> {
  const sanitized = sanitizeOpenUiModelOutput(reply)
  if (!hasOpenUiContent(sanitized, { streaming: false })) {
    return {
      autofixAttempted: false,
      errorCodes: [],
      errorCount: 0,
      reply: sanitized,
      status: 'no_openui',
    }
  }

  const parsed = parseOpenUiReply(sanitized, { streaming: false })
  const openUiBlocks = parsed.segments.filter(
    (segment): segment is Extract<typeof segment, { kind: 'openui' }> => segment.kind === 'openui'
  )
  if (openUiBlocks.length === 0) {
    return {
      autofixAttempted: false,
      errorCodes: [],
      errorCount: 0,
      reply: sanitized,
      status: 'no_openui',
    }
  }

  let currentReply = sanitized
  let autofixAttempted = false
  let autofixAttempts = 0
  let anyFixed = false
  const remainingErrorCodes = new Set<string>()
  let remainingErrors = 0
  const apiKey = allowExternalAutofix ? resolveOpenUiApiKey(env) : undefined

  for (let blockIdx = 0; blockIdx < openUiBlocks.length; blockIdx += 1) {
    const block = openUiBlocks[blockIdx]!
    const initial = validateOpenUiProgram(block.code, librarySchema, rootName)
    if (initial.valid) continue

    if (!apiKey || autofixAttempts >= MAX_AUTOFIX_ATTEMPTS_PER_REPLY) {
      remainingErrors += initial.errors.length
      for (const error of initial.errors) remainingErrorCodes.add(error.code)
      continue
    }

    autofixAttempted = true
    autofixAttempts += 1
    const repaired = await callOpenUiAutofix({
      apiKey,
      baseUrl: resolveOpenUiAutofixUrl(env),
      fetchImpl,
      generation: block.code,
      librarySpec,
      meter,
      resolveHostImpl,
      signal,
      validationErrors: initial.errors,
    })

    if (repaired) {
      const cleanFixed = stripOpenUiCodeFences(repaired.content)
      const rechecked = validateOpenUiProgram(cleanFixed, librarySchema, rootName)
      if (rechecked.valid) {
        currentReply = replaceOpenUiBlockAt(currentReply, blockIdx, cleanFixed)
        anyFixed = true
        continue
      }
    }

    remainingErrors += initial.errors.length
    for (const error of initial.errors) remainingErrorCodes.add(error.code)
  }

  if (remainingErrors === 0) {
    if (anyFixed) {
      console.warn('OpenUI reliability.', {
        autofixAttempted,
        errorCodes: [],
        errorCount: 0,
        status: 'fixed',
        surface,
      })
    }
    return {
      autofixAttempted,
      errorCodes: [],
      errorCount: 0,
      reply: currentReply,
      status: anyFixed ? 'fixed' : 'already_valid',
    }
  }

  const codes = [...remainingErrorCodes]
  console.warn('OpenUI reliability.', {
    autofixAttempted,
    errorCodes: codes,
    errorCount: remainingErrors,
    status: 'invalid_unrepaired',
    surface,
  })
  return {
    autofixAttempted,
    errorCodes: codes,
    errorCount: remainingErrors,
    reply: currentReply,
    status: 'invalid_unrepaired',
  }
}
