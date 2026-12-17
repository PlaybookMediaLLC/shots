import { assetContentUrl } from '@/lib/editor/asset-url'
import { importedBody } from './import-text'
import type { SerializedMedia, SerializedPost } from '@/lib/content-drafts/serialize'

export const NOTE_IMAGES = 6

/** Substack receives one Note. Keep the source intact so omissions are reviewable. */
export function nativeNote(posts: Pick<SerializedPost, 'caption' | 'media'>[]) {
  const text = posts
    .map((post) => post.caption.trim())
    .filter(Boolean)
    .join('\n\n')
  const media = posts.flatMap((post) => post.media)
  const video = media.findIndex((item) => item.kind === 'video')
  const selected = video >= 0 ? [video] : media.slice(0, NOTE_IMAGES).map((_, index) => index)
  return { text, media, selected }
}

export function noteSelection(
  media: SerializedMedia[],
  selected: number[],
  seconds: number | null
) {
  const selection = new Set(selected)
  const included = media.filter((_, index) => selection.has(index))
  const omitted = media.filter((_, index) => !selection.has(index))
  const video = included.some((item) => item.kind === 'video')
  let problem: string | null = null
  if (video && included.length > 1) problem = 'Choose one video without images.'
  else if (included.length > NOTE_IMAGES) problem = 'Choose up to six images.'
  else if (included.some((item) => item.processingStatus !== 'ready'))
    problem = 'Wait until the selected files are ready or remove them.'
  else if (video && (!seconds || !Number.isFinite(seconds) || seconds < 0))
    problem = 'Check the video duration before continuing.'
  else if (video && seconds && seconds > 15 * 60) problem = 'Choose a video of 15 minutes or less.'
  return { included, omitted, problem }
}

/** Never infer a Substack identity from a handle used on another network. */
export function noteProfiles(texts: string[]) {
  const profiles = new Set<string>()
  for (const text of texts) {
    for (const match of text.matchAll(
      /(?:^|[\s(<])https:\/\/substack\.com\/@([a-z\d_-]{1,64})(?=$|[/?#\s),>])/gi
    ))
      profiles.add(match[1]!.toLowerCase())
  }
  return [...profiles]
}

export function profileAtCaret(text: string, end: number, known: string[]) {
  const query = text.slice(0, end).match(/(?:^|\s)@([a-z\d_-]{2,64})$/i)?.[1]
  if (!query) return null
  const matches = known.filter((handle) => handle.startsWith(query.toLowerCase())).slice(0, 6)
  return matches.length ? { start: end - query.length - 1, end, matches } : null
}

/** Restacking is completed by the writer on the native Note. Strip tracking parameters. */
export function noteQuote(raw: string) {
  const url = URL.parse(raw.trim())
  if (
    !url ||
    url.origin !== 'https://substack.com' ||
    url.username ||
    url.password ||
    !/^\/@[a-z\d_-]{1,64}\/note\/c-\d+\/?$/i.test(url.pathname)
  )
    return null
  return url.origin + url.pathname.replace(/\/$/, '')
}

/** Persist just the reviewed Note. Do not inherit X tags, audience, polls or scheduling. */
export function noteDraft(text: string, media: SerializedMedia[], quote: string) {
  const url = noteQuote(quote)
  if (quote.trim() && !url) throw new Error('Use a Substack Note link for the restack.')
  const body = importedBody([text])
  for (const { assetId, kind, alt, width, height, mimeType } of media) {
    body.push({
      type: kind === 'video' ? 'video' : 'img',
      assetId,
      alt,
      width,
      height,
      mimeType,
      url: assetContentUrl(assetId),
      children: [{ text: '' }],
    })
  }
  return {
    kind: 'substack' as const,
    plainText: text,
    title: 'Substack Note',
    channelConnectionIds: [],
    assetIds: media.map((item) => item.assetId),
    body,
    target: url ? { kind: 'substack' as const, url } : undefined,
  }
}
