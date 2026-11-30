'use client'

import {
  ArrowClockwiseIcon,
  CheckCircleIcon,
  DownloadSimpleIcon,
  SparkleIcon,
  TextTIcon,
  WarningCircleIcon,
} from '@phosphor-icons/react/dist/ssr'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import Link from 'next/link'
import * as React from 'react'
import { toast } from 'sonner'
import { useCardState } from '@/components/assistant/assistant-store'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import {
  aspectForThumbnailChannel,
  ESTIMATED_THUMBNAIL_BATCH_CREDITS,
  ESTIMATED_THUMBNAIL_CREDITS,
  THUMBNAIL_ASPECT_OPTIONS,
  THUMBNAIL_DIRECTIONS,
  type StoredCover,
  type ThumbnailAspect,
  type ThumbnailChannel,
  type ThumbnailDirection,
  type ThumbnailHeadlinePosition,
  type ThumbnailVariantResult,
} from '@/lib/ai/images/video-thumbnail-shared'
import type { AssistantVideoCoverSelection } from '@/lib/assistant/ability'
import { formatBytes } from '@/lib/image-tools/format'
import { useTRPC, useTRPCClient } from '@/lib/trpc/react'
import { cn } from '@/lib/utils'

export type AiCoverSelection = AssistantVideoCoverSelection

export type AiThumbnailsAvailability = {
  enabled: boolean
  loaded: boolean
  paid: boolean | null
}

type DirectionSlotState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { aspect: ThumbnailAspect; status: 'ready'; variant: ThumbnailVariantResult }

type PersistedCoverCardState = {
  selectedDirection: ThumbnailDirection | null
  showHeadlineByDirection: Record<ThumbnailDirection, boolean>
  slots: Record<ThumbnailDirection, DirectionSlotState>
}

const EMPTY_CARD_STATE: PersistedCoverCardState = {
  selectedDirection: null,
  showHeadlineByDirection: {
    'bold-hook': true,
    'minimal-studio': true,
    spotlight: true,
  },
  slots: {
    'bold-hook': { status: 'idle' },
    'minimal-studio': { status: 'idle' },
    spotlight: { status: 'idle' },
  },
}

function aspectClassFor(aspect: ThumbnailAspect): string {
  switch (aspect) {
    case '9:16':
      return 'aspect-[9/16]'
    case '2:3':
      return 'aspect-[2/3]'
    case '1:1':
      return 'aspect-square'
    default:
      return 'aspect-video'
  }
}

function isQuotaError(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const candidate = error as {
    data?: { code?: string; platformCode?: string }
    message?: string
  }
  return (
    candidate.data?.platformCode === 'workspace_quota_exceeded' ||
    (typeof candidate.message === 'string' &&
      candidate.message.toLowerCase().includes('ai:credits:monthly'))
  )
}

function errorMessageOf(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) return error.message
  return fallback
}

/** Shared cached availability hook so multiple cover triggers share one query. */
export function useAiThumbnailsAvailability(enabled = true): AiThumbnailsAvailability {
  const trpc = useTRPC()
  const statusQuery = useQuery(
    trpc.editorAi.status.queryOptions(undefined, {
      enabled,
      retry: false,
      staleTime: 60_000,
    })
  )
  const billingQuery = useQuery(
    trpc.billing.summary.queryOptions(undefined, {
      enabled,
      retry: false,
      staleTime: 30_000,
    })
  )

  if (!enabled) {
    return { enabled: false, loaded: false, paid: null }
  }

  const loaded = statusQuery.isFetched && (billingQuery.isFetched || billingQuery.isError)
  const thumbnailsEnabled = statusQuery.data?.thumbnails ?? false
  const paid: boolean | null =
    billingQuery.data !== undefined
      ? billingQuery.data.paid
      : thumbnailsEnabled
        ? true
        : null

  return {
    enabled: thumbnailsEnabled,
    loaded,
    paid,
  }
}

/**
 * Inline 3-variant Gemini video cover generator panel rendered directly inside
 * Shots' unified app-wide Assistant thread (dock or bar). Uses `useCardState`
 * so hiding/reopening the Assistant preserves generated variants and credits.
 */
export function AiCoverPanel({
  autoGenerate = false,
  channel,
  defaultAspect,
  defaultHeadline = '',
  defaultHeadlinePosition = 'bottom',
  defaultStyleNotes = '',
  defaultSubject = '',
  onSelectCover,
  referenceFrameDataUri,
  sourceAssetId,
  stateKey,
}: {
  autoGenerate?: boolean
  channel: ThumbnailChannel
  defaultAspect?: ThumbnailAspect
  defaultHeadline?: string
  defaultHeadlinePosition?: ThumbnailHeadlinePosition
  defaultStyleNotes?: string
  defaultSubject?: string
  onSelectCover?: (selection: AiCoverSelection) => void
  referenceFrameDataUri?: string | null
  sourceAssetId?: string | null
  stateKey: string
}) {
  const trpc = useTRPC()
  const trpcClient = useTRPCClient()
  const queryClient = useQueryClient()

  type CoverFormDraft = {
    aspect: ThumbnailAspect
    brandKitId: string
    headline: string
    headlinePosition: ThumbnailHeadlinePosition
    styleNotes: string
    subject: string
    useReference: boolean
  }

  const [form, setForm] = useCardState<CoverFormDraft>(`${stateKey}:form`, {
    aspect: defaultAspect ?? aspectForThumbnailChannel(channel),
    brandKitId: 'none',
    headline: defaultHeadline.slice(0, 60),
    headlinePosition: defaultHeadlinePosition,
    styleNotes: defaultStyleNotes.slice(0, 300),
    subject: defaultSubject.slice(0, 300),
    useReference: Boolean(referenceFrameDataUri),
  })
  const { aspect, brandKitId, headline, headlinePosition, styleNotes, subject, useReference } = form
  const setSubject = (next: string) => setForm((prev) => ({ ...prev, subject: next }))
  const setHeadline = (next: string) => setForm((prev) => ({ ...prev, headline: next }))
  const setHeadlinePosition = (next: ThumbnailHeadlinePosition) =>
    setForm((prev) => ({ ...prev, headlinePosition: next }))
  const setStyleNotes = (next: string) => setForm((prev) => ({ ...prev, styleNotes: next }))
  const setAspect = (next: ThumbnailAspect) => setForm((prev) => ({ ...prev, aspect: next }))
  const setUseReference = (next: boolean) => setForm((prev) => ({ ...prev, useReference: next }))
  const setBrandKitId = (next: string) => setForm((prev) => ({ ...prev, brandKitId: next }))

  const [autoRan, setAutoRan] = useCardState<boolean>(`${stateKey}:autoRan`, false)

  const [cardState, setCardState] = useCardState<PersistedCoverCardState>(
    `${stateKey}:covers`,
    EMPTY_CARD_STATE
  )
  const { selectedDirection, showHeadlineByDirection, slots } = cardState

  const [balanceUpdated, setBalanceUpdated] = React.useState(false)
  const [batchError, setBatchError] = React.useState<string | null>(null)
  const [quotaBlocked, setQuotaBlocked] = React.useState(false)
  const [runningBatch, setRunningBatch] = React.useState(false)
  const [appliedAssetId, setAppliedAssetId] = React.useState<string | null>(null)

  const runningBatchRef = React.useRef(false)
  const generationIdRef = React.useRef(0)

  const billingQuery = useQuery(
    trpc.billing.summary.queryOptions(undefined, {
      staleTime: 30_000,
    })
  )
  const brandKitsQuery = useQuery(
    trpc.brandKit.list.queryOptions(undefined, {
      staleTime: 60_000,
    })
  )

  const creditsLeft = billingQuery.data
    ? billingQuery.data.credits.left + billingQuery.data.creditBalance
    : null
  const paidPlan = billingQuery.data?.paid ?? true
  const brandKits = React.useMemo(
    () => (brandKitsQuery.data?.brandKits ?? []).map((kit) => ({ id: kit.id, name: kit.name })),
    [brandKitsQuery.data]
  )

  const refreshBilling = React.useCallback(async () => {
    await queryClient.invalidateQueries({
      queryKey: trpc.billing.summary.queryKey(),
    })
  }, [queryClient, trpc.billing.summary])

  const lowCredits = creditsLeft !== null && creditsLeft < ESTIMATED_THUMBNAIL_BATCH_CREDITS
  const anySlotLoading = THUMBNAIL_DIRECTIONS.some((dir) => slots[dir.id].status === 'loading')
  const busy = runningBatch || anySlotLoading

  const buildDirectionInput = React.useCallback(
    (direction: ThumbnailDirection) => ({
      aspect,
      brandKitId: brandKitId !== 'none' ? brandKitId : undefined,
      channel,
      direction,
      headline: headline.trim() || undefined,
      headlinePosition,
      reference:
        useReference && referenceFrameDataUri
          ? ({ dataUri: referenceFrameDataUri, kind: 'frame' } as const)
          : undefined,
      sourceAssetId: sourceAssetId ?? undefined,
      styleNotes: styleNotes.trim() || undefined,
      subject: subject.trim(),
    }),
    [
      aspect,
      brandKitId,
      channel,
      headline,
      headlinePosition,
      referenceFrameDataUri,
      sourceAssetId,
      styleNotes,
      subject,
      useReference,
    ]
  )

  const runSingleDirection = React.useCallback(
    async (direction: ThumbnailDirection, runId: number, requestedAspect: ThumbnailAspect) => {
      const input = buildDirectionInput(direction)
      setCardState((prev) => ({
        ...prev,
        slots: { ...prev.slots, [direction]: { status: 'loading' } },
      }))
      try {
        const variant = await trpcClient.editorAi.generateThumbnailDirection.mutate(input)
        if (generationIdRef.current !== runId) return false
        setCardState((prev) => ({
          selectedDirection: prev.selectedDirection ?? direction,
          showHeadlineByDirection: {
            ...prev.showHeadlineByDirection,
            [direction]: Boolean(variant.headline),
          },
          slots: {
            ...prev.slots,
            [direction]: { aspect: requestedAspect, status: 'ready', variant },
          },
        }))
        return true
      } catch (error) {
        if (generationIdRef.current !== runId) return false
        const message = isQuotaError(error)
          ? 'Not enough AI credits left for this variant.'
          : errorMessageOf(error, 'Could not generate this variant.')
        setCardState((prev) => ({
          ...prev,
          slots: { ...prev.slots, [direction]: { message, status: 'error' } },
        }))
        return false
      }
    },
    [buildDirectionInput, setCardState, trpcClient]
  )

  const handleGenerateBatch = React.useCallback(async () => {
    if (runningBatchRef.current || anySlotLoading) return
    const trimmedSubject = subject.trim()
    if (trimmedSubject.length < 3) {
      toast.error('Describe what the video is about (at least 3 characters).')
      return
    }
    runningBatchRef.current = true
    const runId = ++generationIdRef.current
    const requestedAspect = aspect

    setRunningBatch(true)
    setBatchError(null)
    setQuotaBlocked(false)
    setBalanceUpdated(false)
    setAppliedAssetId(null)

    try {
      const batch = await trpcClient.editorAi.startThumbnailBatch.mutate({
        channel,
        subject: trimmedSubject,
      })
      if (generationIdRef.current !== runId) return

      setCardState((prev) => ({
        ...prev,
        selectedDirection: null,
        slots: {
          'bold-hook': { status: 'loading' },
          'minimal-studio': { status: 'loading' },
          spotlight: { status: 'loading' },
        },
      }))

      const results = await Promise.allSettled(
        batch.directions.map((direction) => runSingleDirection(direction, runId, requestedAspect))
      )
      if (generationIdRef.current !== runId) return

      const succeeded = results.filter(
        (result) => result.status === 'fulfilled' && result.value === true
      ).length
      if (succeeded === 0) {
        setBatchError('None of the 3 variants could be generated. Adjust the prompt and retry.')
      }
      await refreshBilling()
      if (generationIdRef.current === runId) {
        setBalanceUpdated(true)
      }
    } catch (error) {
      if (generationIdRef.current !== runId) return
      if (isQuotaError(error)) {
        setQuotaBlocked(true)
        setBatchError(
          `Generating 3 covers needs about ${ESTIMATED_THUMBNAIL_BATCH_CREDITS} AI credits${creditsLeft !== null ? ` (${creditsLeft} left)` : ''}.`
        )
      } else {
        setBatchError(errorMessageOf(error, 'Could not start AI cover generation.'))
      }
      await refreshBilling()
    } finally {
      if (generationIdRef.current === runId) {
        setRunningBatch(false)
      }
      runningBatchRef.current = false
    }
  }, [
    anySlotLoading,
    aspect,
    channel,
    creditsLeft,
    refreshBilling,
    runSingleDirection,
    setCardState,
    subject,
    trpcClient,
  ])

  const hasAnyResults = THUMBNAIL_DIRECTIONS.some((item) => slots[item.id].status === 'ready')

  React.useEffect(() => {
    if (!autoGenerate || autoRan || !billingQuery.isFetched || hasAnyResults || busy) return
    if (subject.trim().length < 3 || !paidPlan || lowCredits) return
    setAutoRan(true)
    void handleGenerateBatch()
  }, [
    autoGenerate,
    autoRan,
    billingQuery.isFetched,
    busy,
    handleGenerateBatch,
    hasAnyResults,
    lowCredits,
    paidPlan,
    setAutoRan,
    subject,
  ])

  const handleRetryDirection = React.useCallback(
    async (direction: ThumbnailDirection) => {
      if (runningBatchRef.current) return
      const runId = generationIdRef.current
      const requestedAspect = aspect
      setBalanceUpdated(false)
      await runSingleDirection(direction, runId, requestedAspect)
      await refreshBilling()
      if (generationIdRef.current === runId) {
        setBalanceUpdated(true)
      }
    },
    [aspect, refreshBilling, runSingleDirection]
  )

  const activeCoverFor = React.useCallback(
    (direction: ThumbnailDirection): { aspect: ThumbnailAspect; cover: StoredCover } | null => {
      const slot = slots[direction]
      if (slot.status !== 'ready') return null
      const cover =
        showHeadlineByDirection[direction] && slot.variant.headline
          ? slot.variant.headline
          : slot.variant.plain
      return { aspect: slot.aspect, cover }
    },
    [showHeadlineByDirection, slots]
  )

  const handleApplySelected = React.useCallback(() => {
    if (!selectedDirection || !onSelectCover) return
    const active = activeCoverFor(selectedDirection)
    if (!active) return
    onSelectCover({
      aspect: active.aspect,
      assetId: active.cover.assetId,
      bytes: active.cover.bytes,
      direction: selectedDirection,
      height: active.cover.height,
      previewUrl: `/api/v1/assets/${active.cover.assetId}/content`,
      width: active.cover.width,
    })
    setAppliedAssetId(active.cover.assetId)
  }, [activeCoverFor, onSelectCover, selectedDirection])

  return (
    <div className="w-full space-y-3 p-3">
      {/* Compact badges row */}
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <div className="flex items-center gap-1.5">
          <Badge className="capitalize" variant="secondary">
            {channel} · {aspect}
          </Badge>
          <Badge variant="outline">~{ESTIMATED_THUMBNAIL_BATCH_CREDITS} AI credits</Badge>
        </div>
        {creditsLeft !== null ? (
          <span className="text-[11px] text-muted-foreground">
            {balanceUpdated ? 'Updated: ' : ''}
            <strong className="font-semibold text-foreground">
              {creditsLeft.toLocaleString('en-US')} left
            </strong>
          </span>
        ) : null}
      </div>

      {!paidPlan ? (
        <Alert>
          <WarningCircleIcon className="size-4" />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <span>AI video covers are available on paid workspace plans.</span>
            <Link className="font-medium text-primary underline" href="/settings/billing">
              View Billing
            </Link>
          </AlertDescription>
        </Alert>
      ) : null}

      {paidPlan && (lowCredits || quotaBlocked) ? (
        <Alert>
          <WarningCircleIcon className="size-4" />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <span>
              Generating 3 covers needs about {ESTIMATED_THUMBNAIL_BATCH_CREDITS} AI credits
              {creditsLeft !== null ? ` (${creditsLeft.toLocaleString('en-US')} left)` : ''}.
            </span>
            <Link className="font-medium text-primary underline" href="/settings/billing">
              Add credits
            </Link>
          </AlertDescription>
        </Alert>
      ) : null}

      {batchError && !quotaBlocked ? (
        <Alert variant="destructive">
          <WarningCircleIcon className="size-4" />
          <AlertDescription className="text-xs">{batchError}</AlertDescription>
        </Alert>
      ) : null}

      {/* Compact inline controls */}
      <div className="grid gap-2.5 rounded-lg border border-foreground/[0.08] bg-foreground/[0.02] p-2.5">
        <div className="grid gap-1">
          <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-subject`}>
            Video subject &amp; visual focus
          </Label>
          <Input
            className="h-8 text-xs"
            disabled={busy}
            id={`${stateKey}-subject`}
            maxLength={300}
            onChange={(event) => setSubject(event.target.value)}
            placeholder="e.g. Launch demo showing multi-platform video publishing"
            value={subject}
          />
        </div>

        <div className="grid gap-2 sm:grid-cols-3">
          <div className="grid gap-1 sm:col-span-2">
            <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-headline`}>
              Headline overlay (exact text)
            </Label>
            <Input
              className="h-8 text-xs"
              disabled={busy}
              id={`${stateKey}-headline`}
              maxLength={60}
              onChange={(event) => setHeadline(event.target.value)}
              placeholder="Optional, e.g. Ship Videos 10x Faster"
              value={headline}
            />
          </div>
          <div className="grid gap-1">
            <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-position`}>
              Placement
            </Label>
            <Select
              disabled={busy || !headline.trim()}
              onValueChange={(value) => setHeadlinePosition(value as ThumbnailHeadlinePosition)}
              value={headlinePosition}
            >
              <SelectTrigger className="h-8 text-xs" id={`${stateKey}-position`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="top">Top</SelectItem>
                <SelectItem value="center">Center</SelectItem>
                <SelectItem value="bottom">Bottom</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="grid gap-2 sm:grid-cols-2">
          <div className="grid gap-1">
            <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-aspect`}>
              Aspect ratio
            </Label>
            <Select
              disabled={busy}
              onValueChange={(value) => setAspect(value as ThumbnailAspect)}
              value={aspect}
            >
              <SelectTrigger className="h-8 text-xs" id={`${stateKey}-aspect`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {THUMBNAIL_ASPECT_OPTIONS.map((option) => (
                  <SelectItem key={option.aspect} value={option.aspect}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1">
            <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-brand`}>
              Brand Kit
            </Label>
            <Select disabled={busy} onValueChange={setBrandKitId} value={brandKitId}>
              <SelectTrigger className="h-8 text-xs" id={`${stateKey}-brand`}>
                <SelectValue placeholder="Auto palette" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">Auto palette</SelectItem>
                {brandKits.map((kit) => (
                  <SelectItem key={kit.id} value={kit.id}>
                    {kit.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="grid gap-1">
          <Label className="text-[11px] font-medium" htmlFor={`${stateKey}-notes`}>
            Style notes (optional)
          </Label>
          <Textarea
            className="min-h-[44px] resize-none text-xs"
            disabled={busy}
            id={`${stateKey}-notes`}
            maxLength={300}
            onChange={(event) => setStyleNotes(event.target.value)}
            placeholder="Dark studio backdrop, crisp indigo rim light, high contrast"
            rows={2}
            value={styleNotes}
          />
        </div>

        {referenceFrameDataUri ? (
          <div className="flex items-center justify-between gap-2 rounded-md border border-foreground/[0.08] bg-background/80 px-2.5 py-1.5">
            <div className="flex items-center gap-2">
              <img
                alt="Video frame reference"
                className="h-8 w-12 rounded border border-border/60 object-cover"
                src={referenceFrameDataUri}
              />
              <span className="text-[11px] font-medium text-foreground">
                Ground in video frame
              </span>
            </div>
            <Switch
              aria-label="Use video frame as visual reference"
              checked={useReference}
              disabled={busy}
              onCheckedChange={setUseReference}
            />
          </div>
        ) : null}
      </div>

      {/* 3-variant gallery */}
      <div className="grid gap-2.5">
        {THUMBNAIL_DIRECTIONS.map((direction) => {
          const slot = slots[direction.id]
          const isSelected = selectedDirection === direction.id
          const active = activeCoverFor(direction.id)
          const activeCover = active?.cover ?? null
          const cardAspect = slot.status === 'ready' ? slot.aspect : aspect
          const hasHeadlineVariant = slot.status === 'ready' && Boolean(slot.variant.headline)
          const showingHeadline = showHeadlineByDirection[direction.id] && hasHeadlineVariant

          return (
            <div
              className={cn(
                'overflow-hidden rounded-lg border bg-card transition-all',
                isSelected
                  ? 'border-primary ring-2 ring-primary/25'
                  : 'border-foreground/[0.1] hover:border-foreground/30'
              )}
              key={direction.id}
            >
              <div
                className={cn(
                  'relative max-h-52 w-full overflow-hidden bg-muted/40',
                  aspectClassFor(cardAspect)
                )}
              >
                {slot.status === 'idle' ? (
                  <div className="flex h-full flex-col items-center justify-center gap-1 p-3 text-center">
                    <SparkleIcon className="size-4 text-muted-foreground/60" />
                    <span className="text-xs font-medium text-foreground">{direction.label}</span>
                    <span className="text-[11px] leading-snug text-muted-foreground">
                      {direction.description}
                    </span>
                  </div>
                ) : null}

                {slot.status === 'loading' ? (
                  <div className="relative h-full w-full">
                    <Skeleton className="h-full w-full rounded-none" />
                    <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-background/90 to-transparent p-2 text-[11px] font-medium text-muted-foreground">
                      Rendering {direction.label}…
                    </div>
                  </div>
                ) : null}

                {slot.status === 'error' ? (
                  <div className="flex h-full flex-col items-center justify-center gap-1.5 p-3 text-center">
                    <WarningCircleIcon className="size-4 text-destructive" />
                    <p className="text-[11px] text-muted-foreground">{slot.message}</p>
                    <Button
                      className="h-7 text-xs"
                      disabled={busy}
                      onClick={() => void handleRetryDirection(direction.id)}
                      size="sm"
                      type="button"
                      variant="outline"
                    >
                      <ArrowClockwiseIcon className="mr-1 size-3" />
                      Retry (~{ESTIMATED_THUMBNAIL_CREDITS} cr)
                    </Button>
                  </div>
                ) : null}

                {slot.status === 'ready' && activeCover ? (
                  <Button
                    aria-label={`Select ${direction.label} cover`}
                    aria-pressed={isSelected}
                    className="relative block h-full w-full p-0"
                    onClick={() =>
                      setCardState((prev) => ({ ...prev, selectedDirection: direction.id }))
                    }
                    size={null}
                    type="button"
                    variant="custom"
                  >
                    <img
                      alt={`${direction.label} video cover`}
                      className="h-full w-full object-cover"
                      src={`/api/v1/assets/${activeCover.assetId}/content`}
                    />
                    {isSelected ? (
                      <span className="absolute top-2 right-2 flex items-center gap-1 rounded-full bg-primary px-2 py-0.5 text-[10px] font-medium text-primary-foreground shadow">
                        <CheckCircleIcon className="size-3" weight="fill" />
                        Selected
                      </span>
                    ) : null}
                  </Button>
                ) : null}
              </div>

              <div className="flex items-center justify-between gap-2 border-t border-foreground/[0.08] px-2.5 py-1.5">
                <div className="min-w-0">
                  <div className="truncate text-xs font-semibold text-foreground">
                    {direction.label}
                  </div>
                  {activeCover ? (
                    <div className="text-[10px] text-muted-foreground">
                      {activeCover.width}×{activeCover.height} · {formatBytes(activeCover.bytes)}
                    </div>
                  ) : null}
                </div>

                {slot.status === 'ready' && activeCover ? (
                  <div className="flex shrink-0 items-center gap-1.5">
                    {hasHeadlineVariant ? (
                      <Button
                        className="h-6 px-2 text-[11px]"
                        onClick={() =>
                          setCardState((prev) => ({
                            ...prev,
                            showHeadlineByDirection: {
                              ...prev.showHeadlineByDirection,
                              [direction.id]: !prev.showHeadlineByDirection[direction.id],
                            },
                          }))
                        }
                        size="sm"
                        type="button"
                        variant={showingHeadline ? 'secondary' : 'outline'}
                      >
                        <TextTIcon className="mr-1 size-3" />
                        {showingHeadline ? 'Text on' : 'Text off'}
                      </Button>
                    ) : null}
                    <a
                      className="inline-flex items-center gap-1 rounded border border-foreground/15 px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground hover:text-foreground"
                      download={`ai-cover-${direction.id}.jpg`}
                      href={`/api/v1/assets/${activeCover.assetId}/content`}
                    >
                      <DownloadSimpleIcon className="size-3" />
                      JPEG
                    </a>
                  </div>
                ) : null}
              </div>
            </div>
          )
        })}
      </div>

      {/* Actions footer */}
      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
        <Button
          className="h-8 text-xs"
          disabled={busy || !paidPlan || lowCredits}
          onClick={() => void handleGenerateBatch()}
          size="sm"
          type="button"
          variant={hasAnyResults ? 'outline' : 'default'}
        >
          {runningBatch ? (
            <>
              <ArrowClockwiseIcon className="mr-1.5 size-3.5 animate-spin" />
              Generating 3…
            </>
          ) : (
            <>
              <SparkleIcon className="mr-1.5 size-3.5" weight="duotone" />
              {hasAnyResults
                ? `Regenerate (~${ESTIMATED_THUMBNAIL_BATCH_CREDITS} cr)`
                : `Generate 3 covers (~${ESTIMATED_THUMBNAIL_BATCH_CREDITS} cr)`}
            </>
          )}
        </Button>

        {hasAnyResults && onSelectCover ? (
          <Button
            className="h-8 text-xs"
            disabled={!selectedDirection || busy}
            onClick={handleApplySelected}
            size="sm"
            type="button"
          >
            <CheckCircleIcon className="mr-1.5 size-3.5" />
            {appliedAssetId ? 'Applied cover' : 'Use selected cover'}
          </Button>
        ) : hasAnyResults ? (
          <span className="text-[11px] text-emerald-600 dark:text-emerald-400">
            Saved to workspace Library
          </span>
        ) : null}
      </div>
    </div>
  )
}
