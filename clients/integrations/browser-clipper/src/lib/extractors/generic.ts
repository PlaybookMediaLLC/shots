import type { ClipDocument, ClipPlatform, ClipPost } from '../types'
import { collapseWhitespace, formatContainerBlocks, MAX_EXTRACTED_CHARS } from './dom-markdown'
import { cleanSourceUrl, detectPlatform } from './platform'
import { extractXDocument } from './x'

function metaContent(doc: Document, selectors: string[]): string | undefined {
  for (const selector of selectors) {
    const value = doc.querySelector(selector)?.getAttribute('content')?.trim()
    if (value) return value
  }
  return undefined
}

function blueskyHandleFromUrl(sourceUrl: string): string | undefined {
  try {
    const match = new URL(sourceUrl).pathname.match(/\/profile\/([^/]+)/)
    return match?.[1] ? `@${match[1]}` : undefined
  } catch {
    return undefined
  }
}

function extractPlatformBody(
  doc: Document,
  platform: ClipPlatform,
  sourceUrl: string,
  hasSelection: boolean
): {
  authorName?: string
  authorHandle?: string
  text: string
  imageUrls: string[]
} {
  if (platform === 'linkedin') {
    const post = doc.querySelector('.feed-shared-update-v2, [data-urn*="urn:li:activity"]')
    const text = hasSelection
      ? ''
      : collapseWhitespace(
          post?.querySelector('.update-components-text, .feed-shared-inline-show-more-text')
            ?.textContent ?? ''
        )
    const authorName =
      collapseWhitespace(
        post?.querySelector(
          '.update-components-actor__name span[aria-hidden="true"], .update-components-actor__title'
        )?.textContent ?? ''
      ) || undefined
    return { authorName, text, imageUrls: [] }
  }

  if (platform === 'bluesky') {
    const postEl = doc.querySelector('[data-testid="postText"]')
    const text = hasSelection ? '' : collapseWhitespace(postEl?.textContent ?? '')
    return { authorHandle: blueskyHandleFromUrl(sourceUrl), text, imageUrls: [] }
  }

  if (platform === 'hackernews') {
    const titleText = collapseWhitespace(
      doc.querySelector('.fatitem .titleline a')?.textContent ?? ''
    )
    const bodyText = collapseWhitespace(doc.querySelector('.fatitem .toptext')?.textContent ?? '')
    const authorHandle =
      collapseWhitespace(doc.querySelector('.fatitem .hnuser')?.textContent ?? '') || undefined
    const text = hasSelection ? '' : [titleText, bodyText].filter(Boolean).join('\n\n')
    return { authorHandle, text, imageUrls: [] }
  }

  if (platform === 'reddit') {
    const title = collapseWhitespace(doc.querySelector('shreddit-post h1, h1')?.textContent ?? '')
    const body = collapseWhitespace(
      doc.querySelector('shreddit-post [slot="text-body"], [data-test-id="post-content"]')
        ?.textContent ?? ''
    )
    const authorAttr = doc.querySelector('shreddit-post')?.getAttribute('author')
    const authorHandle = authorAttr ? `u/${authorAttr}` : undefined
    return {
      authorHandle,
      text: hasSelection ? '' : [title, body].filter(Boolean).join('\n\n'),
      imageUrls: [],
    }
  }

  if (platform === 'github') {
    const bodyEl = doc.querySelector('.markdown-body')
    const text = !hasSelection && bodyEl ? formatContainerBlocks(bodyEl) : ''
    const authorHandle =
      collapseWhitespace(doc.querySelector('a.author')?.textContent ?? '') || undefined
    return {
      authorHandle: authorHandle ? `@${authorHandle.replace(/^@/, '')}` : undefined,
      text,
      imageUrls: [],
    }
  }

  const container = hasSelection ? null : (doc.querySelector('article') ?? doc.querySelector('main'))
  const text = container ? formatContainerBlocks(container) : ''
  const ogImage = metaContent(doc, ['meta[property="og:image"]', 'meta[name="twitter:image"]'])
  const imageUrls = ogImage && /^https?:\/\//i.test(ogImage) ? [ogImage] : []
  return { text, imageUrls }
}

export function extractDocument(
  doc: Document,
  rawUrl: string,
  selection = '',
  capturedAt = new Date().toISOString()
): ClipDocument {
  const platform = detectPlatform(rawUrl)
  if (platform === 'x') {
    return extractXDocument(doc, rawUrl, selection, capturedAt)
  }

  const sourceUrl = cleanSourceUrl(rawUrl) || rawUrl
  const trimmedSelection = selection.trim()
  const extracted = extractPlatformBody(doc, platform, sourceUrl, Boolean(trimmedSelection))

  const title = (
    metaContent(doc, ['meta[property="og:title"]', 'meta[name="twitter:title"]']) ??
    doc.querySelector('h1')?.textContent?.trim() ??
    doc.title?.trim() ??
    sourceUrl
  ).slice(0, 140)

  const authorName =
    extracted.authorName ??
    metaContent(doc, ['meta[name="author"]', 'meta[property="article:author"]'])
  const authorHandle = extracted.authorHandle

  const primaryText =
    trimmedSelection ||
    extracted.text ||
    metaContent(doc, ['meta[name="description"]', 'meta[property="og:description"]']) ||
    title
  const posts: ClipPost[] = [
    {
      authorName,
      authorHandle,
      text: primaryText.slice(0, MAX_EXTRACTED_CHARS),
      imageUrls: extracted.imageUrls,
    },
  ]

  const tags = ['clipper', platform]
  if (trimmedSelection) tags.push('selection')

  return {
    platform,
    title,
    authorName,
    authorHandle,
    sourceUrl,
    capturedAt,
    selection: trimmedSelection || undefined,
    posts,
    excerpt: primaryText.slice(0, 500),
    tags,
  }
}
