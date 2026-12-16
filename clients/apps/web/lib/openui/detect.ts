/**
 * Zero-dependency OpenUI detection, protocol hygiene, and URL validation helpers.
 *
 * Kept strictly free of `@openuidev/lang-core`, `zod`, and React imports so
 * `PlatformShell`, `AssistantMessage`, `CampaignCopilot`, and `saved-thread.ts`
 * can detect OpenUI replies and strip protocol markers without pulling OpenUI's
 * parser or component library into the root Next.js bundle.
 */

const HAS_OPENUI_MARKER_RE = /\]\]>openui:/i
const OPENUI_MARKER_LINE_RE = /^\]\]>openui:(content|context|end|config)(?:[?\s].*)?$/i
const OPENUI_MARKER_ANYWHERE_RE = /\]\]>openui:[^\r\n]*/gi
const PARTIAL_OPENUI_FENCE_STREAMING_RE = /```openui(?:-(?:l(?:a(?:n(?:g)?)?)?)?)?(?:\r?\n|$)/i
const COMPLETE_OPENUI_FENCE_RE = /```openui(?:-lang)?(?:\r?\n|$)/i
const UNFENCED_OPENUI_START_RE =
  /^\s*(?:root\s*=\s*(?:[A-Z][A-Za-z0-9_]*\s*\(|\$[a-zA-Z_]\w*)|\$[a-zA-Z_]\w*\s*=|[a-z][A-Za-z0-9_]*\s*=\s*Query\s*\()/

/**
 * Pure-string extraction of the content body from OpenUI's `]]>openui:` Message
 * Protocol envelope, avoiding any dependency on `@openuidev/lang-core`.
 */
function unwrapEnvelopeContent(raw: string, streaming = false): string {
  const normalized = raw.replace(/\r\n/g, '\n')
  if (!HAS_OPENUI_MARKER_RE.test(normalized)) return normalized

  const lines = normalized.split('\n')
  let lastContentIdx = -1
  for (let i = 0; i < lines.length; i += 1) {
    if (/^\]\]>openui:content(?:[?\s]|$)/i.test(lines[i]!)) {
      lastContentIdx = i
    }
  }
  if (lastContentIdx === -1) return normalized

  const bodyLines: string[] = []
  for (let i = lastContentIdx + 1; i < lines.length; i += 1) {
    const line = lines[i]!
    if (OPENUI_MARKER_LINE_RE.test(line)) break
    if (streaming && i === lines.length - 1 && /^\]\]>(?:o(?:p(?:e(?:n(?:u(?:i)?)?)?)?)?)?$/i.test(line)) {
      break
    }
    bodyLines.push(line)
  }
  return bodyLines.join('\n')
}

/**
 * Fast, zero-dependency predicate deciding whether a reply needs the
 * lazy-loaded OpenUI renderer. When `streaming` is true, partial fence headers
 * like ```` ```openui-la ```` stay true to prevent mid-stream mount flicker.
 */
export function hasOpenUiContent(raw: string, options: { streaming?: boolean } = {}): boolean {
  if (!raw) return false
  const content = unwrapEnvelopeContent(raw, options.streaming)
  const fenceRe = options.streaming ? PARTIAL_OPENUI_FENCE_STREAMING_RE : COMPLETE_OPENUI_FENCE_RE
  if (fenceRe.test(content)) return true
  return UNFENCED_OPENUI_START_RE.test(content)
}

/**
 * Strip OpenUI Message Protocol envelopes AND any stray/injected `]]>openui:`
 * marker sequences before sending conversation history back to an LLM.
 */
export function stripOpenUiProtocolForModel(raw: string): string {
  if (!raw || !HAS_OPENUI_MARKER_RE.test(raw)) return raw
  const unwrapped = unwrapEnvelopeContent(raw, false)
  return unwrapped.replace(OPENUI_MARKER_ANYWHERE_RE, '').trim()
}

/**
 * Remove any prompt-injected `]]>openui:` protocol marker sequences from raw
 * LLM output before sending it to the browser or OpenUI Autofix.
 */
export function sanitizeOpenUiModelOutput(raw: string): string {
  if (!raw || !HAS_OPENUI_MARKER_RE.test(raw)) return raw
  return raw
    .replace(/\r\n/g, '\n')
    .split('\n')
    .filter((line) => !OPENUI_MARKER_LINE_RE.test(line.trim()))
    .map((line) => line.replace(OPENUI_MARKER_ANYWHERE_RE, ''))
    .join('\n')
    .trim()
}

/**
 * Canonical external HTTP(S) URL validator shared across OpenUI email schemas,
 * HTML compilation, preview links, and API contracts. Rejects non-HTTP(S)
 * schemes (`javascript:`, `data:`, `file:`), embedded credentials, and control
 * characters / newlines.
 */
export function safeExternalHttpUrl(
  raw: unknown,
  options: { requireHttps?: boolean } = {}
): string | null {
  if (typeof raw !== 'string') return null
  if (/[\r\n\t\0]/.test(raw)) return null
  const trimmed = raw.trim()
  if (!trimmed || trimmed.length > 2_048) return null
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return null
  }
  if (parsed.username || parsed.password) return null
  const allowedProtocol = options.requireHttps
    ? parsed.protocol === 'https:'
    : parsed.protocol === 'https:' || parsed.protocol === 'http:'
  if (!allowedProtocol || !parsed.hostname) return null
  return parsed.toString()
}
