'use client'

import * as React from 'react'
import { toast } from 'sonner'
import type { z } from 'zod'
import { discussionPlugin } from '@shots/platejs-editor/plugins'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { postRanges } from '@/components/drafts/thread'
import type { assistantContract } from '@/lib/api/contracts/write-ai'
import { call } from '@/lib/content-drafts/client'
import { MAX_REVIEW_TEXT, MAX_REVIEW_THREADS } from '@/lib/write/refine-actions'
import {
  feedbackForDraft,
  reviewedChanges,
  selectedFeedback,
  type Feedback,
  type FeedbackChoice,
} from '@/lib/write/review-feedback'
import type { DraftChannel } from '@/lib/write/document'
import { useWriteRouter, type WriteSet } from '../write-context'
import { canReplacePost, postText, replacePost, RICH_POST_WARNING } from './refine'

type AssistantResponse = z.infer<typeof assistantContract.output>
const REVIEW_PROMPT =
  'Address all open review comments and propose an updated draft ready to apply.'

function openFeedback(source: PlateEditor, channel: DraftChannel) {
  return feedbackForDraft(
    source.getOption(discussionPlugin, 'discussions') ?? [],
    source.children,
    channel,
    source.getOption(discussionPlugin, 'users') ?? {}
  )
}

function reviewState(editor: PlateEditor) {
  return JSON.stringify([editor.children, editor.getOption(discussionPlugin, 'discussions')])
}

type Review = {
  source: PlateEditor
  channel: DraftChannel
  state: string
  posts: string[]
  feedback: Feedback[]
}

/** The coach, Comments and the assistant share one proposal and one guarded undo. */
export function ReviewDialog({
  open,
  onClose,
  editor,
  canEditText,
  verifyReview,
  canManageSets,
  channel,
  draftId,
  set,
}: {
  open: boolean
  onClose: () => void
  editor: React.RefObject<PlateEditor | null>
  canEditText: boolean
  verifyReview: () => Promise<boolean>
  canManageSets: boolean
  channel: DraftChannel
  draftId: string
  set?: WriteSet
}) {
  const router = useWriteRouter()
  // Voice Coach / Address Comments state
  const [coachPrompt, setCoachPrompt] = React.useState('')
  const [coachBusy, setCoachBusy] = React.useState(false)
  const [coachReply, setCoachReply] = React.useState<(AssistantResponse & Review) | null>(null)
  const [undoReview, setUndoReview] = React.useState<{
    source: PlateEditor
    state: string
    restore: () => void
  } | null>(null)
  const [savingRule, setSavingRule] = React.useState(false)

  const [choices, setChoices] = React.useState<FeedbackChoice[] | null>(null)
  const chosen = choices?.filter((item) => item.selected).length ?? 0
  const chooseComments = (items: Feedback[]) => {
    if (!items.length) {
      toast.info(
        'No open comments match this version. Check the original post or switch platforms.'
      )
      return
    }
    setCoachReply(null)
    setChoices(items.map((item) => ({ ...item, selected: false })))
  }

  const runVoiceCoach = async (promptText?: string) => {
    const message = (promptText ?? coachPrompt).trim()
    const source = editor.current
    if (!message || !source || coachBusy) return
    const items = openFeedback(source, channel)
    const feedback = selectedFeedback(items, choices)
    if (!feedback) {
      setChoices(null)
      if (items.length) chooseComments(items)
      toast.error('The selected comments changed. Check the latest feedback before asking again.')
      return
    }
    if (
      feedback.length > MAX_REVIEW_THREADS ||
      feedback.some(({ text }) => text.length > MAX_REVIEW_TEXT)
    ) {
      chooseComments(items)
      toast.info(`Choose up to ${MAX_REVIEW_THREADS} comments to review together.`)
      return
    }
    if (promptText === REVIEW_PROMPT && !feedback.length) {
      toast.info(
        choices
          ? 'Select a comment first.'
          : 'No open comments match this version. Check the original post or switch platforms.'
      )
      return
    }
    const posts = postRanges(source.children).map((_, index) =>
      postText(source.children, index + 1, channel)
    )
    const review = { source, channel, state: reviewState(source), posts, feedback }
    setCoachReply(null)
    setCoachBusy(true)
    try {
      const res = await call<AssistantResponse>('/api/v1/content-drafts/assistant', {
        body: {
          channel,
          draft: posts.length > 0 ? posts : [''],
          draftId,
          messages: [{ content: message, role: 'user' }],
          openComments: feedback.map(({ text }) => text),
        },
        method: 'POST',
      })
      setCoachReply({ ...res, ...review })
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Voice Coach could not respond.')
    } finally {
      setCoachBusy(false)
    }
  }

  const saveMemoryRule = async (rule: string) => {
    if (!set || !canManageSets) return
    setSavingRule(true)
    try {
      const currentGuide = set.writingAssistant?.styleGuide
      const existingRules = currentGuide?.memoryRules ?? []
      if (existingRules.some((r) => r.toLowerCase() === rule.toLowerCase())) {
        toast.info('Rule is already saved in Voice Memory.')
        return
      }
      await call(`/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-assistant`, {
        body: {
          baseVersion: set.version,
          styleGuide: {
            audience: currentGuide?.audience ?? '',
            customPrompts: currentGuide?.customPrompts ?? [],
            endings: currentGuide?.endings ?? [],
            formatting: currentGuide?.formatting ?? '',
            memoryRules: [...existingRules, rule].slice(0, 30),
            openings: currentGuide?.openings ?? [],
            platformGuidance: currentGuide?.platformGuidance ?? {},
            prohibitedPhrases: currentGuide?.prohibitedPhrases ?? [],
            terminology: currentGuide?.terminology ?? [],
            tone: currentGuide?.tone ?? '',
            voiceDna: currentGuide?.voiceDna ?? undefined,
          },
        },
        method: 'PUT',
      })
      toast.success('Saved rule to this profile’s Voice Memory.')
      router.refresh()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not save voice memory rule.')
    } finally {
      setSavingRule(false)
    }
  }

  const addressed = coachReply?.proposedDraft
    ? reviewedChanges(
        coachReply.posts,
        coachReply.proposedDraft,
        coachReply.feedback,
        coachReply.addressedComments ?? []
      )
    : []
  const currentReview = async (
    review: Pick<Review, 'source' | 'state'>,
    button: HTMLButtonElement,
    message: string
  ) => {
    const unchanged = () =>
      editor.current === review.source && reviewState(review.source) === review.state
    if (!unchanged()) {
      toast.error(message)
      return false
    }
    setCoachBusy(true)
    try {
      if (!(await verifyReview())) {
        setCoachReply(null)
        setUndoReview(null)
        setChoices(null)
        onClose()
        toast.error(
          'Feedback changed elsewhere. Review the latest draft and comments before trying again.'
        )
        return false
      }
      // A reservation, tab change or closed dialog can revoke this action
      // while the check is in flight.
      if (!button.isConnected) return false
      if (unchanged()) return true
      toast.error(message)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not check the latest feedback.')
    } finally {
      setCoachBusy(false)
    }
    return false
  }

  const applyProposedDraft = async (button: HTMLButtonElement) => {
    const current = editor.current
    const proposed = coachReply?.proposedDraft
    if (!current || !canEditText || !coachReply || !proposed) return
    if (channel !== coachReply.channel || coachBusy) return
    if (
      !(await currentReview(
        coachReply,
        button,
        'The draft or its comments changed. Review the latest version and ask again.'
      ))
    )
      return
    const ranges = postRanges(current.children)
    if (ranges.length !== proposed.length || proposed.some((text) => !text.trim())) {
      toast.error('Keep one suggestion per post to preserve attachments and thread settings.')
      return
    }
    const changes = proposed.flatMap((text, i) => (text !== coachReply.posts[i] ? [i] : []))
    if (!changes.length) return
    for (const i of changes) {
      const [start, end] = ranges[i]
      if (!canReplacePost(current.children, start, end)) {
        toast.error(RICH_POST_WARNING)
        return
      }
    }
    const original = structuredClone(current.children)
    const threads = current.getOption(discussionPlugin, 'discussions') ?? []
    current.tf.withNewBatch(() =>
      current.tf.withoutNormalizing(() => {
        for (const i of changes.reverse()) replacePost(current, i + 1, proposed[i])
      })
    )
    if (addressed.length) {
      current.setOption(
        discussionPlugin,
        'discussions',
        threads.map((thread) =>
          addressed.includes(thread.id) ? { ...thread, isResolved: true } : thread
        )
      )
    }
    setUndoReview({
      source: current,
      state: reviewState(current),
      restore() {
        current.tf.withNewBatch(() =>
          current.tf.withoutNormalizing(() => {
            for (let i = current.children.length - 1; i >= 0; i--)
              current.tf.removeNodes({ at: [i] })
            current.tf.insertNodes(original, { at: [0] })
          })
        )
        if (addressed.length) current.setOption(discussionPlugin, 'discussions', threads)
      },
    })
    setCoachReply(null)
    setChoices(null)
  }

  return (
    <Dialog onOpenChange={(next) => !next && onClose()} open={open}>
      <DialogContent className="max-h-[85dvh] max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>Review draft and comments</DialogTitle>
          <DialogDescription>
            Review the changes before applying them. Questions and comments that need your decision
            stay open.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap gap-1.5">
          <Button
            disabled={coachBusy}
            onClick={() =>
              void runVoiceCoach(
                'Rewrite this draft to remove any AI clichés, tighten line 1, and keep every concrete fact.'
              )
            }
            size="sm"
            type="button"
            variant="outline"
          >
            Tighten the writing
          </Button>
          <Button
            disabled={coachBusy || (choices !== null && chosen === 0)}
            onClick={() => void runVoiceCoach(REVIEW_PROMPT)}
            size="sm"
            type="button"
            variant="outline"
          >
            {choices ? 'Address selected comments' : 'Address open comments'}
          </Button>
          <Button
            disabled={coachBusy}
            onClick={() => {
              if (choices) {
                setChoices(null)
                setCoachReply(null)
              } else if (editor.current) chooseComments(openFeedback(editor.current, channel))
            }}
            size="sm"
            type="button"
            variant="ghost"
          >
            {choices ? 'Use all comments' : 'Choose comments'}
          </Button>
        </div>
        {choices ? (
          <fieldset className="min-w-0 rounded-lg border p-3" disabled={coachBusy}>
            <legend className="px-1 text-sm font-medium">
              Comments to review · {chosen} of {choices.length} selected
            </legend>
            <div className="grid max-h-44 gap-3 overflow-y-auto p-1">
              {choices.map((item) => (
                <Label
                  className="flex items-start gap-2 text-sm leading-5 font-normal"
                  key={item.id}
                >
                  <Checkbox
                    checked={item.selected}
                    disabled={
                      coachBusy ||
                      item.text.length > MAX_REVIEW_TEXT ||
                      (!item.selected && chosen >= MAX_REVIEW_THREADS)
                    }
                    onCheckedChange={(checked) => {
                      setCoachReply(null)
                      setChoices(
                        choices.map((row) =>
                          row.id === item.id ? { ...row, selected: checked === true } : row
                        )
                      )
                    }}
                  />
                  <span className="min-w-0 break-words">
                    {item.text}
                    {item.text.length > MAX_REVIEW_TEXT ? (
                      <span className="block text-xs text-muted-foreground">
                        Over {MAX_REVIEW_TEXT.toLocaleString('en-US')} characters. Review this
                        thread in Comments.
                      </span>
                    ) : null}
                  </span>
                </Label>
              ))}
            </div>
          </fieldset>
        ) : null}
        <div className="grid gap-2">
          <Label htmlFor="coach-prompt">Ask Voice Coach</Label>
          <Textarea
            id="coach-prompt"
            onChange={(e) => setCoachPrompt(e.target.value)}
            placeholder="Example: Rewrite without hashtags, and remember I never use emojis in hooks."
            rows={3}
            value={coachPrompt}
          />
        </div>
        {undoReview ? (
          <div
            className="flex items-center justify-between gap-2 rounded-md border p-2 text-sm"
            role="status"
          >
            Changes applied
            <Button
              variant="outline"
              size="sm"
              type="button"
              disabled={coachBusy || !canEditText}
              onClick={async (event) => {
                if (
                  !(await currentReview(
                    undoReview,
                    event.currentTarget,
                    'The draft changed again. Use version history to avoid overwriting later edits.'
                  ))
                )
                  return
                undoReview.restore()
                setChoices(null)
                setCoachReply(null)
                setUndoReview(null)
              }}
            >
              Undo
            </Button>
          </div>
        ) : null}
        {coachReply ? (
          <div className="grid gap-3 rounded-lg border border-border bg-muted/20 p-3">
            <p className="whitespace-pre-wrap text-sm text-foreground">{coachReply.reply}</p>
            {coachReply.feedback.map(({ id, text }) => (
              <p className="text-xs text-muted-foreground" key={id}>
                <strong>{addressed.includes(id) ? 'Will resolve' : 'Stays open'}</strong> · {text}
              </p>
            ))}
            {coachReply.proposedDraft && coachReply.proposedDraft.length > 0 ? (
              <div className="grid gap-2 rounded-md border border-border bg-background p-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-medium text-foreground">Proposed draft</span>
                  <Button
                    disabled={!canEditText || coachBusy}
                    onClick={(event) => void applyProposedDraft(event.currentTarget)}
                    size="sm"
                    type="button"
                  >
                    {addressed.length ? 'Apply & resolve' : 'Apply to draft'}
                  </Button>
                </div>
                {coachReply.proposedDraft.map((p, i) => (
                  <p className="whitespace-pre-wrap text-xs text-muted-foreground" key={i}>
                    {p}
                  </p>
                ))}
              </div>
            ) : null}
            {coachReply.memorySuggestion ? (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-emerald-500/30 bg-emerald-500/10 p-2.5">
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-medium text-emerald-800 dark:text-emerald-200">
                    Voice Memory suggestion
                  </p>
                  <p className="text-xs text-foreground">{coachReply.memorySuggestion}</p>
                </div>
                {canManageSets && set ? (
                  <Button
                    disabled={savingRule}
                    onClick={() => void saveMemoryRule(coachReply.memorySuggestion ?? '')}
                    size="sm"
                    type="button"
                    variant="outline"
                  >
                    {savingRule ? 'Saving…' : 'Save to Voice Memory'}
                  </Button>
                ) : null}
              </div>
            ) : null}
          </div>
        ) : null}
        <DialogFooter>
          <Button onClick={onClose} type="button" variant="outline">
            Close
          </Button>
          <Button
            disabled={coachBusy || !coachPrompt.trim()}
            onClick={() => void runVoiceCoach()}
            type="button"
          >
            {coachBusy ? 'Thinking…' : 'Ask Voice Coach'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
