import { canonicalJson } from '@/lib/design/canonical-json'
import { z } from 'zod'

/**
 * A draft's comment threads, as stored with it (RFC 013). The editor keeps
 * them as plugin options with Date fields; the API carries JSON. Threads from
 * two editors are merged by id, so a live session never drops a peer's thread.
 */

const commentSchema = z.looseObject({
  createdAt: z.coerce.date(),
  id: z.string(),
  userId: z.string(),
})

const threadSchema = z.looseObject({
  comments: z.array(commentSchema).default([]),
  createdAt: z.coerce.date(),
  id: z.string(),
  isResolved: z.boolean().default(false),
  userId: z.string(),
})

const userSchema = z.looseObject({ id: z.string(), name: z.string() })

/** The stored shape: threads and the people who wrote them. */
export const draftDiscussionsSchema = z.object({
  threads: z.array(threadSchema).default([]),
  users: z.record(z.string(), userSchema).default({}),
})

/** One of {@link draftDiscussionsSchema}, with dates as Dates. */
export type DraftDiscussions = z.output<typeof draftDiscussionsSchema>

/** Stored threads ready for the editor; anything unreadable is dropped. */
export function readDiscussions(raw: unknown): DraftDiscussions {
  const parsed = z
    .object({
      threads: z.array(z.unknown()).default([]),
      users: z.record(z.string(), z.unknown()).default({}),
    })
    .safeParse(raw ?? {})
  if (!parsed.success) return { threads: [], users: {} }
  return {
    threads: parsed.data.threads.flatMap((thread) => {
      const result = threadSchema.safeParse(thread)
      return result.success ? [result.data] : []
    }),
    users: Object.fromEntries(
      Object.entries(parsed.data.users).flatMap(([id, user]) => {
        const result = userSchema.safeParse(user)
        return result.success ? [[id, result.data]] : []
      })
    ),
  }
}

/** Both sides' threads by id, ours winning where both have one. */
export function mergeDiscussions(
  ours: DraftDiscussions,
  theirs: DraftDiscussions
): DraftDiscussions {
  const threads = new Map(theirs.threads.map((thread) => [thread.id, thread]))
  for (const thread of ours.threads) threads.set(thread.id, thread)
  return { threads: [...threads.values()], users: { ...theirs.users, ...ours.users } }
}

// Normalize Date fields as the API does before comparing the stored keys.
function fingerprint(value: unknown) {
  return value === undefined
    ? undefined
    : canonicalJson(JSON.parse(JSON.stringify(value)) as unknown)
}

type Thread = DraftDiscussions['threads'][number]

/** Two new replies commute only when neither writer also edited or resolved the thread. */
function combineReplies(base: Thread, ours: Thread, theirs: Thread): Thread | null {
  const original = fingerprint(base)
  for (const thread of [ours, theirs]) {
    if (
      fingerprint({ ...thread, comments: thread.comments.slice(0, base.comments.length) }) !==
      original
    )
      return null
  }
  const comments = new Map(theirs.comments.map((comment) => [comment.id, comment]))
  for (const comment of ours.comments.slice(base.comments.length)) {
    const existing = comments.get(comment.id)
    if (existing && fingerprint(existing) !== fingerprint(comment)) return null
    comments.set(comment.id, comment)
  }
  return { ...theirs, comments: [...comments.values()] }
}

/** Reconcile each writer's changes against the version they opened. A deletion
 * must neither resurrect a thread nor silently erase a concurrent reply. */
export function rebaseDiscussions(
  base: DraftDiscussions,
  ours: DraftDiscussions,
  theirs: DraftDiscussions
): DraftDiscussions | null {
  const local = new Map(ours.threads.map((t) => [t.id, t]))
  const remote = new Map(theirs.threads.map((t) => [t.id, t]))
  const original = new Map(base.threads.map((t) => [t.id, t]))
  const merged = mergeDiscussions(ours, theirs)
  const threads: Thread[] = []
  for (const { id } of merged.threads) {
    const before = original.get(id)
    const mine = local.get(id)
    const other = remote.get(id)
    const oldText = fingerprint(before)
    const localText = fingerprint(mine)
    const remoteText = fingerprint(other)
    if (localText === oldText || localText === remoteText) {
      if (other) threads.push(other)
    } else if (remoteText === oldText) {
      if (mine) threads.push(mine)
    } else {
      const combined = before && mine && other && combineReplies(before, mine, other)
      if (!combined) return null
      threads.push(combined)
    }
  }
  return { ...merged, threads }
}
