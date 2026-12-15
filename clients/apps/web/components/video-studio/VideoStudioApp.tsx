'use client'

import * as React from 'react'
import Link from 'next/link'
import { useRouter } from 'next/navigation'
import { ArrowClockwiseIcon } from '@phosphor-icons/react/dist/ssr/ArrowClockwise'
import { ArrowLeftIcon } from '@phosphor-icons/react/dist/ssr/ArrowLeft'
import { CameraIcon } from '@phosphor-icons/react/dist/ssr/Camera'
import { ClosedCaptioningIcon } from '@phosphor-icons/react/dist/ssr/ClosedCaptioning'
import { DownloadSimpleIcon } from '@phosphor-icons/react/dist/ssr/DownloadSimple'
import { FilmSlateIcon } from '@phosphor-icons/react/dist/ssr/FilmSlate'
import { FloppyDiskIcon } from '@phosphor-icons/react/dist/ssr/FloppyDisk'
import { PaperPlaneTiltIcon } from '@phosphor-icons/react/dist/ssr/PaperPlaneTilt'
import { PlayIcon } from '@phosphor-icons/react/dist/ssr/Play'
import { ScissorsIcon } from '@phosphor-icons/react/dist/ssr/Scissors'
import { ShareNetworkIcon } from '@phosphor-icons/react/dist/ssr/ShareNetwork'
import { SlidersHorizontalIcon } from '@phosphor-icons/react/dist/ssr/SlidersHorizontal'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { StopIcon } from '@phosphor-icons/react/dist/ssr/Stop'
import { WaveformIcon } from '@phosphor-icons/react/dist/ssr/Waveform'
import { toast } from 'sonner'
import {
  openAssistant,
  pushAssistantEntry,
} from '@/components/assistant/assistant-store'
import {
  type AiCoverSelection,
  useAiThumbnailsAvailability,
} from '@/components/video-studio/AiCoverStudio'
import { useVideoStudioAbility } from '@/components/video-studio/useVideoStudioAbility'
import {
  aspectForThumbnailChannel,
  ESTIMATED_THUMBNAIL_BATCH_CREDITS,
  isThumbnailChannel,
  type ThumbnailAspect,
  type ThumbnailChannel,
} from '@/lib/ai/images/video-thumbnail-shared'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { FileDropZone } from '@/components/ui/file-drop-zone'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Slider } from '@/components/ui/slider'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  DEFAULT_CAPTION_STYLE,
  type CaptionItem,
  type CaptionStyle,
} from '@/lib/animation/motion-schema'
import { draftsApi } from '@/lib/content-drafts/client'
import { downloadBlob } from '@/lib/image-tools/download'
import { formatBytes } from '@/lib/image-tools/format'
import { draftAssetNode } from '@/lib/platform/asset-handoff'
import { useTRPCClient } from '@/lib/trpc/react'
import { probeVideo } from '@/lib/video-compression/compress'
import { formatDuration, type VideoInfo } from '@/lib/video-compression/settings'
import {
  createBatchTasks,
  runVideoBatch,
  type BatchVariantTask,
} from '@/lib/video-studio/batch-runner'
import {
  getVideoPlacement,
  type AspectPresetId,
  type SourceVideoFacts,
  type VideoPlacementId,
} from '@/lib/video-studio/compatibility'
import {
  extractVideoFrameAt,
  processVideoVariant,
  type ProcessedVideoOutput,
} from '@/lib/video-studio/ffmpeg-processor'
import {
  createDefaultRecipe,
  resolveOutputDimensions,
  type BrandTreatment,
  type ClipSegment,
  type ReframeMode,
  type VideoEditRecipe,
} from '@/lib/video-studio/recipe'
import {
  formatSrt,
  formatVtt,
  remapCaptionsForSegments,
  validateNativeCaptionsForChannel,
  type CaptionTranslation,
} from '@/lib/video-studio/subtitles'
import { safeAssetFileName, saveExportToWorkspace } from '@/lib/workspace/save-export'
import {
  draftChannelSchema,
  type DraftChannel,
  type PlatformVersion,
  type VersionOptions,
} from '@/lib/write/document'
import { CaptionsAndClipsPanel, type RepurposeClipDraft } from './CaptionsAndClipsPanel'
import { DestinationMatrixPanel } from './DestinationMatrixPanel'

export interface VideoStudioAppProps {
  canEdit: boolean
  canStartPost: boolean
  initialAssetId?: string
  initialDraftId?: string
}

function mbLabel(bytes: number): string {
  return formatBytes(bytes)
}

function baseNameOf(name: string): string {
  const idx = name.lastIndexOf('.')
  return (idx > 0 ? name.slice(0, idx) : name) || 'video'
}

/**
 * Shots Video Studio — destination-aware video preparation, editing, captions,
 * repurposing, library saving, and per-platform Write Composer handoff.
 */
export function VideoStudioApp({
  canEdit,
  canStartPost,
  initialAssetId,
  initialDraftId,
}: VideoStudioAppProps) {
  const router = useRouter()
  const trpcClient = useTRPCClient()

  // Source video (preserved untouched — never mutated).
  const [sourceFile, setSourceFile] = React.useState<File | null>(null)
  const [sourceAssetId, setSourceAssetId] = React.useState<string | undefined>(initialAssetId)
  const [sourceUrl, setSourceUrl] = React.useState<string | null>(null)
  const [probing, setProbing] = React.useState(false)
  const [videoInfo, setVideoInfo] = React.useState<VideoInfo | null>(null)
  const [currentTimeSec, setCurrentTimeSec] = React.useState(0)
  const videoRef = React.useRef<HTMLVideoElement | null>(null)

  // Selected destinations (defaults to popular cross-platform set).
  const [selectedPlacements, setSelectedPlacements] = React.useState<VideoPlacementId[]>([
    'instagram-reel',
    'linkedin',
    'youtube-video',
  ])

  // Core edit recipe (applied explicitly; never silently crops/trims/mutes).
  const [recipe, setRecipe] = React.useState<VideoEditRecipe>(() => createDefaultRecipe())
  const [extraAudioFile, setExtraAudioFile] = React.useState<File | null>(null)

  // Brand Kit treatment.
  const [brand, setBrand] = React.useState<BrandTreatment>({
    enabled: false,
    brandName: '',
    logoPosition: 'top-right',
    logoOpacity: 0.85,
    overlayText: '',
    accentColor: '#2563eb',
    introCard: {
      enabled: false,
      title: '',
      subtitle: '',
      durationMs: 2_000,
      backgroundColor: '#111827',
      textColor: '#ffffff',
    },
    outroCard: {
      enabled: false,
      title: '',
      subtitle: '',
      durationMs: 2_000,
      backgroundColor: '#111827',
      textColor: '#ffffff',
    },
  })

  // Cover / thumbnail capture (retains savedAssetId so re-saves never duplicate uploads).
  const [capturedCover, setCapturedCover] = React.useState<{
    blob: Blob
    url: string
    timestampMs: number
    width: number
    height: number
    savedAssetId?: string
  } | null>(null)

  // Per-aspect Gemini AI covers (keyed by aspect so YouTube 16:9, Reels 9:16, Pinterest 2:3 each match).
  const [aiCoversByAspect, setAiCoversByAspect] = React.useState<
    Partial<Record<ThumbnailAspect, AiCoverSelection>>
  >({})
  const [derivingCrops, setDerivingCrops] = React.useState(false)
  const aiThumbnails = useAiThumbnailsAvailability()

  // Captions, translations, and repurposing short clips.
  const [captions, setCaptions] = React.useState<CaptionItem[]>([])
  const [captionStyle, setCaptionStyle] = React.useState<CaptionStyle>(DEFAULT_CAPTION_STYLE)
  const [translations, setTranslations] = React.useState<CaptionTranslation[]>([])
  const [clips, setClips] = React.useState<RepurposeClipDraft[]>([])

  // Batch execution state & output cache (for reusing completed work).
  const [batchTasks, setBatchTasks] = React.useState<BatchVariantTask[]>([])
  const [batchOutputs, setBatchOutputs] = React.useState<Map<string, ProcessedVideoOutput>>(
    () => new Map()
  )
  const [outputPreviewUrls, setOutputPreviewUrls] = React.useState<Map<string, string>>(
    () => new Map()
  )
  const completedCacheRef = React.useRef<Map<string, ProcessedVideoOutput>>(new Map())
  const batchAbortRef = React.useRef<AbortController | null>(null)
  const probeRunRef = React.useRef(0)
  const mountedRef = React.useRef(true)
  const [batchRunning, setBatchRunning] = React.useState(false)
  const [savingAll, setSavingAll] = React.useState(false)
  const [sendingToWrite, setSendingToWrite] = React.useState(false)

  // Track active object URLs in refs so each lifecycle revokes cleanly on unmount without cross-revocation.
  const sourceUrlRef = React.useRef<string | null>(null)
  const coverUrlRef = React.useRef<string | null>(null)
  const outputPreviewUrlsRef = React.useRef<Map<string, string>>(new Map())
  sourceUrlRef.current = sourceUrl
  coverUrlRef.current = capturedCover?.url ?? null
  outputPreviewUrlsRef.current = outputPreviewUrls

  React.useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      probeRunRef.current += 1
      batchAbortRef.current?.abort()
      batchAbortRef.current = null
      if (sourceUrlRef.current) URL.revokeObjectURL(sourceUrlRef.current)
      if (coverUrlRef.current) URL.revokeObjectURL(coverUrlRef.current)
      for (const url of outputPreviewUrlsRef.current.values()) {
        URL.revokeObjectURL(url)
      }
    }
  }, [])

  // Load workspace video asset when opened with ?assetId=...
  React.useEffect(() => {
    if (!initialAssetId || sourceFile) return
    const controller = new AbortController()
    setProbing(true)
    fetch(`/api/v1/assets/${encodeURIComponent(initialAssetId)}/content`, {
      signal: controller.signal,
    })
      .then(async (res) => {
        if (!res.ok) throw new Error('Could not download workspace video asset.')
        const blob = await res.blob()
        const file = new File([blob], `workspace-${initialAssetId.slice(0, 8)}.mp4`, {
          type: blob.type || 'video/mp4',
        })
        if (!controller.signal.aborted) {
          setSourceAssetId(initialAssetId)
          await handleSelectSourceFile(file, initialAssetId)
        }
      })
      .catch((err) => {
        if (!controller.signal.aborted) {
          toast.error(err instanceof Error ? err.message : 'Failed to load workspace video.')
          setProbing(false)
        }
      })
    return () => {
      controller.abort()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialAssetId])

  const revokeAllOutputPreviews = () => {
    for (const url of outputPreviewUrlsRef.current.values()) {
      URL.revokeObjectURL(url)
    }
    setOutputPreviewUrls(new Map())
  }

  const handleSelectSourceFile = async (file: File, existingAssetId?: string) => {
    const probeRunId = ++probeRunRef.current
    batchAbortRef.current?.abort()
    if (sourceUrlRef.current) URL.revokeObjectURL(sourceUrlRef.current)
    if (coverUrlRef.current) URL.revokeObjectURL(coverUrlRef.current)
    revokeAllOutputPreviews()
    const nextUrl = URL.createObjectURL(file)
    setSourceFile(file)
    setSourceUrl(nextUrl)
    setSourceAssetId(existingAssetId)
    setCapturedCover(null)
    setAiCoversByAspect({})
    cropRunIdRef.current += 1
    setDerivingCrops(false)
    setBatchTasks([])
    setBatchOutputs(new Map())
    completedCacheRef.current.clear()
    setVideoInfo(null)
    setRecipe(createDefaultRecipe())
    setProbing(true)
    try {
      const probed = await probeVideo(file)
      if (!mountedRef.current || probeRunRef.current !== probeRunId) return
      setVideoInfo(probed)
    } catch (err) {
      if (!mountedRef.current || probeRunRef.current !== probeRunId) return
      toast.warning(
        err instanceof Error
          ? `${err.message} Using browser video metadata instead.`
          : 'Could not probe streams with FFmpeg; reading dimensions from browser video metadata.'
      )
      setVideoInfo({
        durationSec: null,
        width: 0,
        height: 0,
        hasAudio: true,
      })
    } finally {
      if (mountedRef.current && probeRunRef.current === probeRunId) {
        setProbing(false)
      }
    }
  }

  const sourceFacts: SourceVideoFacts | null = React.useMemo(() => {
    if (!sourceFile) return null
    return {
      bytes: sourceFile.size,
      durationMs: videoInfo?.durationSec ? Math.round(videoInfo.durationSec * 1000) : null,
      width: videoInfo?.width ?? null,
      height: videoInfo?.height ?? null,
      mimeType: sourceFile.type || 'video/mp4',
      hasAudio: videoInfo?.hasAudio ?? null,
      fileName: sourceFile.name,
    }
  }, [sourceFile, videoInfo])

  const durationMs = sourceFacts?.durationMs ?? 0

  const togglePlacement = (id: VideoPlacementId) => {
    setSelectedPlacements((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]
    )
  }

  const handleCaptureCover = async () => {
    if (!sourceFile) return
    const tsMs = Math.round((videoRef.current?.currentTime ?? currentTimeSec) * 1000)
    try {
      const frame = await extractVideoFrameAt(sourceFile, tsMs)
      if (capturedCover) URL.revokeObjectURL(capturedCover.url)
      const url = URL.createObjectURL(frame.blob)
      setCapturedCover({
        blob: frame.blob,
        url,
        timestampMs: tsMs,
        width: frame.width,
        height: frame.height,
      })
      toast.success(
        `Captured cover frame at ${(tsMs / 1000).toFixed(1)}s (${frame.width}×${frame.height}).`
      )
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not capture frame.')
    }
  }

  const primaryCoverChannel: ThumbnailChannel = React.useMemo(() => {
    for (const id of selectedPlacements) {
      const channel = getVideoPlacement(id).channel
      if (isThumbnailChannel(channel)) return channel
    }
    return 'youtube'
  }, [selectedPlacements])

  const cropRunIdRef = React.useRef(0)

  const captureCompactReferenceFrame = React.useCallback((): string | null => {
    try {
      const video = videoRef.current
      if (!video || video.videoWidth <= 0 || video.videoHeight <= 0) return null
      const scale = Math.min(1, 1024 / Math.max(video.videoWidth, video.videoHeight))
      const width = Math.max(64, Math.round(video.videoWidth * scale))
      const height = Math.max(64, Math.round(video.videoHeight * scale))
      const canvas = document.createElement('canvas')
      canvas.width = width
      canvas.height = height
      const ctx = canvas.getContext('2d')
      if (!ctx) return null
      ctx.drawImage(video, 0, 0, width, height)
      for (const quality of [0.8, 0.65, 0.5]) {
        const dataUri = canvas.toDataURL('image/jpeg', quality)
        if (dataUri.length <= 590_000) return dataUri
      }
      return null
    } catch {
      return null
    }
  }, [])

  const handleSelectAiCover = async (selection: AiCoverSelection) => {
    const runId = ++cropRunIdRef.current
    setAiCoversByAspect((prev) => ({ ...prev, [selection.aspect]: selection }))
    toast.success(`Selected ${selection.aspect} AI cover (${selection.width}×${selection.height}).`)

    // Derive free server-side attention crops for any other selected placement aspects.
    const extraTargets = new Map<ThumbnailAspect, ThumbnailChannel>()
    for (const id of selectedPlacements) {
      const channel = getVideoPlacement(id).channel
      if (!isThumbnailChannel(channel)) continue
      const needed = aspectForThumbnailChannel(channel)
      if (needed !== selection.aspect && !extraTargets.has(needed)) {
        extraTargets.set(needed, channel)
      }
    }
    if (extraTargets.size === 0) {
      setDerivingCrops(false)
      return
    }

    setDerivingCrops(true)
    try {
      const cropped = await Promise.allSettled(
        Array.from(extraTargets.entries()).map(async ([aspect, channel]) => {
          const result = await trpcClient.editorAi.cropVideoCover.mutate({
            aspect,
            assetId: selection.assetId,
            channel,
          })
          return {
            aspect,
            assetId: result.assetId,
            bytes: result.bytes,
            direction: selection.direction,
            height: result.height,
            previewUrl: `/api/v1/assets/${result.assetId}/content`,
            width: result.width,
          } satisfies AiCoverSelection
        })
      )
      if (cropRunIdRef.current !== runId) return
      const failedCount = cropped.filter((item) => item.status === 'rejected').length
      setAiCoversByAspect((prev) => {
        const next = { ...prev }
        for (const item of cropped) {
          if (item.status === 'fulfilled') {
            next[item.value.aspect] = item.value
          }
        }
        return next
      })
      if (failedCount > 0) {
        toast.warning(
          `Could not derive ${failedCount} platform crop${failedCount === 1 ? '' : 's'}. You can still capture a cover frame or upload manually.`
        )
      }
    } finally {
      if (cropRunIdRef.current === runId) {
        setDerivingCrops(false)
      }
    }
  }

  const selectAiCoverRef = React.useRef(handleSelectAiCover)
  selectAiCoverRef.current = handleSelectAiCover

  const defaultAiCoverSubject = sourceFile
    ? baseNameOf(sourceFile.name).replace(/[-_]+/g, ' ').trim()
    : ''

  const handleOpenAiCovers = () => {
    openAssistant('dock')
    pushAssistantEntry({
      channel: primaryCoverChannel,
      kind: 'video-covers',
      onSelectCover: (selection) => void selectAiCoverRef.current(selection),
      referenceFrameDataUri: captureCompactReferenceFrame(),
      sourceAssetId: sourceAssetId ?? null,
      subject: defaultAiCoverSubject,
    })
  }

  useVideoStudioAbility({
    aiCoversCount: Object.keys(aiCoversByAspect).length,
    captureReferenceFrame: captureCompactReferenceFrame,
    defaultSubject: defaultAiCoverSubject,
    durationMs,
    hasCapturedCover: Boolean(capturedCover),
    onSelectAiCover: (selection) => void handleSelectAiCover(selection),
    primaryCoverChannel,
    selectedPlacements,
    sourceAssetId,
    sourceDimensions:
      videoInfo && videoInfo.width > 0 && videoInfo.height > 0
        ? { height: videoInfo.height, width: videoInfo.width }
        : null,
    sourceFileName: sourceFile?.name ?? null,
  })

  const splitAtPlayhead = () => {
    const dur = Math.max(1_000, durationMs)
    const cutMs = Math.round(currentTimeSec * 1000)
    if (cutMs <= 250 || cutMs >= dur - 250) {
      toast.error('Move the playhead away from the very start or end before splitting.')
      return
    }
    const existing =
      recipe.segments.length > 0
        ? recipe.segments
        : [{ id: 'seg-1', label: 'Full clip', startMs: 0, endMs: dur }]
    const next: ClipSegment[] = []
    for (const seg of existing) {
      if (cutMs > seg.startMs + 250 && cutMs < seg.endMs - 250) {
        next.push(
          {
            id: `${seg.id}-a`,
            label: `${seg.label || 'Clip'} (A)`,
            startMs: seg.startMs,
            endMs: cutMs,
          },
          {
            id: `${seg.id}-b`,
            label: `${seg.label || 'Clip'} (B)`,
            startMs: cutMs,
            endMs: seg.endMs,
          }
        )
      } else {
        next.push(seg)
      }
    }
    setRecipe((prev) => ({ ...prev, segments: next }))
    toast.success(`Split timeline at ${(cutMs / 1000).toFixed(1)}s.`)
  }

  // Build transparent batch plan combining selected destinations × selected short clips (or full/trimmed video).
  const plannedBatchTasks = React.useMemo(() => {
    if (!sourceFile) return []
    const base = baseNameOf(sourceFile.name)
    const selectedClips = clips.filter((c) => c.selected)
    const clipRuns: { label?: string; segments: ClipSegment[] }[] =
      selectedClips.length > 0
        ? selectedClips.map((c) => ({
            label: c.title,
            segments: [{ id: c.id, label: c.title, startMs: c.startMs, endMs: c.endMs }],
          }))
        : [{ segments: recipe.segments }]

    const specs: {
      id: string
      label: string
      placementId?: VideoPlacementId
      clipLabel?: string
      fileName: string
      recipe: VideoEditRecipe
    }[] = []

    const captionFingerprint = recipe.burnInCaptions
      ? JSON.stringify({ captions, captionStyle })
      : ''

    const targets: (VideoPlacementId | undefined)[] =
      selectedPlacements.length > 0 ? selectedPlacements : [undefined]

    for (const clipRun of clipRuns) {
      for (const placementId of targets) {
        const placement = placementId ? getVideoPlacement(placementId) : null
        const variantAspect: AspectPresetId =
          recipe.aspectPreset !== 'original'
            ? recipe.aspectPreset
            : placement
              ? placement.recommendedAspect
              : 'original'
        const variantReframe: ReframeMode =
          recipe.reframeMode !== 'original'
            ? recipe.reframeMode
            : variantAspect !== 'original' && sourceFacts?.width && sourceFacts?.height
              ? 'blur_pad'
              : 'original'

        const variantRecipe: VideoEditRecipe = {
          ...recipe,
          segments: clipRun.segments,
          profileName: placement?.profileName ?? recipe.profileName,
          aspectPreset: variantAspect,
          reframeMode: variantReframe,
          maxEdge: recipe.maxEdge ?? placement?.profile.maxEdge,
          maxFps: recipe.maxFps ?? placement?.profile.maxFps,
          brand: brand.enabled ? brand : undefined,
        }
        const suffix = [
          clipRun.label ? safeAssetFileName(clipRun.label.toLowerCase()) : '',
          placement ? placement.id : 'custom',
        ]
          .filter(Boolean)
          .join('-')

        specs.push({
          id: `${placement?.id ?? 'custom'}-${clipRun.label ?? 'full'}-${specs.length}`,
          label: [placement?.label ?? 'Custom export', clipRun.label].filter(Boolean).join(' · '),
          placementId,
          clipLabel: clipRun.label,
          fileName: safeAssetFileName(`${base}-${suffix}.mp4`) || `${base}-variant.mp4`,
          recipe: variantRecipe,
        })
      }
    }

    return createBatchTasks(
      `${sourceFile.name}:${sourceFile.size}:${sourceFile.lastModified}`,
      specs,
      captionFingerprint
    )
  }, [brand, captionStyle, captions, clips, recipe, selectedPlacements, sourceFacts, sourceFile])

  const executeBatch = async (onlyIncomplete: boolean) => {
    if (!sourceFile || !videoInfo) return
    const tasksToRun = onlyIncomplete && batchTasks.length > 0 ? batchTasks : plannedBatchTasks
    if (tasksToRun.length === 0) {
      toast.error('Select at least one destination or clip to generate.')
      return
    }

    const controller = new AbortController()
    batchAbortRef.current = controller
    setBatchRunning(true)

    try {
      const { tasks, outputs } = await runVideoBatch<ProcessedVideoOutput>({
        tasks: tasksToRun,
        completedCache: completedCacheRef.current,
        onlyIncomplete,
        signal: controller.signal,
        execute: (task, onProgress, signal) =>
          processVideoVariant({
            file: sourceFile,
            info: videoInfo,
            recipe: task.recipe,
            fileName: task.fileName,
            placementId: task.placementId,
            extraAudioFile,
            captions,
            captionStyle,
            onProgress,
            signal,
          }),
        onUpdate: (updatedTasks, updatedOutputs) => {
          if (!mountedRef.current || controller.signal.aborted) return
          setBatchTasks(updatedTasks)
          setBatchOutputs(updatedOutputs)
        },
      })
      if (!mountedRef.current || controller.signal.aborted) return
      setBatchTasks(tasks)
      setBatchOutputs(outputs)

      setOutputPreviewUrls((prev) => {
        const next = new Map(prev)
        for (const [id, out] of outputs.entries()) {
          const existing = next.get(id)
          if (existing) URL.revokeObjectURL(existing)
          next.set(id, URL.createObjectURL(out.blob))
        }
        return next
      })

      const warnings = [...outputs.values()].flatMap((o) => o.warnings)
      for (const warning of new Set(warnings)) {
        toast.warning(warning)
      }

      const failed = tasks.filter((t) => t.status === 'failed').length
      const done = tasks.filter((t) => t.status === 'completed').length
      if (failed > 0) {
        toast.warning(
          `${done} variant(s) ready, ${failed} failed. You can retry only failed items.`
        )
      } else if (done > 0) {
        toast.success(`Generated ${done} verified video variant${done === 1 ? '' : 's'}.`)
      }
    } finally {
      if (batchAbortRef.current === controller) {
        batchAbortRef.current = null
      }
      if (mountedRef.current) {
        setBatchRunning(false)
      }
    }
  }

  const ensureOriginalUploaded = async (): Promise<string | undefined> => {
    if (sourceAssetId) return sourceAssetId
    if (!sourceFile || !canEdit) return undefined
    const saved = await saveExportToWorkspace({
      blob: sourceFile,
      classification: 'input',
      fileName: safeAssetFileName(sourceFile.name) || 'original-video.mp4',
      trpcClient,
    })
    setSourceAssetId(saved.assetId)
    return saved.assetId
  }

  const handleSaveVariantsToLibrary = async (): Promise<BatchVariantTask[]> => {
    if (!canEdit) {
      toast.error('You need edit access in this workspace to save assets.')
      return batchTasks
    }
    const completed = batchTasks.filter((t) => t.status === 'completed' && batchOutputs.has(t.id))
    if (completed.length === 0) {
      toast.error('Generate at least one variant before saving to the library.')
      return batchTasks
    }

    setSavingAll(true)
    const updated = [...batchTasks]
    let anyProgress = false
    try {
      const parentId = await ensureOriginalUploaded()

      // Save captured cover once and cache its assetId so repeated saves or Send to Write never duplicate it.
      let sharedCoverAssetId = capturedCover?.savedAssetId
      if (capturedCover && !sharedCoverAssetId) {
        const savedCover = await saveExportToWorkspace({
          blob: capturedCover.blob,
          classification: 'derived',
          fileName: safeAssetFileName(`${baseNameOf(sourceFile?.name ?? 'video')}-cover.jpg`),
          parentAssetId: parentId,
          trpcClient,
        })
        sharedCoverAssetId = savedCover.assetId
        setCapturedCover((prev) => (prev ? { ...prev, savedAssetId: savedCover.assetId } : prev))
      }

      for (let i = 0; i < updated.length; i++) {
        const task = updated[i]
        if (task.status !== 'completed') continue
        const out = batchOutputs.get(task.id)
        if (!out) continue

        let variantAssetId = task.savedAssetId
        if (!variantAssetId) {
          const saved = await saveExportToWorkspace({
            blob: out.blob,
            classification: 'derived',
            fileName: task.fileName,
            parentAssetId: parentId,
            trpcClient,
          })
          variantAssetId = saved.assetId
          anyProgress = true
        }
        const placementChannel = task.placementId
          ? getVideoPlacement(task.placementId).channel
          : null
        const matchedAiCoverId =
          placementChannel && isThumbnailChannel(placementChannel)
            ? aiCoversByAspect[aspectForThumbnailChannel(placementChannel)]?.assetId
            : undefined
        const resolvedCoverAssetId = matchedAiCoverId ?? sharedCoverAssetId
        if (resolvedCoverAssetId && resolvedCoverAssetId !== task.savedCoverAssetId) {
          anyProgress = true
        }
        // Record saved video & cover IDs immediately so a later caption upload failure never duplicates the video on retry.
        updated[i] = {
          ...task,
          savedAssetId: variantAssetId,
          savedCoverAssetId: resolvedCoverAssetId ?? task.savedCoverAssetId,
        }

        // Upload native subtitle sidecar track automatically when destination supports it and cues exist.
        let captionAssetId = task.savedCaptionAssetId
        let captionLanguage = task.savedCaptionLanguage
        if (!captionAssetId && captions.length > 0 && task.placementId) {
          const placement = getVideoPlacement(task.placementId)
          const remapped = remapCaptionsForSegments(captions, task.recipe.segments)
          const check = validateNativeCaptionsForChannel(placement.channel, remapped, 'en')
          if (check.supported && check.problems.length === 0 && check.preferredFormat) {
            const isVtt = check.preferredFormat === 'vtt'
            const subtitleText = isVtt ? formatVtt(remapped) : formatSrt(remapped)
            const subBlob = new Blob([subtitleText], {
              type: isVtt ? 'text/vtt' : 'application/x-subrip',
            })
            const savedSub = await saveExportToWorkspace({
              blob: subBlob,
              classification: 'derived',
              fileName: safeAssetFileName(
                `${baseNameOf(task.fileName)}-en.${isVtt ? 'vtt' : 'srt'}`
              ),
              parentAssetId: variantAssetId,
              trpcClient,
            })
            captionAssetId = savedSub.assetId
            captionLanguage = 'en'
            anyProgress = true
          }
        }

        updated[i] = {
          ...updated[i]!,
          savedCaptionAssetId: captionAssetId,
          savedCaptionLanguage: captionLanguage,
        }
      }
      toast.success(
        `Saved ${completed.length} derived variant${completed.length === 1 ? '' : 's'} to your Library (original preserved).`
      )
      return updated
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to save variants to Library.')
      return updated
    } finally {
      if (anyProgress) setBatchTasks(updated)
      setSavingAll(false)
    }
  }

  const handleSendToWrite = async () => {
    if (!canStartPost) {
      toast.error('Publishing drafts requires basic scheduling access in this workspace.')
      return
    }
    setSendingToWrite(true)
    try {
      const savedTasks = await handleSaveVariantsToLibrary()
      const ready = savedTasks.filter((t) => t.status === 'completed' && t.savedAssetId)
      if (ready.length === 0) return

      const existingDraft = initialDraftId
        ? await draftsApi.get(initialDraftId).catch(() => null)
        : null

      const parsedExistingPrimary = draftChannelSchema.safeParse(existingDraft?.primaryPlatform)
      const firstPlacementTask = ready.find((t) => t.placementId)
      const primaryChannel: DraftChannel = parsedExistingPrimary.success
        ? parsedExistingPrimary.data
        : firstPlacementTask?.placementId
          ? getVideoPlacement(firstPlacementTask.placementId).channel
          : 'x'

      // Pick the variant matching primaryChannel for the draft's primary body, falling back to ready[0].
      const primaryTask =
        ready.find(
          (t) => t.placementId && getVideoPlacement(t.placementId).channel === primaryChannel
        ) ?? ready[0]!

      const buildVersionOptions = (task: BatchVariantTask): VersionOptions => {
        const opts: VersionOptions = {}
        if (!task.placementId) return opts
        const placement = getVideoPlacement(task.placementId)
        if (placement.channel === 'pinterest' && task.savedCoverAssetId) {
          opts.pinterest = { coverAssetId: task.savedCoverAssetId }
        } else if (placement.channel === 'instagram') {
          opts.instagram =
            placement.placement === 'story'
              ? { placement: 'story' }
              : task.savedCoverAssetId
                ? { coverAssetId: task.savedCoverAssetId }
                : undefined
        } else if (placement.channel === 'facebook' && placement.placement === 'story') {
          opts.facebook = { placement: 'story' }
        } else if (placement.channel === 'youtube') {
          const cleanTitle =
            baseNameOf(sourceFile?.name ?? 'Product demo')
              .replace(/[<>]/g, '')
              .trim()
              .slice(0, 100) || 'Product demo'
          opts.youtube = {
            title: cleanTitle,
            privacy: '',
            ...(task.savedCoverAssetId ? { thumbnailAssetId: task.savedCoverAssetId } : {}),
            ...(task.savedCaptionAssetId
              ? {
                  captions: [
                    {
                      assetId: task.savedCaptionAssetId,
                      language: task.savedCaptionLanguage ?? 'en',
                    },
                  ],
                }
              : {}),
          }
        } else if (placement.channel === 'linkedin') {
          if (task.savedCoverAssetId) opts.videoThumbnailAssetId = task.savedCoverAssetId
          if (task.savedCaptionAssetId) {
            opts.videoCaptionAssetId = task.savedCaptionAssetId
            opts.videoCaptionLanguage = task.savedCaptionLanguage ?? 'en'
          }
        } else if (placement.channel === 'mastodon' && task.savedCoverAssetId) {
          opts.mastodonThumbnailAssetId = task.savedCoverAssetId
        } else if (placement.channel === 'bluesky' && task.savedCaptionAssetId) {
          opts.blueskyCaptions = [
            {
              assetId: task.savedCaptionAssetId,
              language: task.savedCaptionLanguage ?? 'en',
            },
          ]
        } else if (placement.channel === 'tiktok') {
          if (placement.id === 'tiktok-app') {
            opts.tiktok = {
              sendToApp: true,
              privacy: '',
              allowComments: false,
              allowDuet: false,
              allowStitch: false,
              brandOrganic: false,
              brandedContent: false,
              madeWithAi: false,
              consent: false,
            }
          } else if (capturedCover) {
            const outDurationMs = task.outputDurationMs ?? durationMs
            const clampedTs =
              outDurationMs > 0
                ? Math.max(0, Math.min(capturedCover.timestampMs, outDurationMs))
                : 0
            opts.tiktok = {
              sendToApp: false,
              privacy: '',
              allowComments: false,
              allowDuet: false,
              allowStitch: false,
              brandOrganic: false,
              brandedContent: false,
              madeWithAi: false,
              consent: false,
              coverTimestampMs: clampedTs,
            }
          }
        }
        return opts
      }

      // Build per-channel platformVersions, preserving untouched channels and existing draft copy:
      // - The primary platform's media lives in `body`, so its entry uses mode: 'synced' (options only, no body).
      // - Every non-primary platform uses mode: 'manual' with its own approved variant body and merged options.
      const versionsByChannel = new Map<DraftChannel, PlatformVersion>()
      for (const prev of existingDraft?.platformVersions?.versions ?? []) {
        versionsByChannel.set(prev.channel, prev)
      }
      const handledChannels = new Set<DraftChannel>()
      const attachedAssetIds: string[] = [primaryTask.savedAssetId!]

      for (const task of ready) {
        if (!task.placementId || !task.savedAssetId) continue
        const placement = getVideoPlacement(task.placementId)
        if (handledChannels.has(placement.channel)) continue
        handledChannels.add(placement.channel)

        const opts = buildVersionOptions(task)
        const prev = versionsByChannel.get(placement.channel)
        const mergedOptions =
          prev?.options || Object.keys(opts).length > 0
            ? { ...(prev?.options ?? {}), ...opts }
            : undefined

        if (placement.channel === primaryChannel) {
          if (mergedOptions && Object.keys(mergedOptions).length > 0) {
            versionsByChannel.set(placement.channel, {
              channel: placement.channel,
              mode: 'synced',
              options: mergedOptions,
            })
          }
        } else {
          attachedAssetIds.push(task.savedAssetId)
          const existingManualBody =
            prev?.mode === 'manual' && Array.isArray(prev.body) && prev.body.length > 0
              ? prev.body
              : [{ type: 'p', children: [{ text: '' }] }]
          versionsByChannel.set(placement.channel, {
            channel: placement.channel,
            mode: 'manual',
            body: [
              ...existingManualBody,
              draftAssetNode({ id: task.savedAssetId, mediaType: 'video/mp4' }),
            ],
            ...(mergedOptions && Object.keys(mergedOptions).length > 0
              ? { options: mergedOptions }
              : {}),
          })
        }
      }

      const basePrimaryBody =
        existingDraft && Array.isArray(existingDraft.body) && existingDraft.body.length > 0
          ? existingDraft.body
          : [{ type: 'p', children: [{ text: '' }] }]
      const primaryBody = [
        ...basePrimaryBody,
        draftAssetNode({ id: primaryTask.savedAssetId!, mediaType: 'video/mp4' }),
      ]
      const assetIds = [
        ...new Set([...(existingDraft?.assetIds ?? []), ...attachedAssetIds].filter(Boolean)),
      ].slice(0, 20)
      const platformVersions = {
        schemaVersion: 1 as const,
        versions: [...versionsByChannel.values()],
      }

      let draftId: string
      if (existingDraft) {
        await draftsApi.save(existingDraft.id, {
          baseVersion: existingDraft.version,
          body: primaryBody,
          assetIds,
          platformVersions,
        })
        draftId = existingDraft.id
        toast.success('Updated draft with approved video variants.')
      } else {
        const draftTitle = `${baseNameOf(sourceFile?.name ?? 'Video')} · Multi-platform release`
        const created = await draftsApi.create({
          title: draftTitle,
          primaryPlatform: primaryChannel,
          body: primaryBody,
          assetIds,
          platformVersions,
        })
        draftId = created.id
        toast.success('Created multi-platform draft with approved video variants.')
      }

      router.push(`/publish/${encodeURIComponent(draftId)}`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not open draft in Write Composer.')
    } finally {
      setSendingToWrite(false)
    }
  }

  const activeCaption = React.useMemo(() => {
    const ms = currentTimeSec * 1000
    return captions.find((c) => ms >= c.start && ms <= c.end) ?? null
  }, [captions, currentTimeSec])

  const previewDims = videoInfo ? resolveOutputDimensions(videoInfo, recipe) : null
  const hasFailed = batchTasks.some((t) => t.status === 'failed')
  const completedCount = batchTasks.filter((t) => t.status === 'completed').length

  return (
    <div
      className="flex h-full min-h-0 w-full flex-col overflow-hidden bg-background"
      data-testid="video-studio-app"
    >
      {/* Top Studio Command Bar (shared 3-zone studio header grammar) */}
      <header
        className="flex min-h-14 shrink-0 flex-wrap items-center gap-2 border-b border-foreground/10 bg-background px-3 py-2 lg:h-14 lg:flex-nowrap lg:py-0"
        data-studio-header="video"
      >
        {/* Left: Back, Studio title, and explicit local-session status */}
        <div className="flex min-w-0 items-center gap-2">
          <Button variant="ghost" size="icon" asChild className="size-8 shrink-0" aria-label="Back to Video Library">
            <Link href="/library?view=assets&type=video">
              <ArrowLeftIcon className="size-4" aria-hidden="true" />
            </Link>
          </Button>
          <span
            aria-hidden="true"
            className="flex size-7 shrink-0 items-center justify-center rounded-md border border-primary/25 bg-primary/10 text-primary"
          >
            <FilmSlateIcon className="size-4" weight="duotone" />
          </span>
          <h1 className="truncate text-ui-lg font-semibold tracking-tight text-foreground">
            Video Studio
          </h1>
          <span
            role="status"
            aria-live="polite"
            data-testid="video-save-status"
            className="hidden shrink-0 whitespace-nowrap rounded px-1.5 py-0.5 text-[0.6875rem] text-muted-foreground sm:inline"
          >
            {savingAll
              ? 'Saving…'
              : completedCount > 0
                ? `${completedCount} variant${completedCount === 1 ? '' : 's'} ready · Preserves original`
                : 'Local session · Preserves original'}
          </span>
        </div>

        {/* Center: View menu */}
        <div className="mx-auto flex items-center gap-1">
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="sm" className="h-8 text-xs">
                View
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="center" className="w-56">
              <DropdownMenuLabel className="text-xs">Video Studio engine</DropdownMenuLabel>
              <DropdownMenuItem className="text-xs" disabled>
                Browser FFmpeg WASM (local processing)
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem asChild className="text-xs">
                <Link href="/library?view=assets&type=video">Open Video Library</Link>
              </DropdownMenuItem>
              <DropdownMenuItem asChild className="text-xs">
                <Link href="/create/tools/compress-video">Open Compress Video utility</Link>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>

        {/* Right: Generate -> Publish -> Save to Library (Export) */}
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          <Button
            className="h-8 gap-1.5 text-xs"
            disabled={!sourceFile || batchRunning || plannedBatchTasks.length === 0}
            onClick={() => void executeBatch(false)}
            size="sm"
            variant={completedCount > 0 ? 'outline' : 'default'}
          >
            <PlayIcon className="size-3.5" weight="fill" />
            {batchRunning
              ? 'Generating variants…'
              : `Generate ${plannedBatchTasks.length} variant${plannedBatchTasks.length === 1 ? '' : 's'}`}
          </Button>
          {batchRunning ? (
            <Button
              className="h-8 gap-1.5 text-xs"
              onClick={() => batchAbortRef.current?.abort()}
              size="sm"
              variant="destructive"
            >
              <StopIcon className="size-3.5" weight="fill" />
              Stop
            </Button>
          ) : null}
          {hasFailed && !batchRunning ? (
            <Button
              className="h-8 gap-1.5 text-xs"
              onClick={() => void executeBatch(true)}
              size="sm"
              variant="outline"
            >
              <ArrowClockwiseIcon className="size-3.5" />
              Retry failed only
            </Button>
          ) : null}
          <Button
            className="h-8 gap-1.5 text-xs"
            disabled={completedCount === 0 || sendingToWrite || !canStartPost}
            onClick={() => void handleSendToWrite()}
            size="sm"
            variant="outline"
          >
            <PaperPlaneTiltIcon className="size-3.5" weight="fill" />
            {sendingToWrite ? 'Opening Write…' : 'Send to Write & Schedule'}
          </Button>
          <Button
            className="h-8 gap-1.5 text-xs"
            disabled={completedCount === 0 || savingAll || !canEdit}
            onClick={() => void handleSaveVariantsToLibrary()}
            size="sm"
            variant={completedCount > 0 ? 'default' : 'outline'}
          >
            <FloppyDiskIcon className="size-3.5" />
            {savingAll ? 'Saving…' : 'Save to Library'}
          </Button>
        </div>
      </header>

      {/* Edge-to-Edge Split-Pane Studio Workbench */}
      <div className="grid min-h-0 w-full flex-1 grid-cols-1 overflow-y-auto lg:grid-cols-[minmax(420px,40%)_minmax(0,1fr)] lg:overflow-hidden xl:grid-cols-[minmax(480px,38%)_minmax(0,1fr)]">
        {/* Left Pane: Source Monitor, Cover Capture & Rendered Variants Deck */}
        <div className="flex min-h-0 flex-col gap-5 border-b border-border/60 bg-muted/15 p-5 sm:p-6 lg:overflow-y-auto lg:overscroll-contain lg:border-e lg:border-b-0">
          <Card className="rounded-xl border-border/70 bg-card/80 shadow-none">
            <CardHeader className="pb-3">
              <div className="flex items-center justify-between gap-2">
                <CardTitle className="text-sm font-semibold">Original Source Video</CardTitle>
                {previewDims ? (
                  <Badge
                    className="border-primary/30 bg-primary/10 font-mono text-[11px] text-foreground tabular-nums"
                    variant="outline"
                  >
                    Target: {previewDims.width}×{previewDims.height}
                  </Badge>
                ) : null}
              </div>
              <CardDescription className="text-xs">
                Shots keeps your original untouched and saves every processed clip as a derived
                asset.
              </CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3.5">
              <FileDropZone
                accept={{
                  'video/mp4': ['.mp4', '.m4v'],
                  'video/quicktime': ['.mov'],
                  'video/webm': ['.webm'],
                  'video/x-matroska': ['.mkv'],
                }}
                busy={probing}
                hint="MP4, MOV, WebM, or MKV · up to 1 GB local / 512 MiB cloud library"
                label={sourceFile ? 'Replace source video' : 'Drop a video or click to choose'}
                maxSize={1024 * 1024 * 1024}
                onFiles={([file]) => {
                  if (file) void handleSelectSourceFile(file)
                }}
              />

              {sourceFile && sourceUrl ? (
                <div className="grid gap-3">
                  <div className="relative overflow-hidden rounded-xl border border-border/80 bg-zinc-950 shadow-sm ring-1 ring-white/[0.04]">
                    <video
                      className="aspect-video max-h-80 w-full bg-black object-contain"
                      controls
                      onLoadedMetadata={(e) => {
                        const el = e.currentTarget
                        if (el.videoWidth && el.videoHeight) {
                          setVideoInfo((prev) => ({
                            durationSec: Number.isFinite(el.duration)
                              ? el.duration
                              : (prev?.durationSec ?? null),
                            width: prev?.width || el.videoWidth,
                            height: prev?.height || el.videoHeight,
                            hasAudio: prev?.hasAudio ?? true,
                          }))
                        }
                      }}
                      onTimeUpdate={(e) => {
                        const q = Math.round(e.currentTarget.currentTime * 4) / 4
                        setCurrentTimeSec((prev) => (prev === q ? prev : q))
                      }}
                      ref={videoRef}
                      src={sourceUrl}
                    />
                    {recipe.burnInCaptions && activeCaption ? (
                      <div
                        className="pointer-events-none absolute inset-x-4 flex justify-center text-center"
                        style={{ top: `${Math.min(88, Math.max(10, captionStyle.y))}%` }}
                      >
                        <span
                          className="rounded-md px-2.5 py-1 text-xs font-semibold shadow-md"
                          style={{
                            backgroundColor: captionStyle.background,
                            color: captionStyle.color,
                          }}
                        >
                          {activeCaption.text}
                        </span>
                      </div>
                    ) : null}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    <Badge className="max-w-[200px] truncate font-medium" variant="outline">
                      {sourceFile.name}
                    </Badge>
                    <Badge className="font-mono text-[11px] tabular-nums" variant="outline">
                      {mbLabel(sourceFile.size)}
                    </Badge>
                    {videoInfo ? (
                      <>
                        <Badge className="font-mono text-[11px] tabular-nums" variant="outline">
                          {videoInfo.width}×{videoInfo.height}
                        </Badge>
                        {videoInfo.durationSec ? (
                          <Badge className="font-mono text-[11px] tabular-nums" variant="outline">
                            {formatDuration(videoInfo.durationSec)}
                          </Badge>
                        ) : null}
                        <Badge
                          className={
                            videoInfo.hasAudio
                              ? 'border-emerald-500/30 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                              : undefined
                          }
                          variant="outline"
                        >
                          {videoInfo.hasAudio ? 'Audio track' : 'Silent'}
                        </Badge>
                      </>
                    ) : null}
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      className="gap-1.5"
                      onClick={() => void handleCaptureCover()}
                      size="sm"
                      variant="outline"
                    >
                      <CameraIcon className="size-3.5" />
                      Capture cover at {currentTimeSec.toFixed(1)}s
                    </Button>
                    {aiThumbnails.loaded &&
                    (aiThumbnails.enabled || aiThumbnails.paid === false) ? (
                      <Button
                        className="gap-1.5"
                        disabled={!canEdit || aiThumbnails.paid === false}
                        onClick={handleOpenAiCovers}
                        size="sm"
                        title={
                          !canEdit
                            ? 'Only editors can generate workspace AI covers'
                            : aiThumbnails.paid === false
                              ? 'AI covers are available on paid plans'
                              : `Generate 3 Gemini cover variants (~${ESTIMATED_THUMBNAIL_BATCH_CREDITS} AI credits)`
                        }
                        variant="outline"
                      >
                        <SparkleIcon className="size-3.5 text-primary" weight="duotone" />
                        {aiThumbnails.paid === false ? 'AI covers (Paid)' : 'Generate 3 AI covers'}
                      </Button>
                    ) : null}
                    <Button
                      className="gap-1.5"
                      onClick={splitAtPlayhead}
                      size="sm"
                      variant="outline"
                    >
                      <ScissorsIcon className="size-3.5" />
                      Split at {currentTimeSec.toFixed(1)}s
                    </Button>
                  </div>

                  {Object.keys(aiCoversByAspect).length > 0 ? (
                    <div className="grid gap-2 rounded-xl border border-primary/25 bg-primary/[0.04] p-2.5">
                      <div className="flex items-center justify-between gap-2 text-xs">
                        <div className="flex items-center gap-1.5 font-semibold text-foreground">
                          <SparkleIcon className="size-3.5 text-primary" weight="duotone" />
                          AI covers ready ({Object.keys(aiCoversByAspect).length} aspect
                          {Object.keys(aiCoversByAspect).length === 1 ? '' : 's'})
                        </div>
                        <div className="flex items-center gap-2">
                          {derivingCrops ? (
                            <span className="text-[11px] text-muted-foreground">
                              Deriving platform crops…
                            </span>
                          ) : null}
                          <Button
                            className="h-6 px-2 text-[11px]"
                            onClick={() => {
                              cropRunIdRef.current += 1
                              setDerivingCrops(false)
                              setAiCoversByAspect({})
                            }}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Clear
                          </Button>
                        </div>
                      </div>
                      <div className="flex flex-wrap gap-2">
                        {(
                          Object.entries(aiCoversByAspect) as Array<
                            [ThumbnailAspect, AiCoverSelection]
                          >
                        ).map(([aspectKey, cover]) => (
                          <div
                            className="flex items-center gap-2 rounded-lg border border-border/70 bg-background/80 p-1.5"
                            key={aspectKey}
                          >
                            <img
                              alt={`${aspectKey} AI video cover`}
                              className="h-11 w-14 rounded border border-border/60 object-cover"
                              src={cover.previewUrl}
                            />
                            <div className="grid gap-0.5 pr-1 text-[11px]">
                              <span className="font-semibold text-foreground">{aspectKey}</span>
                              <span className="font-mono text-muted-foreground tabular-nums">
                                {cover.width}×{cover.height}
                              </span>
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  ) : null}

                  {capturedCover ? (
                    <div className="flex items-center justify-between gap-3 rounded-xl border border-emerald-500/25 bg-emerald-500/[0.06] p-2.5">
                      <div className="flex items-center gap-2.5">
                        <img
                          alt="Captured video cover frame"
                          className="h-12 w-16 rounded-lg border border-border/70 object-cover"
                          src={capturedCover.url}
                        />
                        <div className="grid gap-0.5 text-xs">
                          <div className="font-semibold text-foreground">Cover frame captured</div>
                          <div className="font-mono text-[11px] text-muted-foreground tabular-nums">
                            {(capturedCover.timestampMs / 1000).toFixed(1)}s · {capturedCover.width}
                            ×{capturedCover.height}
                          </div>
                        </div>
                      </div>
                      <Button
                        className="gap-1.5"
                        onClick={() =>
                          downloadBlob(
                            capturedCover.blob,
                            `${baseNameOf(sourceFile.name)}-cover.jpg`
                          )
                        }
                        size="sm"
                        variant="ghost"
                      >
                        <DownloadSimpleIcon className="size-3.5" />
                        Download
                      </Button>
                    </div>
                  ) : null}
                </div>
              ) : null}
            </CardContent>
          </Card>

          {/* Batch Queue & Measured Output Review */}
          {batchTasks.length > 0 ? (
            <Card
              className="rounded-xl border-border/70 bg-card/80 shadow-none"
              data-testid="video-batch-results"
            >
              <CardHeader className="pb-3">
                <CardTitle className="text-sm font-semibold">
                  Rendered Variants ({completedCount}/{batchTasks.length})
                </CardTitle>
                <CardDescription className="text-xs">
                  Review actual outputs, verify measured size &amp; dimensions, and retry failed
                  items independently.
                </CardDescription>
              </CardHeader>
              <CardContent className="grid gap-3">
                {batchTasks.map((task) => {
                  const out = batchOutputs.get(task.id)
                  const previewUrl = outputPreviewUrls.get(task.id)
                  return (
                    <div
                      className="grid gap-2.5 rounded-xl border border-border/70 bg-background/60 p-3.5 text-xs"
                      key={task.id}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-semibold text-foreground">{task.label}</span>
                        <div className="flex items-center gap-1.5">
                          {task.reused ? (
                            <Badge
                              className="border-sky-500/30 bg-sky-500/12 text-sky-700 dark:text-sky-300"
                              variant="outline"
                            >
                              Reused
                            </Badge>
                          ) : null}
                          {task.savedAssetId ? (
                            <Badge
                              className="border-emerald-500/30 bg-emerald-500/12 text-emerald-700 dark:text-emerald-300"
                              variant="outline"
                            >
                              In Library
                            </Badge>
                          ) : null}
                          <Badge
                            className={
                              task.status === 'completed'
                                ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                                : undefined
                            }
                            variant={task.status === 'failed' ? 'destructive' : 'outline'}
                          >
                            {task.status === 'running'
                              ? `${Math.round(task.progress * 100)}%`
                              : task.status}
                          </Badge>
                        </div>
                      </div>

                      {task.status === 'running' ? (
                        <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                          <div
                            className="h-full rounded-full bg-primary transition-all"
                            style={{ width: `${Math.round(task.progress * 100)}%` }}
                          />
                        </div>
                      ) : null}

                      {task.error ? <p className="text-destructive">{task.error}</p> : null}

                      {out ? (
                        <div className="grid gap-2.5">
                          <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-muted-foreground tabular-nums">
                            <span>{mbLabel(out.bytes)}</span>
                            <span>·</span>
                            <span>
                              {out.width}×{out.height}
                            </span>
                            {out.durationMs ? (
                              <>
                                <span>·</span>
                                <span>{formatDuration(out.durationMs / 1000)}</span>
                              </>
                            ) : null}
                            <span>·</span>
                            <span>{out.hasAudio ? 'AAC audio' : 'Muted'}</span>
                            {!out.meetsTargetSize ? (
                              <Badge variant="destructive">Above target MB</Badge>
                            ) : null}
                          </div>
                          {previewUrl ? (
                            <video
                              className="max-h-48 w-full rounded-lg border border-border/70 bg-black object-contain"
                              controls
                              src={previewUrl}
                            />
                          ) : null}
                          <div className="flex flex-wrap gap-2">
                            <Button
                              className="gap-1.5"
                              onClick={() => downloadBlob(out.blob, out.fileName)}
                              size="sm"
                              variant="outline"
                            >
                              <DownloadSimpleIcon className="size-3.5" />
                              Download MP4
                            </Button>
                          </div>
                        </div>
                      ) : null}
                    </div>
                  )
                })}
              </CardContent>
            </Card>
          ) : null}
        </div>

        {/* Right Pane: Full-Width Inspector & Destination Workbench */}
        <div className="flex min-h-0 flex-col gap-5 bg-background p-5 sm:p-6 lg:overflow-y-auto lg:overscroll-contain">
          {/* Transparent preflight summary bar */}
          {sourceFile && plannedBatchTasks.length > 0 && batchTasks.length === 0 ? (
            <Alert className="rounded-xl border-primary/25 bg-primary/[0.06]">
              <AlertTitle className="text-xs font-semibold">
                Ready to prepare {plannedBatchTasks.length} variant(s)
              </AlertTitle>
              <AlertDescription className="text-xs leading-relaxed">
                Planned outputs:{' '}
                {plannedBatchTasks
                  .map((t) => `${t.label} (${t.recipe.aspectPreset}, ${t.recipe.reframeMode})`)
                  .join(' · ')}
                . Your original file will not be modified.
              </AlertDescription>
            </Alert>
          ) : null}

          <Tabs className="grid w-full content-start gap-5" defaultValue="destinations">
            <TabsList className="grid h-10 w-full grid-cols-2 rounded-xl bg-muted/60 p-1 sm:grid-cols-4">
              <TabsTrigger className="gap-1.5 rounded-lg text-xs font-medium" value="destinations">
                <ShareNetworkIcon className="size-3.5" />
                Destinations ({selectedPlacements.length})
              </TabsTrigger>
              <TabsTrigger className="gap-1.5 rounded-lg text-xs font-medium" value="edit">
                <SlidersHorizontalIcon className="size-3.5" />
                Edit &amp; Reframe
              </TabsTrigger>
              <TabsTrigger className="gap-1.5 rounded-lg text-xs font-medium" value="audio-brand">
                <WaveformIcon className="size-3.5" />
                Audio &amp; Brand
              </TabsTrigger>
              <TabsTrigger
                className="gap-1.5 rounded-lg text-xs font-medium"
                value="captions-clips"
              >
                <ClosedCaptioningIcon className="size-3.5" />
                Captions &amp; Clips ({captions.length})
              </TabsTrigger>
            </TabsList>

            <TabsContent value="destinations">
              <DestinationMatrixPanel
                facts={sourceFacts}
                hasCoverSelected={Boolean(capturedCover || Object.keys(aiCoversByAspect).length > 0)}
                onTogglePlacement={togglePlacement}
                selectedPlacements={selectedPlacements}
              />
            </TabsContent>

            <TabsContent className="grid gap-4" value="edit">
              {/* Trim / Split / Join */}
              <Card className="rounded-xl border-border/70 bg-card/70 shadow-none">
                <CardHeader className="pb-3">
                  <CardTitle className="text-base">Trim, Split &amp; Join Segments</CardTitle>
                  <CardDescription>
                    Keep one trimmed range or join multiple segments with synchronized audio/video.
                    Empty means keep the full original length.
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid gap-3">
                  <div className="flex flex-wrap gap-2">
                    <Button
                      disabled={!sourceFile}
                      onClick={() => {
                        const dur = Math.max(5_000, durationMs || 15_000)
                        setRecipe((prev) => ({
                          ...prev,
                          segments: [
                            ...prev.segments,
                            {
                              id: `seg-${Date.now()}`,
                              label: `Segment ${prev.segments.length + 1}`,
                              startMs: 0,
                              endMs: Math.min(dur, 15_000),
                            },
                          ],
                        }))
                      }}
                      size="sm"
                      variant="outline"
                    >
                      + Add segment
                    </Button>
                    {recipe.segments.length > 0 ? (
                      <Button
                        onClick={() => setRecipe((prev) => ({ ...prev, segments: [] }))}
                        size="sm"
                        variant="ghost"
                      >
                        Reset to full length
                      </Button>
                    ) : null}
                  </div>
                  {recipe.segments.map((seg, idx) => (
                    <div
                      className="grid items-end gap-2 rounded border border-border p-2.5 sm:grid-cols-[1fr_110px_110px_auto]"
                      key={seg.id}
                    >
                      <div className="grid gap-1">
                        <Label className="text-xs" htmlFor={`seg-label-${seg.id}`}>
                          Segment {idx + 1}
                        </Label>
                        <Input
                          id={`seg-label-${seg.id}`}
                          onChange={(e) => {
                            const next = [...recipe.segments]
                            next[idx] = { ...seg, label: e.target.value }
                            setRecipe((prev) => ({ ...prev, segments: next }))
                          }}
                          value={seg.label ?? ''}
                        />
                      </div>
                      <div className="grid gap-1">
                        <Label className="text-xs" htmlFor={`seg-start-${seg.id}`}>
                          Start (s)
                        </Label>
                        <Input
                          id={`seg-start-${seg.id}`}
                          min={0}
                          onChange={(e) => {
                            const v = Number(e.target.value)
                            if (!Number.isFinite(v) || v < 0) return
                            const startMs = Math.round(v * 1000)
                            const next = [...recipe.segments]
                            next[idx] = {
                              ...seg,
                              startMs,
                              endMs: Math.max(seg.endMs, startMs + 500),
                            }
                            setRecipe((prev) => ({ ...prev, segments: next }))
                          }}
                          step="0.5"
                          type="number"
                          value={(seg.startMs / 1000).toFixed(1)}
                        />
                      </div>
                      <div className="grid gap-1">
                        <Label className="text-xs" htmlFor={`seg-end-${seg.id}`}>
                          End (s)
                        </Label>
                        <Input
                          id={`seg-end-${seg.id}`}
                          min={0.5}
                          onChange={(e) => {
                            const v = Number(e.target.value)
                            if (!Number.isFinite(v) || v <= 0) return
                            const next = [...recipe.segments]
                            next[idx] = {
                              ...seg,
                              endMs: Math.max(seg.startMs + 500, Math.round(v * 1000)),
                            }
                            setRecipe((prev) => ({ ...prev, segments: next }))
                          }}
                          step="0.5"
                          type="number"
                          value={(seg.endMs / 1000).toFixed(1)}
                        />
                      </div>
                      <Button
                        onClick={() =>
                          setRecipe((prev) => ({
                            ...prev,
                            segments: prev.segments.filter((s) => s.id !== seg.id),
                          }))
                        }
                        size="sm"
                        variant="ghost"
                      >
                        Remove
                      </Button>
                    </div>
                  ))}
                </CardContent>
              </Card>

              {/* Framing, Aspect Ratio, Rotation & Compression */}
              <Card className="rounded-xl border-border/70 bg-card/70 shadow-none">
                <CardHeader className="pb-3">
                  <CardTitle className="text-base">
                    Reframe, Rotation &amp; Target Compression
                  </CardTitle>
                  <CardDescription>
                    Preserve readable product UI with Blur Pad or Fit/Pad, or crop with an
                    adjustable focal point. Avoids unnecessary upscaling.
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid gap-4">
                  <div className="grid gap-3 sm:grid-cols-3">
                    <div className="grid gap-1.5">
                      <Label>Aspect preset</Label>
                      <Select
                        onValueChange={(v) =>
                          setRecipe((prev) => ({
                            ...prev,
                            aspectPreset: v as AspectPresetId,
                            reframeMode:
                              v !== 'original' && prev.reframeMode === 'original'
                                ? 'blur_pad'
                                : prev.reframeMode,
                          }))
                        }
                        value={recipe.aspectPreset}
                      >
                        <SelectTrigger aria-label="Aspect preset">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="original">Auto per destination</SelectItem>
                          <SelectItem value="9:16">9:16 Vertical (Reels/TikTok/Shorts)</SelectItem>
                          <SelectItem value="16:9">16:9 Widescreen (YouTube/LinkedIn/X)</SelectItem>
                          <SelectItem value="1:1">1:1 Square</SelectItem>
                          <SelectItem value="4:5">4:5 Portrait Feed</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>

                    <div className="grid gap-1.5">
                      <Label>Reframe mode</Label>
                      <Select
                        onValueChange={(v) =>
                          setRecipe((prev) => ({ ...prev, reframeMode: v as ReframeMode }))
                        }
                        value={recipe.reframeMode}
                      >
                        <SelectTrigger aria-label="Reframe mode">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="original">Auto (blur-pad when adapting)</SelectItem>
                          <SelectItem value="blur_pad">
                            Blurred background (keeps full UI)
                          </SelectItem>
                          <SelectItem value="contain">Fit / Pad (solid background)</SelectItem>
                          <SelectItem value="cover">Fill / Crop (uses focal point)</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>

                    <div className="grid gap-1.5">
                      <Label>Rotation</Label>
                      <Select
                        onValueChange={(v) =>
                          setRecipe((prev) => ({
                            ...prev,
                            rotationDeg: Number(v) as 0 | 90 | 180 | 270,
                          }))
                        }
                        value={String(recipe.rotationDeg)}
                      >
                        <SelectTrigger aria-label="Rotation">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="0">0° (Original)</SelectItem>
                          <SelectItem value="90">90° Clockwise</SelectItem>
                          <SelectItem value="180">180°</SelectItem>
                          <SelectItem value="270">270° Clockwise</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                  </div>

                  {recipe.reframeMode === 'cover' ? (
                    <div className="grid gap-3 sm:grid-cols-2">
                      <div className="grid gap-1.5">
                        <Label>Focal point X ({Math.round(recipe.focusX * 100)}%)</Label>
                        <Slider
                          max={100}
                          min={0}
                          onValueChange={([v]) =>
                            setRecipe((prev) => ({ ...prev, focusX: (v ?? 50) / 100 }))
                          }
                          value={[recipe.focusX * 100]}
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label>Focal point Y ({Math.round(recipe.focusY * 100)}%)</Label>
                        <Slider
                          max={100}
                          min={0}
                          onValueChange={([v]) =>
                            setRecipe((prev) => ({ ...prev, focusY: (v ?? 50) / 100 }))
                          }
                          value={[recipe.focusY * 100]}
                        />
                      </div>
                    </div>
                  ) : null}

                  <div className="grid gap-3 border-t border-border pt-3 sm:grid-cols-3">
                    <div className="grid gap-1.5">
                      <Label>Compression mode</Label>
                      <Select
                        onValueChange={(v) =>
                          setRecipe((prev) => ({
                            ...prev,
                            rateMode: v as 'profile' | 'crf' | 'target_mb',
                            targetMb: v === 'target_mb' ? (prev.targetMb ?? 25) : prev.targetMb,
                          }))
                        }
                        value={recipe.rateMode}
                      >
                        <SelectTrigger aria-label="Compression mode">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="profile">Destination profile (recommended)</SelectItem>
                          <SelectItem value="crf">Custom quality (CRF)</SelectItem>
                          <SelectItem value="target_mb">Target file size (2-pass MB)</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>

                    {recipe.rateMode === 'crf' ? (
                      <div className="grid gap-1.5">
                        <Label>Quality CRF ({recipe.crf})</Label>
                        <Slider
                          max={34}
                          min={18}
                          onValueChange={([v]) => setRecipe((prev) => ({ ...prev, crf: v ?? 22 }))}
                          value={[recipe.crf]}
                        />
                      </div>
                    ) : null}

                    {recipe.rateMode === 'target_mb' ? (
                      <div className="grid gap-1.5">
                        <Label htmlFor="video-target-mb">Target size (MB)</Label>
                        <Input
                          id="video-target-mb"
                          max={500}
                          min={1}
                          onChange={(e) => {
                            const v = Number(e.target.value)
                            if (Number.isFinite(v) && v >= 1) {
                              setRecipe((prev) => ({ ...prev, targetMb: Math.min(500, v) }))
                            }
                          }}
                          type="number"
                          value={recipe.targetMb ?? 25}
                        />
                      </div>
                    ) : null}

                    <div className="flex items-center gap-2 pt-5">
                      <Checkbox
                        checked={recipe.avoidUpscale}
                        id="video-avoid-upscale"
                        onCheckedChange={(checked) =>
                          setRecipe((prev) => ({ ...prev, avoidUpscale: checked === true }))
                        }
                      />
                      <Label htmlFor="video-avoid-upscale">Avoid upscaling smaller sources</Label>
                    </div>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent className="grid gap-4" value="audio-brand">
              {/* Audio Controls */}
              <Card className="rounded-xl border-border/70 bg-card/70 shadow-none">
                <CardHeader className="pb-3">
                  <CardTitle className="text-base">Audio Mixing &amp; Loudness</CardTitle>
                  <CardDescription>
                    Mute, adjust gain, apply EBU R128 loudness normalization, add smooth fades, or
                    mix optional background music / voice-over.
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid gap-4">
                  <div className="flex flex-wrap items-center gap-6">
                    <div className="flex items-center gap-2">
                      <Switch
                        checked={recipe.audio.mute}
                        id="audio-mute"
                        onCheckedChange={(mute) =>
                          setRecipe((prev) => ({ ...prev, audio: { ...prev.audio, mute } }))
                        }
                      />
                      <Label htmlFor="audio-mute">Mute original audio</Label>
                    </div>
                    <div className="flex items-center gap-2">
                      <Switch
                        checked={recipe.audio.normalizeLoudness}
                        disabled={recipe.audio.mute}
                        id="audio-loudnorm"
                        onCheckedChange={(normalizeLoudness) =>
                          setRecipe((prev) => ({
                            ...prev,
                            audio: { ...prev.audio, normalizeLoudness },
                          }))
                        }
                      />
                      <Label htmlFor="audio-loudnorm">Normalize loudness (-16 LUFS)</Label>
                    </div>
                  </div>

                  {!recipe.audio.mute ? (
                    <div className="grid gap-3 sm:grid-cols-3">
                      <div className="grid gap-1.5">
                        <Label>
                          Source gain ({recipe.audio.gainDb > 0 ? '+' : ''}
                          {recipe.audio.gainDb} dB)
                        </Label>
                        <Slider
                          max={18}
                          min={-24}
                          onValueChange={([v]) =>
                            setRecipe((prev) => ({
                              ...prev,
                              audio: { ...prev.audio, gainDb: v ?? 0 },
                            }))
                          }
                          step={1}
                          value={[recipe.audio.gainDb]}
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label htmlFor="audio-fade-in">Fade in (ms)</Label>
                        <Input
                          id="audio-fade-in"
                          max={10000}
                          min={0}
                          onChange={(e) =>
                            setRecipe((prev) => ({
                              ...prev,
                              audio: {
                                ...prev.audio,
                                fadeInMs: Math.max(0, Number(e.target.value) || 0),
                              },
                            }))
                          }
                          step={100}
                          type="number"
                          value={recipe.audio.fadeInMs}
                        />
                      </div>
                      <div className="grid gap-1.5">
                        <Label htmlFor="audio-fade-out">Fade out (ms)</Label>
                        <Input
                          id="audio-fade-out"
                          max={10000}
                          min={0}
                          onChange={(e) =>
                            setRecipe((prev) => ({
                              ...prev,
                              audio: {
                                ...prev.audio,
                                fadeOutMs: Math.max(0, Number(e.target.value) || 0),
                              },
                            }))
                          }
                          step={100}
                          type="number"
                          value={recipe.audio.fadeOutMs}
                        />
                      </div>
                    </div>
                  ) : null}

                  <div className="grid gap-2 border-t border-border pt-3">
                    <Label>Optional music or voice-over track</Label>
                    <FileDropZone
                      accept={{
                        'audio/mpeg': ['.mp3'],
                        'audio/wav': ['.wav'],
                        'audio/mp4': ['.m4a'],
                        'audio/aac': ['.aac'],
                        'audio/ogg': ['.ogg'],
                      }}
                      hint="Mixed underneath or in place of source audio (MP3, WAV, M4A, AAC, OGG)"
                      label="Add music or voice-over track"
                      maxSize={50 * 1024 * 1024}
                      onFiles={([file]) => setExtraAudioFile(file ?? null)}
                      onRemove={() => setExtraAudioFile(null)}
                      preview={extraAudioFile ? <span>{extraAudioFile.name}</span> : null}
                    />
                    {extraAudioFile ? (
                      <div className="grid gap-1.5 sm:max-w-xs">
                        <Label>Track mix level ({recipe.audio.extraAudioGainDb} dB)</Label>
                        <Slider
                          max={6}
                          min={-30}
                          onValueChange={([v]) =>
                            setRecipe((prev) => ({
                              ...prev,
                              audio: { ...prev.audio, extraAudioGainDb: v ?? -10 },
                            }))
                          }
                          value={[recipe.audio.extraAudioGainDb]}
                        />
                      </div>
                    ) : null}
                  </div>
                </CardContent>
              </Card>

              {/* Brand Kit Treatment */}
              <Card className="rounded-xl border-border/70 bg-card/70 shadow-none">
                <CardHeader className="pb-3">
                  <CardTitle className="text-base">
                    Brand Kit Watermark, Text &amp; Intro/Outro Cards
                  </CardTitle>
                  <CardDescription>
                    Apply consistent brand badge, release callout text, and optional intro/outro
                    title cards.
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid gap-4">
                  <div className="flex items-center gap-2">
                    <Switch
                      checked={brand.enabled}
                      id="brand-treatment-enabled"
                      onCheckedChange={(enabled) => setBrand((prev) => ({ ...prev, enabled }))}
                    />
                    <Label htmlFor="brand-treatment-enabled">
                      Enable brand treatment on exports
                    </Label>
                  </div>

                  {brand.enabled ? (
                    <div className="grid gap-3">
                      <div className="grid gap-3 sm:grid-cols-3">
                        <div className="grid gap-1.5">
                          <Label htmlFor="brand-badge-name">Brand badge text</Label>
                          <Input
                            id="brand-badge-name"
                            maxLength={80}
                            onChange={(e) =>
                              setBrand((prev) => ({ ...prev, brandName: e.target.value }))
                            }
                            placeholder="Shots"
                            value={brand.brandName}
                          />
                        </div>
                        <div className="grid gap-1.5">
                          <Label htmlFor="brand-callout-text">Lower-third / release text</Label>
                          <Input
                            id="brand-callout-text"
                            maxLength={120}
                            onChange={(e) =>
                              setBrand((prev) => ({ ...prev, overlayText: e.target.value }))
                            }
                            placeholder="Now shipping in v2.4"
                            value={brand.overlayText}
                          />
                        </div>
                        <div className="grid gap-1.5">
                          <Label>Badge corner</Label>
                          <Select
                            onValueChange={(v) =>
                              setBrand((prev) => ({
                                ...prev,
                                logoPosition: v as BrandTreatment['logoPosition'],
                              }))
                            }
                            value={brand.logoPosition}
                          >
                            <SelectTrigger aria-label="Badge position">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="top-right">Top right</SelectItem>
                              <SelectItem value="top-left">Top left</SelectItem>
                              <SelectItem value="bottom-right">Bottom right</SelectItem>
                              <SelectItem value="bottom-left">Bottom left</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                      </div>

                      <div className="grid gap-3 border-t border-border pt-3 sm:grid-cols-2">
                        <div className="grid gap-2 rounded border border-border p-3">
                          <div className="flex items-center gap-2">
                            <Checkbox
                              checked={brand.introCard.enabled}
                              id="brand-intro-enabled"
                              onCheckedChange={(checked) =>
                                setBrand((prev) => ({
                                  ...prev,
                                  introCard: { ...prev.introCard, enabled: checked === true },
                                }))
                              }
                            />
                            <Label htmlFor="brand-intro-enabled">Add intro title card (2s)</Label>
                          </div>
                          {brand.introCard.enabled ? (
                            <div className="grid gap-2">
                              <Input
                                aria-label="Intro title"
                                onChange={(e) =>
                                  setBrand((prev) => ({
                                    ...prev,
                                    introCard: { ...prev.introCard, title: e.target.value },
                                  }))
                                }
                                placeholder="Intro headline"
                                value={brand.introCard.title}
                              />
                              <Input
                                aria-label="Intro subtitle"
                                onChange={(e) =>
                                  setBrand((prev) => ({
                                    ...prev,
                                    introCard: { ...prev.introCard, subtitle: e.target.value },
                                  }))
                                }
                                placeholder="Optional subtitle"
                                value={brand.introCard.subtitle}
                              />
                            </div>
                          ) : null}
                        </div>

                        <div className="grid gap-2 rounded border border-border p-3">
                          <div className="flex items-center gap-2">
                            <Checkbox
                              checked={brand.outroCard.enabled}
                              id="brand-outro-enabled"
                              onCheckedChange={(checked) =>
                                setBrand((prev) => ({
                                  ...prev,
                                  outroCard: { ...prev.outroCard, enabled: checked === true },
                                }))
                              }
                            />
                            <Label htmlFor="brand-outro-enabled">Add outro CTA card (2s)</Label>
                          </div>
                          {brand.outroCard.enabled ? (
                            <div className="grid gap-2">
                              <Input
                                aria-label="Outro title"
                                onChange={(e) =>
                                  setBrand((prev) => ({
                                    ...prev,
                                    outroCard: { ...prev.outroCard, title: e.target.value },
                                  }))
                                }
                                placeholder="Try it today"
                                value={brand.outroCard.title}
                              />
                              <Input
                                aria-label="Outro subtitle"
                                onChange={(e) =>
                                  setBrand((prev) => ({
                                    ...prev,
                                    outroCard: { ...prev.outroCard, subtitle: e.target.value },
                                  }))
                                }
                                placeholder="yourproduct.com"
                                value={brand.outroCard.subtitle}
                              />
                            </div>
                          ) : null}
                        </div>
                      </div>
                    </div>
                  ) : null}
                </CardContent>
              </Card>
            </TabsContent>

            <TabsContent value="captions-clips">
              <CaptionsAndClipsPanel
                burnInCaptions={recipe.burnInCaptions}
                captions={captions}
                captionStyle={captionStyle}
                clips={clips}
                durationMs={durationMs}
                onApplyClipToSegments={(segments) => {
                  setRecipe((prev) => ({ ...prev, segments }))
                  toast.success('Loaded clip range into timeline segments.')
                }}
                onBurnInCaptionsChange={(burnInCaptions) =>
                  setRecipe((prev) => ({ ...prev, burnInCaptions }))
                }
                onCaptionsChange={setCaptions}
                onCaptionStyleChange={setCaptionStyle}
                onClipsChange={setClips}
                onTranslationsChange={setTranslations}
                sourceFile={sourceFile}
                translations={translations}
              />
            </TabsContent>
          </Tabs>
        </div>
      </div>
    </div>
  )
}
