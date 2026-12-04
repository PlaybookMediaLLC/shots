import twitterText from 'twitter-text'

/**
 * Extracts every URL that X will linkify into a t.co entity (both scheme'd URLs
 * and bare domains), matching `helpers.XLinkSpans` on the Go backend 1:1.
 */
export function extractXLinks(text: string): string[] {
  if (!text.includes('.')) return []
  return twitterText
    .extractUrlsWithIndices(text, { extractUrlsWithoutProtocol: true })
    .map((entry) => entry.url)
}

/** How many X-linkified URLs appear in `text`. */
export function countXLinks(text: string): number {
  return extractXLinks(text).length
}

/** Whether `text` contains any URL that X will linkify into a t.co entity. */
export function hasXLinks(text: string): boolean {
  return countXLinks(text) > 0
}

/**
 * Extracts outbound URLs from an X post body so the writer can move them into
 * a first reply or Auto-Plug (improving X reach and preserving X link quota).
 */
export function extractLinksForReply(text: string): {
  cleanedCaption: string
  extractedLinks: string[]
  replyText: string
} | null {
  const links = extractXLinks(text)
  if (links.length === 0) return null
  let cleaned = text
  for (const link of links) {
    cleaned = cleaned.replace(link, '')
  }
  cleaned = cleaned
    .replace(/[ \t]{2,}/g, ' ')
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
  const normalized = links.map((link) => (/^https?:\/\//i.test(link) ? link : `https://${link}`))
  return {
    cleanedCaption: cleaned,
    extractedLinks: normalized,
    replyText: `Link: ${normalized.join('\n')}`,
  }
}
