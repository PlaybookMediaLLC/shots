'use client'

import * as React from 'react'
import { toast } from 'sonner'
import { AIChatPlugin } from '@shots/platejs-editor/@platejs/ai/react'
import type { Value } from '@shots/platejs-editor/platejs'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { CHANNEL_META } from '@/components/drafts/channel-meta'
import { caretPost, leaveHeader, postRanges } from '@/components/drafts/thread'
import { call } from '@/lib/content-drafts/client'
import { serializeDraft } from '@/lib/content-drafts/serialize'
import type { DraftChannel, PlateBody, PlatformVersions } from '@/lib/write/document'
import { versionFor } from '@/lib/write/versions'
import { plainTextDraft } from '@/lib/write/batch'
import { REFINE_LABELS, type RefineAction, type RefineScope } from '@/lib/write/refine-actions'
import { cn } from '@/lib/utils'
import { useKeys, useShortcuts } from '../shortcuts'
import { lineDiff } from './share-backups'

/**
 * AI Refine (RFC 025). The writer picks what it works on (the selection,
 * the post at the caret, or every post of this version) and what to do;
 * the answer is previewed beside the original and applied only on Accept,
 * as one change that Undo takes back. If the text changed while the AI was
 * writing, nothing is applied.
 */

/** Blocks that hold a post's words; anything else (images, video, tables) is kept as is. */
const TEXT_BLOCKS = new Set(['p', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'blockquote'])

/**
 * What was sent, so the answer is applied to the same text or not at all.
 * `version` writes another platform's own text, built on `base`.
 */
type Request =
  | { kind: 'selection'; original: string; range: NonNullable<PlateEditor['selection']> }
  | { kind: 'posts'; numbers: number[]; originals: string[] }
  | {
      kind: 'version'
      destination: string
      base: PlateBody
      numbers: number[]
      originals: string[]
      target: DraftChannel
    }

/** A post's words as the platform reads them. */
export function postText(children: Value, number: number, channel: DraftChannel): string {
  const [start, end] = postRanges(children)[number - 1] ?? [0, 0]
  const blocks = children.slice(start, end).filter((node) => TEXT_BLOCKS.has(String(node.type)))
  return serializeDraft(blocks as Value, channel).caption
}

// Only these blocks are discarded by replacePost. Keep marks, mentions,
// headings and list attributes intact by requiring a direct edit for rich text.
export function canReplacePost(children: Value, start: number, end: number): boolean {
  return plainTextDraft(
    children.slice(start, end).filter((node) => TEXT_BLOCKS.has(String(node.type)))
  )
}

export const RICH_POST_WARNING =
  'This post has formatting or inline content. Edit it directly to keep the original formatting, links and media.'

/** Replace a post's words with text, keeping its break (and id) and its media. */
export function replacePost(editor: PlateEditor, number: number, text: string) {
  const range = postRanges(editor.children)[number - 1]
  if (!range) return
  const [start, end] = range
  const first = editor.children[start]?.type === 'post_break' ? start + 1 : start
  editor.tf.withoutNormalizing(() => {
    for (let index = end - 1; index >= first; index -= 1) {
      if (TEXT_BLOCKS.has(String(editor.children[index]?.type)))
        editor.tf.removeNodes({ at: [index] })
    }
    const paragraphs = text
      .split(/\n{2,}/)
      .map((paragraph) => ({ children: [{ text: paragraph }], type: 'p' }))
    editor.tf.insertNodes(paragraphs, { at: [first] })
  })
}

/** A body with post `number`'s words replaced by text, keeping its break and media. */
function withPostText(body: PlateBody, number: number, text: string): PlateBody {
  const [start, end] = postRanges(body as Value)[number - 1]
  const first = body[start]?.type === 'post_break' ? start + 1 : start
  const kept = body.slice(first, end).filter((node) => !TEXT_BLOCKS.has(String(node.type)))
  const paragraphs = text
    .split(/\n{2,}/)
    .map((paragraph) => ({ children: [{ text: paragraph }], type: 'p' }))
  return [...body.slice(0, first), ...paragraphs, ...kept, ...body.slice(end)] as PlateBody
}

/** How long a text is on the platform. */
function platformLength(text: string, channel: DraftChannel): number {
  return serializeDraft(
    text.split('\n').map((line) => ({ children: [{ text: line }], type: 'p' })),
    channel
  ).length
}

/** One Refine run: what to do, on what, and for which platform's text. */
export type RefineRun = {
  action: RefineAction
  /** The instruction, for `custom`. */
  prompt?: string
  /** Defaults to the selection when there is one, else the post at the caret. */
  scope?: RefineScope
  /** Write this platform's own text from the version open, instead of editing it. */
  target?: DraftChannel
}

/** The version open’s AI: the editor’s menu, and Refine’s reviewed rewrites. */
export type RefineApi = {
  busy: boolean
  /** Open the editor’s AI menu: at the caret or selection, or at the end of `post-<n>`. */
  open: (at?: string) => void
  run: (request: RefineRun) => void
}

const RefineContext = React.createContext<RefineApi | null>(null)

/** The version open's Refine, or null when AI is off. */
export function useRefine(): RefineApi | null {
  return React.useContext(RefineContext)
}

/**
 * Holds Refine for the composer: one menu (opened at whichever trigger asked),
 * one review, and accept as one change Undo takes back. `onVersion` receives
 * another platform's own text, written from a review the writer accepted.
 */
export function RefineProvider({
  apiRef,
  channel,
  children,
  draftId,
  editable,
  editor,
  limit,
  limitFor,
  onVersion,
  versions,
  versionBase,
}: {
  /** Receives this provider’s API, for the editor’s AI menu actions. */
  apiRef?: React.MutableRefObject<RefineApi | null>
  channel: DraftChannel
  children: React.ReactNode
  /** The draft, whose set's writing context guides Refine. */
  draftId: string
  editable: boolean
  editor: React.MutableRefObject<PlateEditor | null>
  limit: number
  limitFor: (channel: DraftChannel) => number
  onVersion: (target: DraftChannel, body: PlateBody) => void
  versions: PlatformVersions
  /** The body another platform's own text starts from. */
  versionBase: (target: DraftChannel) => PlateBody
}) {
  const { mod } = useKeys()
  const [busy, setBusy] = React.useState(false)
  const running = React.useRef(false)
  // Returning to the same channel or releasing a reservation must not revive
  // a response from a period in which the editor was no longer writable.
  const generation = React.useRef(0)
  React.useLayoutEffect(
    () => () => {
      generation.current += 1
    },
    [channel, draftId, editable]
  )
  const [review, setReview] = React.useState<{
    action: RefineAction
    channel: DraftChannel
    prompt?: string
    request: Request
    texts: string[]
  } | null>(null)
  if (review && (!editable || review.channel !== channel)) setReview(null)
  const open = (where?: string) => {
    const current = editor.current
    // A read-only editor loads no AI plugin.
    if (!editable || !current?.plugins.aiChat) return
    if (where?.startsWith('post-')) {
      const [, end] = postRanges(current.children)[Number(where.slice(5)) - 1] ?? [0, 0]
      if (end) {
        const point = current.api.end([end - 1])
        if (point) current.tf.select(point)
      }
    } else if (!current.selection) {
      const end = current.api.end([])
      if (end) current.tf.select(end)
    }
    if (current.api.isCollapsed() && leaveHeader(current)) {
      const block = current.selection?.anchor.path[0]
      const end = block !== undefined ? current.api.end([block]) : undefined
      if (end) current.tf.select(end)
    }
    current.tf.focus()
    current.getApi(AIChatPlugin).aiChat.show()
  }
  useShortcuts([
    { inEditor: true, key: 'j', label: 'Ask AI', mod: true, run: () => open() },
    { inEditor: true, key: 'e', label: 'Ask AI', mod: true, run: () => open(), shift: true },
  ])
  const run = async ({ action, prompt: instruction, scope: asked, target }: RefineRun) => {
    const current = editor.current
    if (!editable || !current) return
    const started = generation.current
    // A second run would charge again and replace the first answer's review.
    if (running.current) {
      toast.info('The AI is still rewriting. Wait for it to finish.')
      return
    }
    const post = caretPost(current)
    const selected = Boolean(current.selection && !current.api.isCollapsed())
    const within = asked ?? (selected ? 'selection' : 'post')
    let request: Request
    if (target && target !== channel) {
      const base = versionBase(target)
      const numbers = postRanges(base as Value).map((_, index) => index + 1)
      const originals = numbers.map((number) => postText(base as Value, number, target))
      const kept = numbers.filter((_, index) => originals[index].trim())
      request = {
        base,
        destination: JSON.stringify(versionFor(versions, target)),
        kind: 'version',
        numbers: kept,
        originals: originals.filter((text) => text.trim()),
        target,
      }
    } else if (within === 'selection') {
      if (!current.selection || current.api.isCollapsed()) {
        toast.info('Select some text first, or refine the post.')
        return
      }
      request = {
        kind: 'selection',
        original: current.api.string(current.selection),
        range: current.selection,
      }
    } else {
      const numbers =
        within === 'post' ? [post] : postRanges(current.children).map((_, index) => index + 1)
      const originals = numbers.map((number) => postText(current.children, number, channel))
      const kept = numbers.filter((_, index) => originals[index].trim())
      request = {
        kind: 'posts',
        numbers: kept,
        originals: originals.filter((text) => text.trim()),
      }
    }
    const texts = request.kind === 'selection' ? [request.original] : request.originals
    if (texts.length === 0 || texts.every((text) => !text.trim())) {
      toast.info('Write something first.')
      return
    }
    const writes = request.kind === 'version' ? request.target : channel
    running.current = true
    setBusy(true)
    const waiting = toast.loading('Rewriting…')
    try {
      const answer = await call<{ texts: string[] }>('/api/v1/content-drafts/refine', {
        body: {
          action,
          channel: writes,
          limit: writes === channel ? limit : limitFor(writes),
          prompt: action === 'custom' ? instruction : undefined,
          draftId,
          scope: request.kind === 'version' ? 'draft' : within,
          texts,
        },
        method: 'POST',
      })
      if (started !== generation.current || current !== editor.current) return
      setReview({ action, channel, prompt: instruction, request, texts: answer.texts })
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'The AI could not answer.')
    } finally {
      toast.dismiss(waiting)
      running.current = false
      setBusy(false)
    }
  }
  const accept = () => {
    const current = editor.current
    if (!editable || !current || !review || review.channel !== channel) return
    const { request, texts } = review
    if (request.kind === 'version') {
      // A save can merge a teammate's manual version without replacing this editor.
      if (request.destination !== JSON.stringify(versionFor(versions, request.target))) {
        setReview(null)
        toast.error('The destination changed. Review it before rewriting again.')
        return
      }
      onVersion(
        request.target,
        request.numbers.reduce(
          (body, number, index) => withPostText(body, number, texts[index]),
          request.base
        )
      )
      setReview(null)
      return
    }
    if (request.kind === 'selection') {
      const now = current.api.string(request.range)
      if (now !== request.original) {
        toast.error(
          'The text changed while the AI was writing. Nothing was applied; refine it again.'
        )
        return
      }
      current.tf.select(request.range)
      current.tf.insertText(texts[0])
    } else {
      const changed = request.numbers.some(
        (number, index) => postText(current.children, number, channel) !== request.originals[index]
      )
      if (changed) {
        toast.error(
          'The draft changed while the AI was writing. Nothing was applied; refine it again.'
        )
        return
      }
      const ranges = postRanges(current.children)
      for (const [index, number] of request.numbers.entries()) {
        if (texts[index] === request.originals[index]) continue
        const range = ranges[number - 1]
        if (!range || !canReplacePost(current.children, range[0], range[1])) {
          toast.error(RICH_POST_WARNING)
          return
        }
      }
      // One synchronous batch: a single Undo restores every post.
      current.tf.withoutNormalizing(() => {
        for (let index = request.numbers.length - 1; index >= 0; index -= 1) {
          if (texts[index] !== request.originals[index])
            replacePost(current, request.numbers[index], texts[index])
        }
      })
    }
    current.tf.focus()
    setReview(null)
    toast.success(`Applied. Undo (${mod}Z) brings your version back.`)
  }
  const state: RefineApi = { busy, open, run: (request) => void run(request) }
  if (apiRef) apiRef.current = state
  const reviewChannel = review?.request.kind === 'version' ? review.request.target : channel
  const reviewLimit = reviewChannel === channel ? limit : limitFor(reviewChannel)
  return (
    <RefineContext.Provider value={state}>
      {children}
      {review ? (
        <Dialog onOpenChange={(next) => !next && setReview(null)} open>
          <DialogContent
            className="max-h-[90dvh] max-w-2xl overflow-y-auto"
            data-testid="refine-review"
          >
            <DialogHeader>
              <DialogTitle>
                {review.action === 'custom'
                  ? (review.prompt ?? 'Your instruction')
                  : REFINE_LABELS[review.action as keyof typeof REFINE_LABELS]}
              </DialogTitle>
              <DialogDescription>
                {review.request.kind === 'version'
                  ? `Check the AI’s version. Accept writes it as ${CHANNEL_META[review.request.target].label}’s own text; Reject leaves everything as it is.`
                  : 'Check the AI’s version. Accept replaces the text; Reject leaves it as it is.'}
              </DialogDescription>
            </DialogHeader>
            <ol className="grid gap-3">
              {review.texts.map((text, index) => {
                const before =
                  review.request.kind === 'selection'
                    ? review.request.original
                    : review.request.originals[index]
                const length = platformLength(text, reviewChannel)
                return (
                  <li className="grid gap-1" key={index}>
                    {review.request.kind !== 'selection' ? (
                      <p className="text-caption text-muted-foreground">
                        Post {review.request.numbers[index]}
                      </p>
                    ) : null}
                    <pre
                      className="whitespace-pre-wrap rounded-lg bg-foreground/[0.03] p-3 font-sans text-sm"
                      data-testid="refine-diff"
                    >
                      {lineDiff(before, text).map((line, at) => (
                        <span
                          className={cn(
                            'block',
                            line.kind === 'removed' &&
                              'bg-destructive/15 text-destructive line-through',
                            line.kind === 'added' && 'bg-success/15 text-success'
                          )}
                          key={at}
                        >
                          {line.text || ' '}
                        </span>
                      ))}
                    </pre>
                    {review.request.kind !== 'selection' ? (
                      <p
                        className={cn(
                          'text-right text-caption',
                          length > reviewLimit ? 'text-destructive' : 'text-muted-foreground'
                        )}
                      >
                        {length} / {reviewLimit}
                      </p>
                    ) : null}
                  </li>
                )
              })}
            </ol>
            <DialogFooter>
              <Button onClick={() => setReview(null)} type="button" variant="outline">
                Reject
              </Button>
              <Button
                disabled={busy}
                onClick={() => {
                  const { action, prompt: instruction, request } = review
                  setReview(null)
                  void run({
                    action,
                    prompt: instruction,
                    target: request.kind === 'version' ? request.target : undefined,
                  })
                }}
                type="button"
                variant="ghost"
              >
                Try again
              </Button>
              <Button onClick={accept} type="button">
                Accept
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </RefineContext.Provider>
  )
}
