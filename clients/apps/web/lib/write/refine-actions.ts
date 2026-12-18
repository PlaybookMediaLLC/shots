import { z } from 'zod'
import { draftChannelSchema } from '@/lib/write/document'

/**
 * AI Refine and the writing assistant (RFC 025), shared by the composer and
 * the routes. Refine works on an explicit scope (a selection, one post, or
 * every post of the version open) and answers one text per text sent; the
 * composer previews it and applies it only when accepted.
 */

/** What Refine can do. `custom` follows the writer's own instruction. */
export const refineActionSchema = z.enum([
  'fix-grammar',
  'improve',
  'punchier',
  'condense',
  'rephrase',
  'mix-it-up',
  'expand',
  'continue',
  'structure',
  'positive',
  'thread-start',
  'emoji',
  'announcement',
  'custom',
  'title',
])

/** One of {@link refineActionSchema}. */
export type RefineAction = z.infer<typeof refineActionSchema>

/** The actions as the Refine menu lists them, in order; `title` is the properties panel's. */
export const REFINE_LABELS: Record<Exclude<RefineAction, 'title'>, string> = {
  'fix-grammar': 'Fix grammar',
  improve: 'Improve writing',
  punchier: 'Make it punchier',
  condense: 'Condense',
  rephrase: 'Rephrase',
  'mix-it-up': 'Mix it up',
  expand: 'Expand and elaborate',
  continue: 'Continue writing',
  structure: 'Improve structure and spacing',
  positive: 'Rewrite in a positive tone',
  'thread-start': 'Rewrite as a thread start',
  emoji: 'Add emoji',
  announcement: 'Rewrite as an announcement',
  custom: 'Follow my instruction',
}

/** What Refine works on. */
export const refineScopeSchema = z.enum(['selection', 'post', 'draft'])

/** One of {@link refineScopeSchema}. */
export type RefineScope = z.infer<typeof refineScopeSchema>

/** Maximum total characters accepted across all posts in one refine or assistant request. */
export const MAX_REFINE_TOTAL_CHARS = 200_000

/** Maximum total characters across conversation messages in one assistant request. */
export const MAX_ASSISTANT_MESSAGES_CHARS = 64_000

/** A Refine request: the texts in scope, for a platform and its limit. */
export const refineInputSchema = z.strictObject({
  action: refineActionSchema,
  channel: draftChannelSchema,
  /** Each text's limit, as the platform counts it for this account. */
  limit: z.number().int().min(1).max(100_000),
  /** The writer's instruction, for `custom`. */
  prompt: z.string().trim().max(1_000).optional(),
  /** The draft, whose set's writing context (RFC 024) guides the writing. */
  draftId: z.string().max(40).optional(),
  scope: refineScopeSchema,
  texts: z
    .array(z.string().max(100_000))
    .min(1)
    .max(25)
    .refine(
      (items) => items.reduce((sum, item) => sum + item.length, 0) <= MAX_REFINE_TOTAL_CHARS,
      { message: `Total draft text must stay within ${MAX_REFINE_TOTAL_CHARS} characters.` }
    ),
})

/** One of {@link refineInputSchema}. */
export type RefineInput = z.infer<typeof refineInputSchema>

/** A turn of the writing assistant's conversation. */
export const assistantMessageSchema = z.strictObject({
  content: z.string().trim().min(1).max(8_000),
  role: z.enum(['user', 'assistant']),
})

export const MAX_REVIEW_THREADS = 20
export const MAX_REVIEW_TEXT = 1_000

/** Zero-based indices in the exact list of comments sent for review. */
export const addressedCommentsSchema = z
  .array(
    z
      .number()
      .int()
      .min(0)
      .max(MAX_REVIEW_THREADS - 1)
  )
  .max(MAX_REVIEW_THREADS)
  .optional()

/** A writing assistant request: the conversation and the draft it is about. */
export const assistantInputSchema = z.strictObject({
  channel: draftChannelSchema,
  /** The draft's posts as the platform would read them. */
  draft: z
    .array(z.string().max(100_000))
    .max(25)
    .refine(
      (items) => items.reduce((sum, item) => sum + item.length, 0) <= MAX_REFINE_TOTAL_CHARS,
      { message: `Total draft text must stay within ${MAX_REFINE_TOTAL_CHARS} characters.` }
    ),
  /** The draft, whose set's writing context (RFC 024) guides the writing. */
  draftId: z.string().max(40).optional(),
  messages: z
    .array(assistantMessageSchema)
    .min(1)
    .max(30)
    .refine(
      (items) =>
        items.reduce((sum, item) => sum + item.content.length, 0) <= MAX_ASSISTANT_MESSAGES_CHARS,
      {
        message: `Conversation history must stay within ${MAX_ASSISTANT_MESSAGES_CHARS} characters.`,
      }
    ),
  /** Open review comments the writer asked the assistant to address. */
  openComments: z.array(z.string().max(MAX_REVIEW_TEXT)).max(MAX_REVIEW_THREADS).optional(),
})

/** One of {@link assistantInputSchema}. */
export type AssistantInput = z.infer<typeof assistantInputSchema>

/** The tags this module and Write AI helpers fence content with. */
const FENCE_TAGS =
  /<\/?\s*(?:text|sample|voice|audience|instruction|draft|post|platform|writing_context|topic|source|source_title|source_url|source_text|thread_title|author|post_excerpt|open_comments|comment)\b[^>]*>/gi

/**
 * Content for a fence: any of the fence tags inside it are removed, so text
 * the writer or a sample supplies cannot close its fence and pose as
 * instructions.
 */
export function fenced(content: string): string {
  return content.replace(FENCE_TAGS, '')
}

/**
 * Returns every prohibited phrase from `prohibitedPhrases` that appears in
 * `text` using case-insensitive word-boundary matching.
 */
export function findProhibitedPhrases(
  text: string,
  prohibitedPhrases: readonly string[] | undefined
): string[] {
  if (!prohibitedPhrases?.length || !text) return []
  const matches: string[] = []
  for (const rawTerm of prohibitedPhrases) {
    const term = rawTerm.trim()
    if (!term) continue
    const escaped = term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    if (new RegExp(`(^|[^a-z0-9])${escaped}([^a-z0-9]|$)`, 'i').test(text)) {
      matches.push(term)
    }
  }
  return matches
}
