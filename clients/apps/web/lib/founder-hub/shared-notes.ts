import { z } from 'zod'

const MAX_RESPONSE_BYTES = 2 * 1024 * 1024 + 16 * 1024
const MAX_BODY_DEPTH = 64
const MAX_BODY_NODES = 5000
const FETCH_TIMEOUT_MS = 5000

/** Validated UUID identifier for `/share/[shareId]`, `/share/link/[shareId]`, `/share/invite/[invitationId]`, and `/t/[linkId]`. */
export const shareIdSchema = z.string().uuid()

/** Validated public share slug (`s_<32 hex chars>`) for `/share/public/[publicSlug]`. */
export const publicShareSlugSchema = z.string().regex(/^s_[0-9a-f]{32}$/)

const sharedNotePreviewSchema = z.object({
  share_id: z.string().uuid().optional(),
  shareId: z.string().uuid().optional(),
  title: z.string(),
  summary: z.string().optional().default(''),
  participants: z.array(z.string()).optional().default([]),
  meeting_at: z.string().optional(),
  meetingAt: z.string().optional(),
})

const sharedNoteDocumentSchema = z.object({
  type: z.literal('doc'),
  content: z.array(z.unknown()).optional(),
})

const sharedNoteSnapshotSchema = z.object({
  share_id: z.string().uuid().optional(),
  shareId: z.string().uuid().optional(),
  title: z.string(),
  body: sharedNoteDocumentSchema.optional(),
  published_at: z.string().optional(),
  publishedAt: z.string().optional(),
})

const stableSharedNoteResponseSchema = z.union([
  z.object({
    access_scope: z.enum(['link', 'public']).optional(),
    accessScope: z.enum(['link', 'public']).optional(),
    snapshot: sharedNoteSnapshotSchema,
  }),
  sharedNoteSnapshotSchema,
])

/** Structured text block safely extracted from a TipTap/ProseMirror shared note document. */
export type SharedNoteContentBlock =
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'paragraph'; text: string }
  | { kind: 'listItem'; text: string }
  | { kind: 'blockquote'; text: string }
  | { kind: 'codeBlock'; text: string }

/** Resolved public/stable shared-note content rendered alongside the desktop deep link. */
export type ResolvedSharedNote = {
  shareId?: string
  title: string
  publishedAt?: string
  summary?: string
  participants?: string[]
  blocks: SharedNoteContentBlock[]
}

type RawNode = {
  type?: unknown
  text?: unknown
  attrs?: Record<string, unknown>
  content?: unknown[]
}

function collectInlineText(node: unknown, depth: number, budget: { count: number }): string {
  if (depth > MAX_BODY_DEPTH || budget.count >= MAX_BODY_NODES || !node || typeof node !== 'object') {
    return ''
  }
  budget.count += 1
  const raw = node as RawNode
  if (typeof raw.text === 'string') {
    return raw.text
  }
  if (raw.type === 'hardBreak') {
    return '\n'
  }
  if (!Array.isArray(raw.content)) {
    return ''
  }
  return raw.content.map((child) => collectInlineText(child, depth + 1, budget)).join('')
}

/**
 * Safely extract displayable text blocks from a TipTap/ProseMirror JSON document
 * with bounded recursion depth and node count (no raw HTML rendering).
 */
export function extractSharedNoteBlocks(doc: unknown): SharedNoteContentBlock[] {
  const parsed = sharedNoteDocumentSchema.safeParse(doc)
  if (!parsed.success || !parsed.data.content) {
    return []
  }

  const blocks: SharedNoteContentBlock[] = []
  const budget = { count: 0 }

  const visit = (nodes: unknown[], depth: number): void => {
    if (depth > MAX_BODY_DEPTH || budget.count >= MAX_BODY_NODES) return
    for (const item of nodes) {
      if (budget.count >= MAX_BODY_NODES) return
      if (!item || typeof item !== 'object') continue
      budget.count += 1
      const node = item as RawNode
      const nodeType = typeof node.type === 'string' ? node.type : ''

      if (nodeType === 'heading') {
        const text = collectInlineText(node, depth + 1, budget).trim()
        if (text) {
          const rawLevel = typeof node.attrs?.level === 'number' ? node.attrs.level : 2
          const level = Math.min(Math.max(Math.round(rawLevel), 1), 4)
          blocks.push({ kind: 'heading', level, text })
        }
      } else if (nodeType === 'paragraph') {
        const text = collectInlineText(node, depth + 1, budget).trim()
        if (text) {
          blocks.push({ kind: 'paragraph', text })
        }
      } else if (nodeType === 'codeBlock') {
        const text = collectInlineText(node, depth + 1, budget).trimEnd()
        if (text) {
          blocks.push({ kind: 'codeBlock', text })
        }
      } else if (nodeType === 'blockquote') {
        const text = collectInlineText(node, depth + 1, budget).trim()
        if (text) {
          blocks.push({ kind: 'blockquote', text })
        }
      } else if (nodeType === 'listItem' || nodeType === 'taskItem') {
        const text = collectInlineText(node, depth + 1, budget).trim()
        if (text) {
          blocks.push({ kind: 'listItem', text })
        }
      } else if (Array.isArray(node.content)) {
        visit(node.content, depth + 1)
      }
    }
  }

  visit(parsed.data.content, 0)
  return blocks
}

function resolveHubApiBaseUrl(): string | null {
  const raw =
    process.env.FOUNDER_HUB_API_URL?.trim() ||
    process.env.HUB_INTERNAL_URL?.trim() ||
    process.env.NEXT_PUBLIC_FOUNDER_HUB_API_URL?.trim()
  if (!raw) return null
  try {
    const url = new URL(raw)
    if (
      (url.protocol !== 'https:' && url.protocol !== 'http:') ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    ) {
      return null
    }
    const normalizedPath = url.pathname.endsWith('/') ? url.pathname : `${url.pathname}/`
    return `${url.origin}${normalizedPath}`
  } catch {
    return null
  }
}

type HubFetchResult =
  | { status: 'ready'; value: unknown }
  | { status: 'not_found' }
  | { status: 'error' }

async function readBoundedText(response: Response, maxBytes: number): Promise<string | null> {
  const contentLength = Number(response.headers.get('content-length'))
  if (Number.isFinite(contentLength) && contentLength > maxBytes) {
    void response.body?.cancel().catch(() => undefined)
    return null
  }

  if (!response.body) {
    const text = await response.text()
    return new TextEncoder().encode(text).byteLength <= maxBytes ? text : null
  }

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let receivedBytes = 0
  let decoded = ''

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      if (!value) continue
      receivedBytes += value.byteLength
      if (receivedBytes > maxBytes) {
        await reader.cancel().catch(() => undefined)
        return null
      }
      decoded += decoder.decode(value, { stream: true })
    }
    decoded += decoder.decode()
    return decoded
  } catch {
    await reader.cancel().catch(() => undefined)
    return null
  } finally {
    reader.releaseLock()
  }
}

async function fetchHubJson(path: string, signal: AbortSignal): Promise<HubFetchResult> {
  const baseUrl = resolveHubApiBaseUrl()
  if (!baseUrl) return { status: 'error' }

  try {
    const response = await fetch(new URL(path.replace(/^\//, ''), baseUrl), {
      method: 'GET',
      cache: 'no-store',
      credentials: 'omit',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      signal,
      headers: { Accept: 'application/json' },
    })

    if (response.status === 404 || response.status === 403) {
      void response.body?.cancel().catch(() => undefined)
      return { status: 'not_found' }
    }
    if (!response.ok) {
      void response.body?.cancel().catch(() => undefined)
      return { status: 'error' }
    }

    const text = await readBoundedText(response, MAX_RESPONSE_BYTES)
    if (text === null) {
      return { status: 'error' }
    }
    return { status: 'ready', value: JSON.parse(text) as unknown }
  } catch {
    return { status: 'error' }
  }
}

/**
 * Fetch a publicly readable or stable shared-note snapshot/preview from the
 * configured Founder Hub API. Returns `null` when private, unavailable, or unconfigured.
 */
export async function fetchFounderHubSharedNote(params: {
  kind: 'link' | 'public' | 'share'
  identifier: string
}): Promise<ResolvedSharedNote | null> {
  const { kind, identifier } = params
  const signal = AbortSignal.timeout(FETCH_TIMEOUT_MS)

  if (kind === 'public') {
    const parsedSlug = publicShareSlugSchema.safeParse(identifier)
    if (!parsedSlug.success) return null
    const result = await fetchHubJson(
      `/shared-notes/public/${encodeURIComponent(parsedSlug.data)}`,
      signal
    )
    if (result.status !== 'ready') return null
    const parsed = stableSharedNoteResponseSchema.safeParse(result.value)
    if (!parsed.success) return null
    const snapshot = 'snapshot' in parsed.data ? parsed.data.snapshot : parsed.data
    return {
      shareId: snapshot.shareId ?? snapshot.share_id,
      title: snapshot.title.trim() || 'Shared meeting note',
      publishedAt: snapshot.publishedAt ?? snapshot.published_at,
      blocks: extractSharedNoteBlocks(snapshot.body),
    }
  }

  if (kind === 'share') {
    const parsedId = shareIdSchema.safeParse(identifier)
    if (!parsedId.success) return null
    const result = await fetchHubJson(
      `/shared-notes/share/${encodeURIComponent(parsedId.data)}`,
      signal
    )
    if (result.status === 'ready') {
      const parsed = stableSharedNoteResponseSchema.safeParse(result.value)
      if (parsed.success) {
        const snapshot = 'snapshot' in parsed.data ? parsed.data.snapshot : parsed.data
        return {
          shareId: snapshot.shareId ?? snapshot.share_id ?? parsedId.data,
          title: snapshot.title.trim() || 'Shared meeting note',
          publishedAt: snapshot.publishedAt ?? snapshot.published_at,
          blocks: extractSharedNoteBlocks(snapshot.body),
        }
      }
    }
    // Only fall back to /preview when the full snapshot returned 404/403 (e.g., private/account share).
    // Skip when upstream timed out, returned 5xx, or is unreachable to keep SSR bounded to one timeout.
    if (result.status !== 'not_found') return null
    const previewResult = await fetchHubJson(
      `/shared-notes/share/${encodeURIComponent(parsedId.data)}/preview`,
      signal
    )
    if (previewResult.status !== 'ready') return null
    const preview = sharedNotePreviewSchema.safeParse(previewResult.value)
    if (!preview.success) return null
    return {
      shareId: preview.data.shareId ?? preview.data.share_id ?? parsedId.data,
      title: preview.data.title.trim() || 'Shared meeting note',
      publishedAt: preview.data.meetingAt ?? preview.data.meeting_at,
      summary: preview.data.summary.trim() || undefined,
      participants: preview.data.participants.length > 0 ? preview.data.participants : undefined,
      blocks: [],
    }
  }

  const parsedLinkId = shareIdSchema.safeParse(identifier)
  if (!parsedLinkId.success) return null
  const result = await fetchHubJson(
    `/shared-notes/links/${encodeURIComponent(parsedLinkId.data)}/preview`,
    signal
  )
  if (result.status !== 'ready') return null
  const preview = sharedNotePreviewSchema.safeParse(result.value)
  if (!preview.success) return null
  return {
    shareId: preview.data.shareId ?? preview.data.share_id,
    title: preview.data.title.trim() || 'Shared meeting note',
    publishedAt: preview.data.meetingAt ?? preview.data.meeting_at,
    summary: preview.data.summary.trim() || undefined,
    participants: preview.data.participants.length > 0 ? preview.data.participants : undefined,
    blocks: [],
  }
}
