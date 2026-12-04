import type { ClipDocument, ClipPost } from '../types'
import { collapseWhitespace, formatContainerBlocks } from './dom-markdown'
import { cleanSourceUrl } from './platform'

function resolveAnchorText(anchor: HTMLAnchorElement): string {
  const href = anchor.getAttribute('href') ?? ''
  const visible = (anchor.textContent ?? '').trim()

  if (href.startsWith('/') && visible) {
    return visible
  }

  // X wraps external links in t.co redirects; prefer the human-readable URL when shown.
  if (/^https?:\/\/t\.co\//i.test(href)) {
    const cleaned = visible.replace(/…$/, '').trim()
    if (/^https?:\/\//i.test(cleaned)) return cleaned
    if (/^[a-z0-9-]+(\.[a-z0-9-]+)+(\/.*)?$/i.test(cleaned)) {
      return `https://${cleaned}`
    }
    return visible ? `[${visible}](${href})` : href
  }

  if (/^https?:\/\//i.test(href) && visible && visible !== href) {
    return `[${visible}](${href})`
  }
  return visible || href
}

function serializeRichText(root: Element): string {
  const parts: string[] = []

  const walk = (node: Node): void => {
    if (node.nodeType === Node.TEXT_NODE) {
      parts.push(node.textContent ?? '')
      return
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return
    const el = node as Element
    const tag = el.tagName.toLowerCase()

    if (tag === 'br') {
      parts.push('\n')
      return
    }
    if (tag === 'img') {
      const alt = el.getAttribute('alt')
      if (alt) parts.push(alt)
      return
    }
    if (tag === 'a') {
      parts.push(resolveAnchorText(el as HTMLAnchorElement))
      return
    }
    for (const child of el.childNodes) {
      walk(child)
    }
    if (tag === 'p' || tag === 'div' || tag === 'li') {
      parts.push('\n')
    }
  }

  walk(root)
  return collapseWhitespace(parts.join(''))
}

function parseUserIdentity(article: Element): { authorName?: string; authorHandle?: string } {
  const userNameEl = article.querySelector('[data-testid="User-Name"]')
  if (!userNameEl) return {}

  const handleMatch = (userNameEl.textContent ?? '').match(/@([A-Za-z0-9_]{1,30})/)
  const authorHandle = handleMatch ? `@${handleMatch[1]}` : undefined

  const spans = [...userNameEl.querySelectorAll('span')]
    .map((span) => (span.textContent ?? '').trim())
    .filter((text) => Boolean(text) && !text.startsWith('@') && text !== '·')
  const authorName = spans[0]

  return { authorName, authorHandle }
}

function findQuoteContainer(article: Element): Element | null {
  const explicit = article.querySelector('[data-testid="quoteTweet"]')
  if (explicit) return explicit
  const candidates = article.querySelectorAll('div[role="link"]')
  for (const candidate of candidates) {
    if (candidate.querySelector('[data-testid="tweetText"]')) {
      return candidate
    }
  }
  return null
}

function extractTweetArticle(article: Element): ClipPost | null {
  const quoteEl = findQuoteContainer(article)
  const textEls = [...article.querySelectorAll('[data-testid="tweetText"]')]
  const mainTextEl = textEls.find((el) => !quoteEl || !quoteEl.contains(el))
  const text = mainTextEl ? serializeRichText(mainTextEl) : ''

  let quotedText: string | undefined
  let quotedAuthor: string | undefined
  if (quoteEl) {
    const qTextEl = quoteEl.querySelector('[data-testid="tweetText"]')
    if (qTextEl) quotedText = serializeRichText(qTextEl)
    const qHandle = (quoteEl.textContent ?? '').match(/@([A-Za-z0-9_]{1,30})/)
    if (qHandle) quotedAuthor = `@${qHandle[1]}`
  }

  const imageUrls = [...article.querySelectorAll('[data-testid="tweetPhoto"] img[src]')]
    .map((img) => img.getAttribute('src') ?? '')
    .filter((src) => /^https?:\/\//i.test(src))

  if (!text && !quotedText && imageUrls.length === 0) return null

  const { authorName, authorHandle } = parseUserIdentity(article)
  return {
    authorName,
    authorHandle,
    text,
    quotedAuthor,
    quotedText,
    imageUrls,
  }
}

function extractLongformArticle(doc: Document): { title?: string; body: string } | null {
  const container =
    doc.querySelector('[data-testid="twitterArticleReadView"]') ??
    doc.querySelector('[data-testid="longformRichTextComponent"]')
  if (!container) return null

  const heading = container.querySelector('h1')?.textContent?.trim()
  const body = formatContainerBlocks(container, serializeRichText)
  return body ? { title: heading, body } : null
}

function statusAuthorFromUrl(sourceUrl: string): string | undefined {
  try {
    const segments = new URL(sourceUrl).pathname.split('/').filter(Boolean)
    const firstSegment = segments[0]
    if (segments.length >= 3 && segments[1] === 'status' && firstSegment) {
      return `@${firstSegment.toLowerCase()}`
    }
    return undefined
  } catch {
    return undefined
  }
}

export function extractXDocument(
  doc: Document,
  rawUrl: string,
  selection = '',
  capturedAt = new Date().toISOString()
): ClipDocument {
  const sourceUrl = cleanSourceUrl(rawUrl) || rawUrl
  const trimmedSelection = selection.trim()
  const longform = extractLongformArticle(doc)
  const expectedHandle = statusAuthorFromUrl(sourceUrl)
  const isStatusPage = Boolean(expectedHandle)
  const articles = doc.querySelectorAll('article[data-testid="tweet"]')

  const posts: ClipPost[] = []

  if (longform) {
    let firstIdentity: ClipPost | null = null
    for (const article of articles) {
      firstIdentity = extractTweetArticle(article)
      if (firstIdentity) break
    }
    posts.push({
      authorName: firstIdentity?.authorName,
      authorHandle: firstIdentity?.authorHandle ?? expectedHandle,
      text: longform.body,
      imageUrls: firstIdentity?.imageUrls ?? [],
    })
  } else if (isStatusPage) {
    // Lazily walk visible self-thread authored by the status owner and break at first reply.
    let primaryHandle = (expectedHandle ?? '').toLowerCase()
    for (const article of articles) {
      const post = extractTweetArticle(article)
      if (!post) continue
      if (!primaryHandle && post.authorHandle) {
        primaryHandle = post.authorHandle.toLowerCase()
      }
      const handle = (post.authorHandle ?? '').toLowerCase()
      if (!primaryHandle || !handle || handle === primaryHandle) {
        posts.push(post)
      } else if (posts.length > 0) {
        break
      }
    }
  } else {
    for (const article of articles) {
      const post = extractTweetArticle(article)
      if (post) {
        posts.push(post)
        break
      }
    }
  }

  if (posts.length === 0 && trimmedSelection) {
    posts.push({ text: trimmedSelection, imageUrls: [] })
  }

  const primary = posts[0]
  const authorHandle = primary?.authorHandle ?? expectedHandle
  const authorName = primary?.authorName
  const firstLine = (trimmedSelection || primary?.text || doc.title || 'X clip')
    .split('\n')
    .map((line) => line.trim())
    .find(Boolean)

  const title = (
    longform?.title ??
    (authorHandle ? `${authorHandle}: ${firstLine ?? 'Post'}` : (firstLine ?? 'X clip'))
  ).slice(0, 140)
  const excerpt = (trimmedSelection || primary?.text || doc.title || '').slice(0, 500)

  const tags = ['clipper', 'x']
  if (posts.length > 1) tags.push('thread')
  if (longform) tags.push('article')

  return {
    platform: 'x',
    title,
    authorName,
    authorHandle,
    sourceUrl,
    capturedAt,
    selection: trimmedSelection || undefined,
    posts,
    excerpt,
    tags,
  }
}
