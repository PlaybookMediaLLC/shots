// The id rule's own module: the full draft contract pulls the backend SDK and
// the OpenAPI helpers, and this runs in the editor's bundle.
import { z } from 'zod'
import { contentDraftIdSchema } from '@/lib/api/contracts/content-draft-list'

/**
 * The screenshot editor's round trip. Every surface that sends work into the
 * editor (a draft's attachment, a campaign visual, a library asset) builds
 * its link here, and the export controls read the way back from the same
 * keys. Keeping both halves in one place is what lets an export return to
 * the thing it was opened from instead of becoming a loose asset.
 */

/** The editor's canonical route; `/` still redirects to it with its query. */
export const EDITOR_PATH = '/editor'

/**
 * A File dropped, pasted, uploaded, or captured on Studio Home that waits in
 * memory for the freshly opened `/editor?start=new&handoff=<id>` canvas to pick
 * up. Passing raw `File` objects (instead of base64 data URLs) avoids 33%
 * memory expansion, main-thread JSON hashing stalls, and unbounded cache leaks.
 * A matching nonce ensures abandoned images never leak onto future blank starts.
 */
export type PendingEditorImage = { file: File; id: string; name: string }

let pendingEditorImage: PendingEditorImage | null = null

/** Stage a File for the next matching `/editor?start=new&handoff=<id>` session. */
export function setPendingEditorImage(image: { file: File; name: string } | null): string | null {
  if (!image) {
    pendingEditorImage = null
    return null
  }
  const id =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
  pendingEditorImage = { file: image.file, id, name: image.name }
  return id
}

/**
 * Consume the staged Studio Home image when the URL carries the matching
 * handoff nonce, clearing any stale/mismatched entry immediately.
 */
export function consumePendingEditorImage(handoffId?: string | null): PendingEditorImage | null {
  const staged = pendingEditorImage
  pendingEditorImage = null
  if (!staged) return null
  if (handoffId !== undefined && staged.id !== handoffId) return null
  return staged
}

const NON_WEB_FILE_EXTENSIONS = new Set([
  'png',
  'jpg',
  'jpeg',
  'webp',
  'gif',
  'svg',
  'pdf',
  'mp4',
  'mov',
  'zip',
  'js',
  'ts',
  'tsx',
  'jsx',
  'json',
  'css',
  'md',
])

const IPV4_PATTERN = /^\d{1,3}(?:\.\d{1,3}){3}$/

/** Detect whether user input looks like a public website URL rather than a natural-language prompt. */
export function parseCaptureUrl(raw: string): string | null {
  const value = raw.trim()
  if (!value || /\s/.test(value)) return null
  const hasScheme = /^https?:\/\//i.test(value)
  const candidate = hasScheme
    ? value
    : /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+(?::\d{1,5})?(?:[/?#].*)?$/i.test(
          value
        )
      ? `https://${value}`
      : null
  if (!candidate) return null
  try {
    const parsed = new URL(candidate)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (parsed.username || parsed.password) return null
    const host = parsed.hostname.toLowerCase()
    if (!host.includes('.') || host.endsWith('.localhost') || host.endsWith('.local')) return null
    if (IPV4_PATTERN.test(host)) return null
    const tld = host.split('.').at(-1) ?? ''
    if (!/^(?:[a-z]{2,}|xn--[a-z0-9-]+)$/.test(tld)) return null
    if (
      !hasScheme &&
      NON_WEB_FILE_EXTENSIONS.has(tld) &&
      parsed.pathname === '/' &&
      !parsed.search &&
      !parsed.hash
    ) {
      return null
    }
    return parsed.toString()
  } catch {
    return null
  }
}

/**
 * What the editor should open: a flat image asset, or a saved design. A
 * screenshot handed over from a release or campaign names the workspace's
 * active brand kit, which the editor applies when the image opens.
 */
export type EditorSource = { assetId: string; brandKitId?: string } | { designId: string }

/** Where an export made in the editor belongs when the editor is left. */
export type EditorReturn = {
  /** The draft whose attachment is being framed; the export replaces it. */
  draftId?: string
  /** The campaign whose visual is being edited; its copy seeds the post. */
  campaignId?: string
  /** The release whose screenshot is being edited; its summary seeds the post. */
  releaseId?: string
}

const id = (value: string | null): string | undefined =>
  value && contentDraftIdSchema.safeParse(value).success ? value : undefined

// Releases are named by UUID, checked as the draft contract checks them.
const uuid = (value: string | null): string | undefined =>
  value && z.uuid().safeParse(value).success ? value : undefined

/**
 * The return target carried in an editor URL. Unrecognized or malformed ids
 * are dropped rather than trusted: the value reaches a route and an API call.
 */
export function readEditorReturn(search: string): EditorReturn {
  const params = new URLSearchParams(search)
  const draftId = id(params.get('fromDraft'))
  const campaignId = id(params.get('fromCampaign'))
  const releaseId = uuid(params.get('fromRelease'))
  return {
    ...(draftId ? { draftId } : {}),
    ...(campaignId ? { campaignId } : {}),
    ...(releaseId ? { releaseId } : {}),
  }
}

/** The brand kit a handed-over screenshot opens with, if any. */
export function readEditorBrandKit(search: string): string | undefined {
  return id(new URLSearchParams(search).get('kit'))
}

/** Open the editor on a source, remembering where its export belongs. */
export function editorHref(source: EditorSource, from: EditorReturn = {}): string {
  const query = new URLSearchParams(
    'assetId' in source ? { asset: source.assetId } : { design: source.designId }
  )
  if ('assetId' in source && source.brandKitId) query.set('kit', source.brandKitId)
  if (from.draftId) query.set('fromDraft', from.draftId)
  if (from.campaignId) query.set('fromCampaign', from.campaignId)
  if (from.releaseId) query.set('fromRelease', from.releaseId)
  return `${EDITOR_PATH}?${query}`
}

/**
 * The draft, opened with a freshly exported asset waiting to be attached. The
 * composer attaches it only when the person says so. A known media type
 * travels with it so the composer can check each destination's formats at
 * once; the backend validates the asset and its type again when the draft is
 * scheduled.
 */
export function draftAttachHref(draftId: string, assetId: string, mediaType?: string): string {
  const query = new URLSearchParams({ attach: assetId })
  if (mediaType) query.set('attachType', mediaType)
  return `/publish/${encodeURIComponent(draftId)}?${query}`
}
