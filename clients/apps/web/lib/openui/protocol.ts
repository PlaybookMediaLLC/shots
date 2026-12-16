import {
  buildMessage,
  createParser,
  parseMessage,
  type LibraryJSONSchema,
  type OpenUIError,
  type ParseResult,
  type Parser,
  type ValidationError,
} from '@openuidev/lang-core'
import {
  hasOpenUiContent,
  safeExternalHttpUrl,
  sanitizeOpenUiModelOutput,
  stripOpenUiProtocolForModel,
} from './detect'

export {
  hasOpenUiContent,
  safeExternalHttpUrl,
  sanitizeOpenUiModelOutput,
  stripOpenUiProtocolForModel,
}

/**
 * OpenUI inline-mode extraction, Message Protocol serialization/deserialization,
 * and parser validation utilities.
 *
 * Intentionally does NOT import `./spec` so consumers that only need parsing or
 * email validation never pull the 36-component workspace Zod schema.
 */

/** One ordered segment extracted from an inline-mode OpenUI assistant reply. */
export type OpenUiReplySegment =
  | { kind: 'markdown'; text: string }
  | { kind: 'openui'; code: string; closed: boolean }

const OPENUI_FENCE_START = /^```(?:openui(?:-lang)?)\s*$/i
const PARTIAL_OPENUI_FENCE_LINE = /^```openui(?:-(?:l(?:a(?:n(?:g)?)?)?)?)?\s*$/i
const FENCE_END = /^```\s*$/
const UNFENCED_OPENUI_START =
  /^(?:root\s*=\s*(?:[A-Z][A-Za-z0-9_]*\s*\(|\$[a-zA-Z_]\w*)|\$[a-zA-Z_]\w*\s*=|[a-z][A-Za-z0-9_]*\s*=\s*Query\s*\()/

/**
 * Parse a reply (raw text or OpenUI Message Protocol envelope) into ordered
 * markdown prose and OpenUI Lang code segments, supporting partial streaming
 * fences cleanly without flickering.
 */
export function parseOpenUiReply(
  raw: string,
  options: { streaming?: boolean } = {}
): {
  attributes: Record<string, string>
  content: string
  end: boolean
  formState: Record<string, unknown> | undefined
  segments: OpenUiReplySegment[]
} {
  const parsed = parseMessage(raw, { streaming: options.streaming })
  const normalized = parsed.content.replace(/\r\n/g, '\n')
  const formState = extractFormState(parsed.context)

  if (!normalized.trim()) {
    return {
      attributes: parsed.attributes,
      content: parsed.content,
      end: parsed.end,
      formState,
      segments: [],
    }
  }

  const trimmedStart = normalized.trimStart()
  const hasFencedOpenUi = /^```openui(?:-lang)?\s*$/im.test(normalized)

  // Case 1: Pure unfenced OpenUI Lang program (e.g. Email mode or Gateway direct stream).
  if (!hasFencedOpenUi && UNFENCED_OPENUI_START.test(trimmedStart)) {
    return {
      attributes: parsed.attributes,
      content: parsed.content,
      end: parsed.end,
      formState,
      segments: [{ closed: !options.streaming, code: normalized.trim(), kind: 'openui' }],
    }
  }

  // Case 2: Inline mode — prose with one or more fenced ```openui / ```openui-lang blocks.
  const lines = normalized.split('\n')
  const segments: OpenUiReplySegment[] = []
  let markdownLines: string[] = []
  let openUiLines: string[] = []
  let inOpenUiFence = false
  let inOtherFence = false

  const flushMarkdown = () => {
    const text = markdownLines.join('\n').trim()
    if (text) segments.push({ kind: 'markdown', text })
    markdownLines = []
  }

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]!
    const trimmedLine = line.trim()
    const isLastLine = i === lines.length - 1

    if (!inOpenUiFence && !inOtherFence) {
      if (OPENUI_FENCE_START.test(trimmedLine)) {
        flushMarkdown()
        inOpenUiFence = true
        openUiLines = []
        continue
      }
      // Hold back partial ```openui-la fence header at the very end of a stream.
      if (options.streaming && isLastLine && PARTIAL_OPENUI_FENCE_LINE.test(trimmedLine)) {
        flushMarkdown()
        continue
      }
    }

    if (inOpenUiFence) {
      if (FENCE_END.test(trimmedLine)) {
        const code = openUiLines.join('\n').trim()
        if (code) segments.push({ closed: true, code, kind: 'openui' })
        openUiLines = []
        inOpenUiFence = false
      } else {
        openUiLines.push(line)
      }
      continue
    }

    if (!inOtherFence && /^```/.test(trimmedLine)) {
      inOtherFence = true
      markdownLines.push(line)
      continue
    }
    if (inOtherFence && FENCE_END.test(trimmedLine)) {
      inOtherFence = false
      markdownLines.push(line)
      continue
    }
    markdownLines.push(line)
  }

  if (inOpenUiFence) {
    const code = openUiLines.join('\n').trim()
    if (code) segments.push({ closed: false, code, kind: 'openui' })
  } else {
    flushMarkdown()
  }

  return {
    attributes: parsed.attributes,
    content: parsed.content,
    end: parsed.end,
    formState,
    segments,
  }
}

function extractFormState(context: unknown): Record<string, unknown> | undefined {
  if (!context || typeof context !== 'object' || Array.isArray(context)) return undefined
  const record = context as Record<string, unknown>
  if (
    record.formState &&
    typeof record.formState === 'object' &&
    !Array.isArray(record.formState)
  ) {
    return record.formState as Record<string, unknown>
  }
  return undefined
}

/**
 * Serialize a completed OpenUI message together with persisted interactive form
 * or `$variable` state using OpenUI's standard `]]>openui:` Message Protocol.
 */
export function serializeOpenUiMessage({
  content,
  formState,
  libraryId = 'shots@1.0.0',
}: {
  content: string
  formState?: Record<string, unknown>
  libraryId?: string
}): string {
  const cleanContent = stripOpenUiProtocolForModel(content)
  const hasState = Boolean(formState && Object.keys(formState).length > 0)
  return buildMessage({
    attributes: { library: libraryId },
    content: cleanContent,
    context: hasState ? { formState } : undefined,
    end: true,
  })
}

function unwrapFormFieldValue(raw: unknown): unknown {
  if (raw && typeof raw === 'object' && !Array.isArray(raw) && 'value' in raw) {
    const record = raw as Record<string, unknown>
    const keys = Object.keys(record)
    if (keys.every((key) => key === 'value' || key === 'componentType')) {
      return record.value
    }
  }
  return raw
}

/**
 * Format an interactive `@ToAssistant` click (plus optional form state and
 * context payload) into clean plain text for the next user turn, unwrapping
 * `@openuidev/react-lang` field envelopes and omitting UI-only tab keys.
 */
export function formatOpenUiFollowUpMessage({
  context,
  formState,
  message,
}: {
  context?: unknown
  formState?: Record<string, unknown>
  message: string
}): string {
  const base = message.trim()
  const extras: string[] = []
  if (formState && Object.keys(formState).length > 0) {
    const entries = Object.entries(formState)
      .filter(([key]) => !key.startsWith('tabs:'))
      .map(([key, rawValue]) => [key, unwrapFormFieldValue(rawValue)] as const)
      .filter(([, value]) => value !== undefined && value !== null && value !== '')
      .slice(0, 12)
      .map(([key, value]) => `${key}: ${typeof value === 'string' ? value : JSON.stringify(value)}`)
    if (entries.length > 0) extras.push(`Selected values: ${entries.join(', ')}`)
  }
  if (context !== undefined && context !== null) {
    const serialized = typeof context === 'string' ? context : JSON.stringify(context)
    if (serialized && serialized !== '{}') extras.push(`Context: ${serialized.slice(0, 400)}`)
  }
  return extras.length > 0 ? `${base}\n\n${extras.join('\n')}` : base
}

/** Format parser or runtime `OpenUIError[]` into an LLM-ready repair prompt (skipping warnings). */
export function formatOpenUiRepairPrompt(errors: readonly OpenUIError[]): string | null {
  const blocking = errors.filter((error) => error.severity !== 'warning')
  if (blocking.length === 0) return null
  const lines = blocking.slice(0, 8).map((error) => {
    const stmt = error.statementId ? `"${error.statementId}": ` : ''
    const hint = error.hint ? `\nHint: ${error.hint}` : ''
    return `[${error.source}/${error.code}] ${stmt}${error.message}${hint}`
  })
  return `Fix these OpenUI Lang errors and return a corrected \`\`\`openui block:\n\n${lines.join('\n\n')}`
}

/** Result of parsing and validating an OpenUI Lang program against a library JSON Schema. */
export type OpenUiValidationReport = {
  errors: ValidationError[]
  hasRoot: boolean
  result: ParseResult
  statementCount: number
  valid: boolean
  warnings: ValidationError[]
}

const parserCache = new WeakMap<LibraryJSONSchema, Map<string, Parser>>()

function getCachedParser(schema: LibraryJSONSchema, rootName: string): Parser {
  let byRoot = parserCache.get(schema)
  if (!byRoot) {
    byRoot = new Map()
    parserCache.set(schema, byRoot)
  }
  let parser = byRoot.get(rootName)
  if (!parser) {
    parser = createParser(schema, rootName)
    byRoot.set(rootName, parser)
  }
  return parser
}

/** Validate an OpenUI Lang program using `@openuidev/lang-core`'s real parser (never throws). */
export function validateOpenUiProgram(
  code: string,
  schema: LibraryJSONSchema,
  rootName = 'Stack'
): OpenUiValidationReport {
  const parser = getCachedParser(schema, rootName)
  let result: ParseResult
  try {
    result = parser.parse(code)
  } catch (error) {
    const message = error instanceof Error ? error.message : 'Parser exception'
    const fallbackError: ValidationError = {
      code: 'no-root',
      component: rootName,
      message,
      path: '',
    }
    return {
      errors: [fallbackError],
      hasRoot: false,
      result: {
        meta: {
          errors: [fallbackError],
          incomplete: true,
          orphaned: [],
          statementCount: 0,
          unresolved: [],
        },
        mutationStatements: [],
        queryStatements: [],
        root: null,
        stateDeclarations: {},
      },
      statementCount: 0,
      valid: false,
      warnings: [],
    }
  }
  const allErrors = result.meta.errors ?? []
  const warnings = allErrors.filter((error) => error.severity === 'warning')
  const errors = allErrors.filter((error) => error.severity !== 'warning')
  const hasRoot = result.root !== null || result.rootExpression !== undefined
  return {
    errors,
    hasRoot,
    result,
    statementCount: result.meta.statementCount,
    valid: hasRoot && errors.length === 0,
    warnings,
  }
}

/**
 * Replace the `blockIndex`-th fenced OpenUI block (closed or unclosed) inside
 * `reply` with `repairedProgram`, using a callback replacer so `$&`/`$$` tokens
 * in `repairedProgram` are never misinterpreted.
 */
export function replaceOpenUiBlockAt(
  reply: string,
  blockIndex: number,
  repairedProgram: string
): string {
  const cleanProgram = stripOpenUiCodeFences(repairedProgram)
  if (!cleanProgram) return reply
  const normalized = reply.replace(/\r\n/g, '\n')
  const fenceRegex = /```openui(?:-lang)?\n[\s\S]*?(?:```|$)/gi
  let current = 0
  let replaced = false
  const next = normalized.replace(fenceRegex, (match) => {
    const idx = current
    current += 1
    if (idx !== blockIndex) return match
    replaced = true
    return `\`\`\`openui\n${cleanProgram}\n\`\`\``
  })
  return replaced ? next : cleanProgram
}

/** Replace the first OpenUI code block inside an inline-mode reply with a repaired program. */
export function replaceFirstOpenUiBlock(reply: string, repairedProgram: string): string {
  return replaceOpenUiBlockAt(reply, 0, repairedProgram)
}

/**
 * Extract raw OpenUI Lang code, removing any `]]>openui:` envelope markers and
 * surrounding triple-backtick fences (even when wrapped in stray prose).
 */
export function stripOpenUiCodeFences(text: string): string {
  const unwrapped = stripOpenUiProtocolForModel(text).replace(/\r\n/g, '\n').trim()
  const exactMatch = unwrapped.match(/^```(?:openui(?:-lang)?)?\n([\s\S]*?)```$/i)
  if (exactMatch) return exactMatch[1]!.trim()
  const embeddedMatch = unwrapped.match(/```(?:openui(?:-lang)?)\n([\s\S]*?)(?:```|$)/i)
  if (embeddedMatch) return embeddedMatch[1]!.trim()
  return unwrapped
}
