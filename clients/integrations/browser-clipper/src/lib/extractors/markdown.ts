import type { ClipDocument, ClipPost } from '../types'
import { platformLabel } from './platform'

const MAX_SWIPE_CONTENT_LENGTH = 5_000

function yamlEscape(value: string): string {
  const cleaned = value.replace(/\r?\n/g, ' ').trim()
  if (/[:#[\]{}&*!|>'"%@`,-]|^\s|\s$/.test(cleaned) || cleaned === '') {
    return JSON.stringify(cleaned)
  }
  return cleaned
}

function renderPost(post: ClipPost): string {
  const sections: string[] = []
  if (post.text.trim()) {
    sections.push(post.text.trim())
  }
  if (post.quotedText?.trim()) {
    const header = post.quotedAuthor ? `**Quoted ${post.quotedAuthor}:**\n` : ''
    const quotedLines = `${header}${post.quotedText.trim()}`
      .split('\n')
      .map((line) => `> ${line}`)
      .join('\n')
    sections.push(quotedLines)
  }
  if (post.imageUrls.length > 0) {
    sections.push(
      post.imageUrls.map((url, idx) => `![Attachment ${idx + 1}](${url})`).join('\n')
    )
  }
  return sections.join('\n\n')
}

export function renderClipMarkdown(
  doc: ClipDocument,
  options: { includeFrontmatter?: boolean; bodyOverride?: string } = {}
): string {
  const includeFrontmatter = options.includeFrontmatter ?? true
  const bodyParts: string[] = []

  if (includeFrontmatter) {
    const fmLines = [
      '---',
      `title: ${yamlEscape(doc.title)}`,
      `source: ${yamlEscape(doc.sourceUrl)}`,
      `platform: ${yamlEscape(doc.platform)}`,
    ]
    if (doc.authorHandle) fmLines.push(`author_handle: ${yamlEscape(doc.authorHandle)}`)
    if (doc.authorName) fmLines.push(`author_name: ${yamlEscape(doc.authorName)}`)
    fmLines.push(`captured_at: ${yamlEscape(doc.capturedAt)}`)
    if (doc.tags.length > 0) {
      fmLines.push(`tags: [${doc.tags.map((tag) => yamlEscape(tag)).join(', ')}]`)
    }
    fmLines.push('---')
    bodyParts.push(fmLines.join('\n'))
  }

  const heading = `# ${doc.title}`
  const bylineParts = [doc.authorName, doc.authorHandle, platformLabel(doc.platform)].filter(
    Boolean
  )
  const metaLine = `${bylineParts.join(' · ')} — [Source](${doc.sourceUrl})`

  const override = options.bodyOverride?.trim()
  const postsMarkdown =
    override ||
    doc.selection?.trim() ||
    doc.posts
      .map((post) => renderPost(post))
      .filter(Boolean)
      .join('\n\n---\n\n')

  bodyParts.push(`${heading}\n\n${metaLine}\n\n${postsMarkdown}`.trim())
  return `${bodyParts.join('\n\n')}\n`
}

export function buildSafeFilename(doc: ClipDocument): string {
  const date = doc.capturedAt.slice(0, 10) || new Date().toISOString().slice(0, 10)
  const slugSource = (doc.authorHandle ? `${doc.authorHandle}-${doc.title}` : doc.title)
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 64)
  return `${date}-${slugSource || 'shots-clip'}.md`
}

export function buildObsidianUri(
  doc: ClipDocument,
  options: {
    vault?: string
    folder?: string
    includeFrontmatter?: boolean
    bodyOverride?: string
  } = {}
): { uri: string; truncated: boolean } {
  const filename = buildSafeFilename(doc).replace(/\.md$/, '')
  const folder = (options.folder ?? '').replace(/^\/+|\/+$/g, '')
  const filePath = folder ? `${folder}/${filename}` : filename

  const fullMarkdown = renderClipMarkdown(doc, {
    includeFrontmatter: options.includeFrontmatter ?? true,
    bodyOverride: options.bodyOverride,
  })

  // Keep URI safely below OS/browser URL limits (~24k encoded chars).
  const maxBody = 12_000
  const truncated = fullMarkdown.length > maxBody
  const content = truncated
    ? `${fullMarkdown.slice(0, maxBody)}\n\n<!-- Truncated for obsidian:// URI limit. Download .md for full clip. -->\n`
    : fullMarkdown

  const params = new URLSearchParams()
  if (options.vault?.trim()) params.set('vault', options.vault.trim())
  params.set('file', filePath)
  params.set('content', content)

  return {
    uri: `obsidian://new?${params.toString()}`,
    truncated,
  }
}

export function buildSwipeContent(doc: ClipDocument, overrideText?: string): string {
  const raw =
    overrideText?.trim() ||
    (doc.selection
      ? doc.selection
      : doc.posts
          .map((post) => renderPost(post))
          .filter(Boolean)
          .join('\n\n---\n\n')) ||
    doc.excerpt ||
    doc.title

  return raw.trim().slice(0, MAX_SWIPE_CONTENT_LENGTH)
}
