'use client'

import * as React from 'react'
import type { SwipeItem } from 'screenshot-studio-backend-sdk'
import { toast } from 'sonner'
import type { z } from 'zod'
import type { PlateEditor } from '@shots/platejs-editor/platejs/react'
import { BookmarkSimpleIcon } from '@phosphor-icons/react/dist/ssr/BookmarkSimple'
import { CheckCircleIcon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import { LinkSimpleIcon } from '@phosphor-icons/react/dist/ssr/LinkSimple'
import { MagicWandIcon } from '@phosphor-icons/react/dist/ssr/MagicWand'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { WarningCircleIcon } from '@phosphor-icons/react/dist/ssr/WarningCircle'
import { OpenEditorTools } from './tool-session'
import { Group } from '@/components/platform-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { POST_COLUMN } from '@/components/drafts/layout'
import { appendPost, postRanges } from '@/components/drafts/thread'
import type { hookAngleSchema, repurposeUrlContract } from '@/lib/api/contracts/audience-engage'
import type { assistantContract } from '@/lib/api/contracts/write-ai'
import { call } from '@/lib/content-drafts/client'
import { analyzeDraftCoach } from '@/lib/write/coach'
import type { DraftChannel } from '@/lib/write/document'
import { cn } from '@/lib/utils'
import { useWriteRouter, type WriteSet } from '../write-context'
import { replacePost } from './refine'

type HookAngle = z.infer<typeof hookAngleSchema>
type RepurposedPost = z.infer<typeof repurposeUrlContract.output>['posts'][number]
type AssistantResponse = z.infer<typeof assistantContract.output>

const ANGLE_LABELS: Record<HookAngle['angle'], string> = {
  contrast: 'Contrast',
  proof: 'Proof',
  story: 'Story',
  tactical: 'Tactical',
}

function replaceFirstPostText(editor: PlateEditor, text: string) {
  replacePost(editor, 1, text)
  editor.tf.focus()
}

function replaceAllPostsText(editor: PlateEditor, posts: string[]) {
  const clean = posts.map((p) => p.trim()).filter(Boolean)
  if (clean.length === 0) return
  editor.tf.withoutNormalizing(() => {
    const ranges = postRanges(editor.children)
    // Remove any existing posts after post #1 (including their post_break separators)
    // so applying a rewritten thread never duplicates prior replies.
    if (ranges.length > 1) {
      const tailStart = ranges[1][0]
      for (let index = editor.children.length - 1; index >= tailStart; index -= 1) {
        editor.tf.removeNodes({ at: [index] })
      }
    }
    replaceFirstPostText(editor, clean[0])
    for (let i = 1; i < clean.length; i += 1) {
      appendPost(editor, clean[i])
    }
  })
  editor.tf.focus()
}

/**
 * Compact Pre-Flight Audience & Anti-Slop Coach strip + Growth Tools modals
 * (4-Angle Hooks, Repurpose URL, Swipe File, Voice Coach / Review Comments).
 */
export const CoachAndGrowthBar = React.memo(function CoachAndGrowthBar({
  aiEnabled,
  canEditText,
  canManageSets,
  channel,
  channels,
  draftId,
  editor,
  hasAutoPlug,
  hasMedia,
  hasPoll,
  onAddMedia,
  onMoveLinkToReply,
  openComments,
  posts,
  set,
}: {
  aiEnabled: boolean
  canEditText: boolean
  canManageSets: boolean
  channel: DraftChannel
  channels: DraftChannel[]
  draftId: string
  editor: React.MutableRefObject<PlateEditor | null>
  hasAutoPlug: boolean
  hasMedia: boolean
  hasPoll: boolean
  onAddMedia?: () => void
  onMoveLinkToReply?: () => void
  openComments?: string[]
  posts: string[]
  set?: WriteSet
}) {
  const router = useWriteRouter()
  const [expanded, setExpanded] = React.useState(false)
  const [modal, setModal] = React.useState<'hooks' | 'repurpose' | 'swipe' | 'coach' | null>(null)

  // Hooks state
  const [hookTopic, setHookTopic] = React.useState('')
  const [hookBusy, setHookBusy] = React.useState(false)
  const [hooks, setHooks] = React.useState<HookAngle[]>([])

  // Repurpose URL state
  const [sourceUrl, setSourceUrl] = React.useState('')
  const [repurposeBusy, setRepurposeBusy] = React.useState(false)
  const [repurposed, setRepurposed] = React.useState<{
    posts: RepurposedPost[]
    sourceTitle: string
    sourceUrl: string
  } | null>(null)

  // Swipe file state
  const [swipeItems, setSwipeItems] = React.useState<SwipeItem[]>([])
  const [swipeLoading, setSwipeLoading] = React.useState(false)
  const [newSwipeText, setNewSwipeText] = React.useState('')
  const [newSwipeSource, setNewSwipeSource] = React.useState('')
  const [swipeSaving, setSwipeSaving] = React.useState(false)

  // Voice Coach / Address Comments state
  const [coachPrompt, setCoachPrompt] = React.useState('')
  const [coachBusy, setCoachBusy] = React.useState(false)
  const [coachReply, setCoachReply] = React.useState<AssistantResponse | null>(null)
  const [savingRule, setSavingRule] = React.useState(false)

  const prohibited = React.useMemo(() => {
    const guide = set?.writingAssistant?.styleGuide
    return [...(guide?.prohibitedPhrases ?? []), ...(guide?.voiceDna?.neverSays ?? [])]
  }, [set])

  const firstPost = posts[0] ?? ''
  const report = React.useMemo(
    () =>
      analyzeDraftCoach({
        allPostsText: posts,
        channel,
        firstPostText: firstPost,
        hasAutoPlug,
        hasMedia,
        hasPoll,
        prohibitedPhrases: prohibited,
      }),
    [channel, firstPost, hasAutoPlug, hasMedia, hasPoll, posts, prohibited]
  )

  const tools = React.useContext(OpenEditorTools)
  const [dismissed, setDismissed] = React.useState<string[]>([])
  const warnings = report.findings.filter((f) => f.severity === 'warn')
  const tips = report.findings.filter((f) => f.severity === 'tip')

  const openHooksModal = () => {
    setHookTopic(firstPost.trim() || '')
    setModal('hooks')
  }

  const runHooks = async () => {
    const topic = hookTopic.trim()
    if (topic.length < 4) {
      toast.error('Enter at least a short sentence about what you shipped or learned.')
      return
    }
    setHookBusy(true)
    try {
      const res = await call<{ angles: HookAngle[] }>('/api/v1/content-drafts/hooks', {
        body: {
          channel,
          draftId,
          socialSetId: set?.id,
          topic,
        },
        method: 'POST',
      })
      setHooks(res.angles)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not generate hook angles.')
    } finally {
      setHookBusy(false)
    }
  }

  const runRepurpose = async () => {
    const cleanUrl = sourceUrl.trim()
    if (!cleanUrl.startsWith('http://') && !cleanUrl.startsWith('https://')) {
      toast.error('Enter a valid http(s) changelog or blog post URL.')
      return
    }
    setRepurposeBusy(true)
    try {
      const targetChannels = channels.length > 0 ? channels.slice(0, 6) : [channel]
      const res = await call<{
        posts: RepurposedPost[]
        sourceTitle: string
        sourceUrl: string
      }>('/api/v1/content-drafts/repurpose-url', {
        body: {
          channels: targetChannels,
          socialSetId: set?.id,
          url: cleanUrl,
        },
        method: 'POST',
      })
      setRepurposed(res)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not repurpose that URL.')
    } finally {
      setRepurposeBusy(false)
    }
  }

  const loadSwipeFile = React.useCallback(async () => {
    setSwipeLoading(true)
    try {
      const query = set?.id ? `?socialSetId=${encodeURIComponent(set.id)}&limit=30` : '?limit=30'
      const res = await call<{ items: SwipeItem[] }>(`/api/v1/swipe-items${query}`)
      setSwipeItems(res.items)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not load swipe file.')
    } finally {
      setSwipeLoading(false)
    }
  }, [set?.id])

  const openSwipeModal = () => {
    setNewSwipeText(firstPost.trim().slice(0, 500))
    setModal('swipe')
    void loadSwipeFile()
  }

  const saveSwipe = async () => {
    const content = newSwipeText.trim()
    if (!content) return
    setSwipeSaving(true)
    try {
      const created = await call<SwipeItem>('/api/v1/swipe-items', {
        body: {
          content,
          platform: channel,
          socialSetId: set?.id,
          sourceUrl: newSwipeSource.trim() || undefined,
          tags: [channel],
        },
        method: 'POST',
      })
      setSwipeItems((prev) => [created, ...prev])
      setNewSwipeText('')
      setNewSwipeSource('')
      toast.success('Saved to Swipe File.')
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not save swipe item.')
    } finally {
      setSwipeSaving(false)
    }
  }

  const runVoiceCoach = async (promptText?: string) => {
    const message = (promptText ?? coachPrompt).trim()
    if (!message) return
    setCoachBusy(true)
    try {
      const res = await call<AssistantResponse>('/api/v1/content-drafts/assistant', {
        body: {
          channel,
          draft: posts.length > 0 ? posts : [''],
          draftId,
          messages: [{ content: message, role: 'user' }],
          openComments: openComments && openComments.length > 0 ? openComments : undefined,
        },
        method: 'POST',
      })
      setCoachReply(res)
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Voice Coach could not respond.')
    } finally {
      setCoachBusy(false)
    }
  }

  const deleteSwipe = async (itemId: string) => {
    try {
      await call(`/api/v1/swipe-items/${encodeURIComponent(itemId)}`, { method: 'DELETE' })
      setSwipeItems((prev) => prev.filter((item) => item.id !== itemId))
      toast.success('Removed from Swipe File.')
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not delete swipe item.')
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
      toast.success('Saved rule to Social Set Voice Memory.')
      router.refresh()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not save voice memory rule.')
    } finally {
      setSavingRule(false)
    }
  }

  const applyHook = (text: string) => {
    const current = editor.current
    if (!current || !canEditText) {
      toast.error('Switch to an editable tab to insert this hook.')
      return
    }
    replaceFirstPostText(current, text)
    setModal(null)
    toast.success('Applied hook to post #1 (Cmd/Ctrl+Z to undo).')
  }

  const applyProposedDraft = (proposed: string[]) => {
    const current = editor.current
    if (!current || !canEditText) {
      toast.error('Switch to an editable tab to apply the draft.')
      return
    }
    replaceAllPostsText(current, proposed)
    setModal(null)
    toast.success('Applied suggested draft (Cmd/Ctrl+Z to undo).')
  }

  const scoreTone =
    warnings.length > 0
      ? 'border-warning/35 bg-warning/10 text-warning'
      : tips.length > 0
        ? 'border-border bg-muted/60 text-foreground'
        : 'border-success/35 bg-success/10 text-success'

  const scoreBarColor =
    warnings.length > 0 ? 'bg-warning' : tips.length > 0 ? 'bg-info' : 'bg-success'

  return (
    <div className={cn('mb-4', POST_COLUMN)}>
      <div
        className="rounded-card border border-border bg-[var(--platform-group,var(--card))] px-3 py-2 text-xs"
        data-testid="audience-coach-bar"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            {firstPost.trim() ? (
              <Button
                aria-expanded={expanded}
                className={cn(
                  'inline-flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors',
                  scoreTone
                )}
                onClick={() => setExpanded((prev) => !prev)}
                size={null}
                type="button"
                variant="custom"
              >
                {warnings.length > 0 ? (
                  <WarningCircleIcon aria-hidden className="size-3.5 shrink-0" />
                ) : (
                  <CheckCircleIcon aria-hidden className="size-3.5 shrink-0" />
                )}
                <span>Coach {report.score}/100</span>
                {warnings.length + tips.length > 0 ? (
                  <span className="opacity-75">
                    · {warnings.length + tips.length} note
                    {warnings.length + tips.length === 1 ? '' : 's'}
                  </span>
                ) : null}
              </Button>
            ) : (
              <span className="inline-flex items-center gap-1.5 px-1 text-caption font-medium text-muted-foreground">
                <SparkleIcon aria-hidden className="size-3.5" />
                Audience coach
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1">
            {aiEnabled && canEditText ? (
              <>
                <Button
                  className="h-7 gap-1.5 rounded-md px-2.5 text-xs text-muted-foreground hover:text-foreground"
                  onClick={openHooksModal}
                  size={null}
                  type="button"
                  variant="ghost"
                >
                  <SparkleIcon aria-hidden className="size-3.5" />
                  4-Angle Hooks
                </Button>
                <Button
                  className="h-7 gap-1.5 rounded-md px-2.5 text-xs text-muted-foreground hover:text-foreground"
                  onClick={() => setModal('repurpose')}
                  size={null}
                  type="button"
                  variant="ghost"
                >
                  <LinkSimpleIcon aria-hidden className="size-3.5" />
                  Repurpose URL
                </Button>
                <Button
                  className="h-7 gap-1.5 rounded-md px-2.5 text-xs text-muted-foreground hover:text-foreground"
                  onClick={() => setModal('coach')}
                  size={null}
                  type="button"
                  variant="ghost"
                >
                  <MagicWandIcon aria-hidden className="size-3.5" />
                  Voice Coach
                </Button>
              </>
            ) : null}
            <Button
              className="h-7 gap-1.5 rounded-md px-2.5 text-xs text-muted-foreground hover:text-foreground"
              onClick={openSwipeModal}
              size={null}
              type="button"
              variant="ghost"
            >
              <BookmarkSimpleIcon aria-hidden className="size-3.5" />
              Swipe File
            </Button>
          </div>
        </div>

        {expanded && firstPost.trim() ? (
          <div className="mt-2.5 flex flex-col gap-2.5 border-t border-divider pt-2.5">
            <div className="flex items-center gap-3">
              <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
                <div
                  className={cn(
                    'h-full w-full origin-left rounded-full transition-[transform,background-color] duration-300 motion-reduce:transition-none',
                    scoreBarColor
                  )}
                  style={{
                    transform: `scaleX(${Math.max(4, Math.min(100, report.score)) / 100})`,
                  }}
                />
              </div>
              <span className="text-caption font-medium text-muted-foreground">
                {report.score >= 85
                  ? 'Sharp & authentic'
                  : report.score >= 65
                    ? 'Good — minor polish'
                    : 'Needs de-slopping'}
              </span>
            </div>

            {report.findings.length === 0 ? (
              <div className="flex items-center gap-2 rounded-lg border border-border bg-background/60 px-3 py-2.5 text-success">
                <CheckCircleIcon aria-hidden className="size-3.5 shrink-0" />
                <span>All pre-flight checks passed — no clichés or formatting risks detected.</span>
              </div>
            ) : (
              <ul className="divide-y divide-divider overflow-hidden rounded-lg border border-border bg-background/60">
                {report.findings
                  .filter((f) => !dismissed.includes(channel + f.id))
                  .map((finding) => (
                    <li
                      className="flex flex-wrap items-center justify-between gap-2.5 px-3 py-2.5"
                      key={finding.id}
                    >
                      <div className="flex min-w-0 flex-1 items-start gap-2">
                        {finding.severity === 'warn' ? (
                          <WarningCircleIcon
                            aria-hidden
                            className="mt-0.5 size-3.5 shrink-0 text-warning"
                          />
                        ) : finding.severity === 'good' ? (
                          <CheckCircleIcon
                            aria-hidden
                            className="mt-0.5 size-3.5 shrink-0 text-success"
                          />
                        ) : (
                          <SparkleIcon aria-hidden className="mt-0.5 size-3.5 shrink-0 text-info" />
                        )}
                        <div className="min-w-0">
                          <p
                            className={cn(
                              'font-medium [overflow-wrap:anywhere]',
                              finding.severity === 'warn'
                                ? 'text-warning'
                                : finding.severity === 'good'
                                  ? 'text-success'
                                  : 'text-foreground'
                            )}
                          >
                            {finding.label}
                          </p>
                          <p className="mt-0.5 text-muted-foreground [overflow-wrap:anywhere]">
                            {finding.detail}
                          </p>
                        </div>
                      </div>
                      {finding.severity === 'tip' ? (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={'Dismiss ' + finding.label}
                          onClick={() => setDismissed((d) => [...d, channel + finding.id])}
                        >
                          Dismiss
                        </Button>
                      ) : null}
                      {tools && canEditText && finding.action === 'open-hooks' && aiEnabled ? (
                        <Button size="sm" variant="outline" onClick={() => tools('hook')}>
                          Try 10 openings
                        </Button>
                      ) : null}
                      {finding.action === 'move-link-to-reply' && onMoveLinkToReply ? (
                        <Button
                          className="h-7 px-2.5 text-xs"
                          onClick={onMoveLinkToReply}
                          size={null}
                          type="button"
                          variant="outline"
                        >
                          Move links to an automatic reply
                        </Button>
                      ) : null}
                      {finding.action === 'open-hooks' && aiEnabled && canEditText ? (
                        <Button
                          className="h-7 px-2.5 text-xs"
                          onClick={openHooksModal}
                          size={null}
                          type="button"
                          variant="outline"
                        >
                          Try 4 hooks
                        </Button>
                      ) : null}
                      {finding.action === 'add-visual' && onAddMedia ? (
                        <Button
                          className="h-7 px-2.5 text-xs"
                          onClick={onAddMedia}
                          size={null}
                          type="button"
                          variant="outline"
                        >
                          Add visual
                        </Button>
                      ) : null}
                    </li>
                  ))}
              </ul>
            )}
          </div>
        ) : null}
      </div>

      {modal === 'hooks' ? (
        <Dialog onOpenChange={(open) => !open && setModal(null)} open>
          <DialogContent className="max-h-[85dvh] max-w-xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>4-Angle Hook Generator</DialogTitle>
              <DialogDescription>
                Generate Story, Proof, Contrast, and Tactical opening lines in your Social Set voice
                DNA — never clickbait, never AI slop.
              </DialogDescription>
            </DialogHeader>
            <div className="grid gap-2">
              <Label htmlFor="hook-topic">What did you ship, measure, or learn?</Label>
              <Textarea
                id="hook-topic"
                onChange={(e) => setHookTopic(e.target.value)}
                placeholder="Example: Cut cold-start API latency from 420ms to 38ms by switching Ent edge preloading..."
                rows={3}
                value={hookTopic}
              />
            </div>
            {hooks.length > 0 ? (
              <Group>
                {hooks.map((item, idx) => (
                  <div className="grid gap-2 p-3.5" key={`${item.angle}-${idx}`}>
                    <div className="flex items-center justify-between gap-2">
                      <Badge variant="secondary">{ANGLE_LABELS[item.angle]}</Badge>
                      <Button
                        onClick={() => applyHook(item.hook)}
                        size="sm"
                        type="button"
                        variant="outline"
                      >
                        Use as post #1
                      </Button>
                    </div>
                    <p className="whitespace-pre-wrap text-sm leading-relaxed text-foreground [overflow-wrap:anywhere]">
                      {item.hook}
                    </p>
                    <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">
                      Suggested visual: {item.suggestedVisual}
                    </p>
                  </div>
                ))}
              </Group>
            ) : null}
            <DialogFooter>
              <Button onClick={() => setModal(null)} type="button" variant="outline">
                Close
              </Button>
              <Button disabled={hookBusy} onClick={() => void runHooks()} type="button">
                {hookBusy ? 'Generating…' : 'Generate 4 hooks'}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}

      {modal === 'repurpose' ? (
        <Dialog onOpenChange={(open) => !open && setModal(null)} open>
          <DialogContent className="max-h-[85dvh] max-w-xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>Repurpose URL into Channel Drafts</DialogTitle>
              <DialogDescription>
                Paste a public changelog, release post, or engineering blog URL. Shots fetches only
                public web pages safely and turns facts into grounded posts.
              </DialogDescription>
            </DialogHeader>
            <div className="grid gap-2">
              <Label htmlFor="repurpose-url">Public article or changelog URL</Label>
              <Input
                id="repurpose-url"
                onChange={(e) => setSourceUrl(e.target.value)}
                placeholder="https://example.com/changelog/v2-4"
                type="url"
                value={sourceUrl}
              />
            </div>
            {repurposed ? (
              <div className="grid gap-2.5">
                <p className="text-xs text-muted-foreground">
                  Source:{' '}
                  <span className="font-medium text-foreground">{repurposed.sourceTitle}</span>
                </p>
                {repurposed.posts.map((item, idx) => (
                  <div
                    className="grid gap-1.5 rounded-lg border border-border bg-muted/20 p-3"
                    key={`${item.channel}-${idx}`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <Badge variant="outline">{item.channel}</Badge>
                      <Button
                        onClick={() => applyHook(item.caption)}
                        size="sm"
                        type="button"
                        variant="outline"
                      >
                        Insert into draft
                      </Button>
                    </div>
                    <p className="whitespace-pre-wrap text-sm text-foreground">{item.caption}</p>
                    <p className="text-xs text-muted-foreground">
                      Suggested visual: {item.suggestedVisual}
                    </p>
                  </div>
                ))}
              </div>
            ) : null}
            <DialogFooter>
              <Button onClick={() => setModal(null)} type="button" variant="outline">
                Close
              </Button>
              <Button disabled={repurposeBusy} onClick={() => void runRepurpose()} type="button">
                {repurposeBusy ? 'Fetching & drafting…' : 'Repurpose URL'}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}

      {modal === 'swipe' ? (
        <Dialog onOpenChange={(open) => !open && setModal(null)} open>
          <DialogContent className="max-h-[85dvh] max-w-xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>Swipe File</DialogTitle>
              <DialogDescription>
                Save standout hooks, customer quotes, and proof snippets to reuse when writing.
              </DialogDescription>
            </DialogHeader>
            <div className="grid gap-2 rounded-lg border border-border bg-muted/20 p-3">
              <Label htmlFor="swipe-content">Save a new snippet</Label>
              <Textarea
                id="swipe-content"
                onChange={(e) => setNewSwipeText(e.target.value)}
                placeholder="Paste a hook, customer quote, or takeaway…"
                rows={3}
                value={newSwipeText}
              />
              <Input
                aria-label="Source URL (optional)"
                onChange={(e) => setNewSwipeSource(e.target.value)}
                placeholder="Optional source URL (https://...)"
                type="url"
                value={newSwipeSource}
              />
              <div className="flex justify-end">
                <Button
                  disabled={swipeSaving || !newSwipeText.trim()}
                  onClick={() => void saveSwipe()}
                  size="sm"
                  type="button"
                >
                  {swipeSaving ? 'Saving…' : 'Save snippet'}
                </Button>
              </div>
            </div>
            <div className="grid gap-2">
              {swipeLoading ? (
                <p className="text-xs text-muted-foreground">Loading swipe file…</p>
              ) : swipeItems.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  No swipe items yet. Save your first hook or quote above, or clip one with the
                  Shots browser clipper.
                </p>
              ) : (
                swipeItems.map((item) => (
                  <div className="grid gap-1.5 rounded-lg border border-border p-3" key={item.id}>
                    <p className="whitespace-pre-wrap text-sm text-foreground">{item.content}</p>
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                      <span>
                        {item.platform ? `${item.platform} · ` : ''}
                        {item.authorHandle ? `@${item.authorHandle}` : 'Saved snippet'}
                      </span>
                      <div className="flex items-center gap-1.5">
                        {canEditText ? (
                          <Button
                            onClick={() => applyHook(item.content)}
                            size="sm"
                            type="button"
                            variant="outline"
                          >
                            Insert into draft
                          </Button>
                        ) : null}
                        {canEditText ? (
                          <Button
                            onClick={() => void deleteSwipe(item.id)}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Remove
                          </Button>
                        ) : null}
                      </div>
                    </div>
                  </div>
                ))
              )}
            </div>
            <DialogFooter>
              <Button onClick={() => setModal(null)} type="button" variant="outline">
                Close
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}

      {modal === 'coach' ? (
        <Dialog onOpenChange={(open) => !open && setModal(null)} open>
          <DialogContent className="max-h-[85dvh] max-w-xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>Voice Coach &amp; Review Revisions</DialogTitle>
              <DialogDescription>
                Ask for direct draft rewrites, resolve open reviewer comments, or capture reusable
                rules into your Social Set Voice Memory.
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
                De-slop &amp; tighten
              </Button>
              <Button
                disabled={coachBusy}
                onClick={() =>
                  void runVoiceCoach(
                    'Address all open review comments and propose an updated draft ready to apply.'
                  )
                }
                size="sm"
                type="button"
                variant="outline"
              >
                Address open comments
              </Button>
            </div>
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
            {coachReply ? (
              <div className="grid gap-3 rounded-lg border border-border bg-muted/20 p-3">
                <p className="whitespace-pre-wrap text-sm text-foreground">{coachReply.reply}</p>
                {coachReply.proposedDraft && coachReply.proposedDraft.length > 0 ? (
                  <div className="grid gap-2 rounded-md border border-border bg-background p-2.5">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-medium text-foreground">Proposed draft</span>
                      <Button
                        onClick={() => applyProposedDraft(coachReply.proposedDraft ?? [])}
                        size="sm"
                        type="button"
                      >
                        Apply to draft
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
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-success/30 bg-success/10 p-2.5">
                    <div className="min-w-0 flex-1">
                      <p className="text-xs font-medium text-success">Voice Memory suggestion</p>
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
              <Button onClick={() => setModal(null)} type="button" variant="outline">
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
      ) : null}
    </div>
  )
})
