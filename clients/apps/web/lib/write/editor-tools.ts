import { z } from 'zod'
import { youtubeOptionsSchema } from 'screenshot-studio-backend-sdk'
import { platformCaptionLength, serializeDraft } from '@/lib/content-drafts/serialize'
import type { DraftChannel, PlateBody } from './document'

const networks = ['linkedin', 'youtube', 'x', 'instagram', 'tiktok'] as const
export type ToolPlatform = (typeof networks)[number] | 'all'
type Kind =
  | 'rate'
  | 'value'
  | 'profile'
  | 'title'
  | 'caption'
  | 'format'
  | 'spacing'
  | 'tags'
  | 'thread'
  | 'preview'
  | 'opening'
export type EditorTool = {
  id: string
  name: string
  platform: ToolPlatform
  kind: Kind
  hint: string
  count?: number
  limit?: number
  instruction?: string
}
const profile = (
  platform: ToolPlatform,
  name: string,
  count: number,
  limit: number,
  hint: string
): EditorTool => ({
  id: platform + '-' + name.toLowerCase().split(' ')[0],
  name,
  platform,
  kind: 'profile',
  count,
  limit,
  hint,
  instruction: `Write distinct first-person ${platform} ${name} options. Use the supplied role, audience, goals and evidence.${name === 'Username' ? ' Return only valid usernames, no @ prefix. Use letters, digits, periods and underscores.' : ''}`,
})
function tags(platform: ToolPlatform): EditorTool {
  return {
    id: platform + '-hashtags',
    platform,
    name: 'Hashtags',
    kind: 'tags',
    hint: 'Topic, niche or audience',
    count: 12,
    limit: 80,
    instruction:
      'Suggest four relevant hashtags followed by eight alternatives, one hashtag per item. Do not repeat existing hashtags.',
  }
}
export const editorTools: EditorTool[] = [
  {
    id: 'hook',
    name: 'Opening lines',
    platform: 'all',
    kind: 'opening',
    count: 10,
    hint: 'Audience, tone or angle',
    instruction:
      'Write ten different opening lines for the post. Return only each new first line. Vary the approach. Keep all facts accurate.',
  },
  {
    id: 'write',
    name: 'Post writer',
    platform: 'linkedin',
    kind: 'caption',
    count: 3,
    hint: 'Topic, objective, voice and supporting details',
    instruction:
      'Write three distinct complete LinkedIn posts with a strong lead, useful detail and a clear next action.',
  },
  tags('linkedin'),
  {
    id: 'format',
    name: 'Text formatting',
    platform: 'linkedin',
    kind: 'format',
    hint: 'Style the selection or first paragraph',
  },
  {
    id: 'preview',
    name: 'Feed preview',
    platform: 'linkedin',
    kind: 'preview',
    hint: 'Check the fold and line breaks',
  },
  profile('linkedin', 'About section', 3, 2600, 'Role, proof, audience, goal and voice'),
  profile('linkedin', 'Headline', 8, 220, 'Role, keywords, audience and proof'),
  {
    id: 'title',
    name: 'Video title',
    platform: 'youtube',
    kind: 'title',
    count: 8,
    limit: 100,
    hint: 'Topic, audience or search term',
    instruction: 'Write eight accurate video titles using the target search term naturally.',
  },
  {
    id: 'description',
    name: 'Video description',
    platform: 'youtube',
    kind: 'caption',
    count: 1,
    hint: 'Title, search term, links and call to action',
    instruction:
      'Write a YouTube description. Lead with a concise summary. Include supplied links and calls to action exactly. Include chapters only from actual timestamped cues. Never invent timestamps.',
  },
  profile('x', 'Bio', 8, 160, 'Role, subjects and voice'),
  {
    id: 'thread',
    name: 'Count & split',
    platform: 'x',
    kind: 'thread',
    hint: 'Weighted characters, links and thread boundaries',
  },
  profile('instagram', 'Bio', 8, 150, 'Account type, role, next action and tone'),
  {
    id: 'spacing',
    name: 'Line breaks',
    platform: 'instagram',
    kind: 'spacing',
    hint: 'Clean spacing and preserve blank lines',
  },
  {
    id: 'caption',
    name: 'Video caption',
    platform: 'tiktok',
    kind: 'caption',
    count: 8,
    hint: 'Clip, audience and tone',
    instruction: 'Write eight distinct TikTok captions with relevant hashtags.',
  },
  tags('tiktok'),
  profile('tiktok', 'Username', 20, 24, 'Account theme, optional name and style'),
  {
    id: 'value',
    name: 'Earned media value',
    platform: 'all',
    kind: 'value',
    hint: 'Estimate equivalent paid media spend',
  },
  ...[...networks, 'all' as const].map((platform): EditorTool => ({
    id: platform + '-rate',
    name: 'Engagement rate',
    platform,
    kind: 'rate',
    hint: 'Compare interactions with audience size',
  })),
]
export const rateFields: Record<ToolPlatform, [string[], string[]]> = {
  linkedin: [
    ['Reactions', 'Comments', 'Reposts', 'Clicks', 'Follows'],
    ['Impressions', 'Followers'],
  ],
  youtube: [['Likes', 'Comments', 'Shares'], ['Views']],
  x: [
    ['Likes', 'Replies', 'Reposts including quotes', 'Bookmarks'],
    ['Impressions', 'Followers'],
  ],
  instagram: [
    ['Likes', 'Comments', 'Saves', 'Shares'],
    ['Followers', 'Reach'],
  ],
  tiktok: [
    ['Likes', 'Comments', 'Shares', 'Saves'],
    ['Views', 'Followers'],
  ],
  all: [
    ['Reactions', 'Comments', 'Shares', 'Saves'],
    ['Followers', 'Reach', 'Impressions'],
  ],
}

export function calculateMetric(tool: EditorTool, values: Record<string, string>, base: string) {
  const read = (field: string, optional = false) => {
    const raw = values[field]?.trim()
    if (!raw) return optional ? 0 : NaN
    const n = Number(raw)
    return n >= 0 && Number.isFinite(n) && (field === 'CPM' || Number.isSafeInteger(n)) ? n : NaN
  }
  if (tool.kind === 'value') {
    const amount = (read('Impressions') / 1000) * read('CPM')
    const posts = values.Posts ? read('Posts') : 1
    if (!Number.isFinite(amount) || !(posts > 0)) return null
    return { total: amount, perPost: values.Posts ? amount / posts : undefined }
  }
  const fields = rateFields[tool.platform][0]
  const n = fields.reduce((sum, key) => sum + read(key, true), 0)
  const d = read(base)
  return fields.some((k) => values[k]) && Number.isSafeInteger(n) && d > 0
    ? { total: (n / d) * 100, interactions: n }
    : null
}

export function validateChoices(
  tool: EditorTool,
  channel: DraftChannel,
  limit: number,
  raw: unknown
) {
  const result = z
    .object({
      proposedDraft: z.array(z.string().trim().min(1)).max(25).optional(),
      reply: z.string(),
    })
    .parse(raw)
  const lines = result.proposedDraft ?? []
  const choices = tool.kind === 'tags' ? (lines.join(' ').match(/#[\p{L}\p{N}_]+/gu) ?? []) : lines
  const unique = new Set(choices.map((s) => s.toLowerCase()))
  if (!choices.length || unique.size !== tool.count || choices.length !== tool.count)
    throw new Error(
      'The assistant returned incomplete or duplicate suggestions. Try again with a more specific brief.'
    )
  for (const choice of choices) {
    if (
      (tool.kind === 'title' &&
        (choice.length < 2 ||
          choice.length > 100 ||
          !youtubeOptionsSchema.shape.title.safeParse(choice).success)) ||
      (tool.id === 'tiktok-username' && !/^[a-z0-9._]*[a-z0-9_]$/i.test(choice)) ||
      (['opening', 'title'].includes(tool.kind) && /[\r\n]/.test(choice)) ||
      (tool.limit
        ? Array.from(choice).length > tool.limit
        : platformCaptionLength(channel, choice) > limit)
    )
      throw new Error(
        'One suggestion exceeds the field limit or has invalid formatting. Try a shorter brief.'
      )
  }
  return choices
}

export function localTags(text: string, used: readonly string[]) {
  const known = new Set(
    (text.match(/#[\p{L}\p{N}_]+/gu) ?? []).map((tag) => tag.slice(1).toLowerCase())
  )
  const words = text.replace(/https?:\/\/\S+/g, '').match(/[\p{L}][\p{L}\p{N}]{4,32}/gu) ?? []
  return [...used, ...words]
    .filter((word) => {
      const key = word.toLowerCase()
      if (
        known.has(key) ||
        /^(about|there|where|which|their|would|could|should|these|those|today|every|never|other|after|before|because|through|really|without|using)$/.test(
          key
        )
      )
        return false
      known.add(key)
      return true
    })
    .slice(0, 50)
}

export const styles = [
  'Bold',
  'Italic',
  'Bold italic',
  'Underline',
  'Strike',
  'Bullets',
  'Numbers',
  'Checklist',
  'Arrow',
  'Plain',
] as const
export function styledText(text: string, style: (typeof styles)[number]) {
  const starts = [0x1d400, 0x1d434, 0x1d468]
  const clean = Array.from(text.replace(/[\u0332\u0336]/g, ''))
    .map((c) => {
      const point = c.codePointAt(0)!
      if (c === 'ℎ') return 'h'
      for (const start of starts) {
        const n = point - start
        if (n >= 0 && n < 52) return String.fromCharCode((n < 26 ? 65 : 71) + n)
      }
      return c
    })
    .join('')
  if (style === 'Plain') return clean.replace(/^(?:• |☐ |→ |\d+\. )/gm, '')
  const start = starts[styles.indexOf(style)]
  if (start)
    return clean.replace(/[a-z]/gi, (c) =>
      c === 'h' && style === 'Italic'
        ? 'ℎ'
        : String.fromCodePoint(start + c.charCodeAt(0) - (c < 'a' ? 65 : 71))
    )
  if (style === 'Strike' || style === 'Underline')
    return clean.replace(/[\p{L}\p{N}]/gu, (c) => c + (style === 'Strike' ? '\u0336' : '\u0332'))
  return clean
    .split('\n')
    .map((s, i) =>
      s
        ? (style === 'Numbers'
            ? `${i + 1}. `
            : style === 'Bullets'
              ? '• '
              : style === 'Checklist'
                ? '☐ '
                : '→ ') + s
        : s
    )
    .join('\n')
}

export function cleanSpacing(text: string) {
  if (!text.replace(/[\s\u2800\u200b]/g, '')) return ''
  return text
    .replace(/\r\n?/g, '\n')
    .replace(/(?<![\t \u2800\u200b])[\t \u2800\u200b]+$/gm, '')
    .trim()
    .replace(/^$/gm, '\u2800')
}

type TextRange = { path: number[]; start: number; end: number; original: string }
const textBlocks = ['p', 'h1', 'h2', 'h3', 'blockquote']
export function textRange(body: PlateBody, path: number[], start: number, end: number): TextRange {
  const block = body[path[0]]
  const text =
    path.length === 2 && textBlocks.includes(String(block?.type))
      ? (block.children as PlateBody)?.[path[1]]?.text
      : undefined
  if (typeof text !== 'string' || start < 0 || end < start || end > text.length)
    throw new Error('Choose text within one paragraph.')
  return { path, start, end, original: text.slice(start, end) }
}
export function openingRange(body: PlateBody) {
  for (const [i, node] of body.entries()) {
    if ((node.type === 'post_break' && i === 0) || node.type === 'img' || node.type === 'video')
      continue
    if (!textBlocks.includes(String(node.type))) return null
    const leaves = node.children as PlateBody
    if (leaves.length !== 1 || typeof leaves[0].text !== 'string') return null
    const first = leaves[0].text.split('\n')[0]
    if (first.trim()) return textRange(body, [i, 0], 0, first.length)
    if (leaves[0].text.trim()) return null
  }
  return null
}
export function replaceRange(body: PlateBody, range: TextRange, text: string) {
  const [i, j] = range.path
  const children = [...(body[i].children as PlateBody)]
  const leaf = children[j]
  if (typeof leaf?.text !== 'string' || leaf.text.slice(range.start, range.end) !== range.original)
    throw new Error('The selection changed. Select it again.')
  children[j] = {
    ...leaf,
    text: leaf.text.slice(0, range.start) + text + leaf.text.slice(range.end),
  }
  const next = body.slice()
  next[i] = { ...body[i], children }
  return next
}

// Non-threaded channels combine groups for publication. Edit only the source group.
function firstPostEnd(body: PlateBody) {
  const end = body.findIndex((n, i) => i > 0 && n.type === 'post_break')
  return end < 0 ? body.length : end
}
export function firstCaption(body: PlateBody, channel: DraftChannel) {
  return serializeDraft(body.slice(0, firstPostEnd(body)), channel).posts[0]?.caption ?? ''
}

/** Replace plain paragraphs in the first post only. Preserve media, settings and other parts. */
export function replaceCaption(body: PlateBody, text: string) {
  const end = firstPostEnd(body)
  const first = body.slice(0, end)
  const start = first[0]?.type === 'post_break' ? 1 : 0
  for (const n of first.slice(start)) {
    if (['img', 'video'].includes(String(n.type))) continue
    if (
      n.type !== 'p' ||
      (n.children as PlateBody).some(
        (l) => typeof l.text !== 'string' || Object.keys(l).some((k) => k !== 'text' && k !== 'id')
      )
    )
      throw new Error(
        'This post has rich content. Copy the suggestion or edit a selection to preserve it.'
      )
  }
  return [
    ...first.slice(0, start),
    ...text.split(/\n\n/).map((t) => ({ type: 'p', children: [{ text: t }] })),
    ...first.slice(start).filter((n) => n.type !== 'p'),
    ...body.slice(end),
  ]
}

export function moveBoundary(body: PlateBody, index: number, direction: -1 | 1) {
  const next = structuredClone(body)
  const cut = next.flatMap((n, i) => (n.type === 'post_break' ? [i] : []))[index + 1]
  const left = next[cut - 1],
    right = next[cut + 1]
  if (left?.type !== 'p' || right?.type !== 'p') return null
  // Adjacent paragraphs and hard word splits have no transferable word boundary.
  const last = (left.children as PlateBody).at(-1)?.text
  const first = (right.children as PlateBody)[0]?.text
  if (
    typeof last !== 'string' ||
    typeof first !== 'string' ||
    (!/\s$/u.test(last) && !/^\s/u.test(first))
  )
    return null
  const source = direction === 1 ? right : left,
    target = direction === 1 ? left : right
  const leaves = source.children as PlateBody
  if (!leaves.every((l) => typeof l.text === 'string')) return null
  const joined = leaves.map((l) => l.text).join('')
  const sentences = [...new Intl.Segmenter(undefined, { granularity: 'sentence' }).segment(joined)]
  const words = [...joined.matchAll(/\S+\s*/gu)]
  const units = sentences.length > 1 ? sentences : words
  if (units.length < 2) return null
  const offset = direction === 1 ? units[1].index : units[units.length - 1].index
  if (!offset) return null
  const before: PlateBody = [],
    after: PlateBody = []
  let pos = 0
  for (const leaf of leaves) {
    const s = String(leaf.text),
      n = Math.max(0, Math.min(offset - pos, s.length))
    if (n) before.push({ ...leaf, text: s.slice(0, n) })
    if (n < s.length) after.push({ ...leaf, text: s.slice(n) })
    pos += s.length
  }
  const dest = target.children as PlateBody
  source.children = direction === 1 ? after : before
  target.children = direction === 1 ? [...dest, ...before] : [...after, ...dest]
  return next
}
