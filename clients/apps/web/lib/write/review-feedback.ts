import { readDiscussions, type DraftDiscussions } from '@/lib/content-drafts/discussions'
import type { DraftChannel, PlateBody } from './document'
import { commentText } from './comment-anchors'
import { bodyPosts } from './versions'

export type Feedback = { id: string; post: number | null; text: string }

/** Send one bounded item per open thread. Only the browser retains discussion IDs. */
export function feedbackForDraft(
  threads: unknown[],
  body: PlateBody,
  channel: DraftChannel,
  users: DraftDiscussions['users']
): Feedback[] {
  const posts = bodyPosts(body)
  return readDiscussions({ threads }).threads.flatMap((thread): Feedback[] => {
    if (thread.isResolved || (thread.platform && thread.platform !== channel)) return []
    const quote = commentText(thread.documentContent)
    const matches = posts.flatMap(({ id, blocks }, index) => {
      if (thread.postId && id !== thread.postId) return []
      if (
        quote &&
        thread.scope !== 'post' &&
        blocks.map(commentText).join('\n').split(quote).length !== 2
      )
        return []
      return [index]
    })
    const anchored = Boolean(thread.postId || quote)
    if (anchored && matches.length !== 1) return []
    const post = anchored ? matches[0] : null
    const comments = thread.comments.flatMap((comment) => {
      const text = commentText(comment.contentRich ?? comment.text).trim()
      return text ? [`${users[comment.userId]?.name ?? 'Reviewer'}: ${text}`] : []
    })
    if (!comments.length) return []
    const location = post === null ? 'Draft' : `Post ${post + 1}`
    const text = [location, quote.slice(0, 160), ...comments].filter(Boolean).join(' · ')
    return [{ id: thread.id, text, post }]
  })
}

export type FeedbackChoice = Feedback & { selected: boolean }

/** Bind the assistant's indices to the exact open comments the writer selected. */
export function selectedFeedback(
  current: Feedback[],
  choices: FeedbackChoice[] | null
): Feedback[] | null {
  if (!choices) return current
  const wanted = new Map(choices.filter((item) => item.selected).map((item) => [item.id, item]))
  const selected = current.filter(({ id, text, post }) => {
    const item = wanted.get(id)
    return item?.text === text && item.post === post
  })
  return selected.length === wanted.size ? selected : null
}

/** Reject missing posts, invented indices, duplicates and edits to the wrong post. */
export function reviewedChanges(
  before: string[],
  after: string[],
  feedback: Feedback[],
  addressed: number[]
): string[] {
  if (before.length !== after.length) return []
  const changed = before.map((value, i) => value !== after[i] && Boolean(after[i]?.trim()))
  return feedback.flatMap(({ id, post }, i) =>
    addressed.includes(i) && (post === null ? changed.some(Boolean) : changed[post]) ? [id] : []
  )
}
