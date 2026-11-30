import type { DraftChannel } from '@/lib/write/document'
import type { AccountStanding } from '@/lib/write/capabilities'
import {
  DESTINATION_MEDIA,
  LABELS,
  SHOTS_VIDEO_INGESTION_MAX_BYTES,
  VIDEO_PROFILES,
  clock,
  type DestinationCaptionRules,
  type DestinationMedia,
  type VideoProfileRule,
} from '@/lib/write/media-rules'
import { MAX_FILE_BYTES as BROWSER_MAX_FILE_BYTES } from '@/lib/video-compression/settings'

/**
 * Destination-aware video compatibility engine.
 *
 * Reads the exact same limits (`server/internal/medialimits/limits.json`) that
 * Go enforces at schedule time, separates browser / Shots ingestion / provider
 * ceilings explicitly, distinguishes mandatory blockers from quality
 * recommendations, and proposes transparent edits without ever silently
 * mutating the original asset.
 */

/** Every supported destination placement in Video Studio. */
export type VideoPlacementId =
  | 'instagram-reel'
  | 'instagram-story'
  | 'facebook-feed'
  | 'facebook-story'
  | 'youtube-video'
  | 'youtube-short'
  | 'tiktok-direct'
  | 'tiktok-app'
  | 'linkedin'
  | 'x'
  | 'threads'
  | 'bluesky'
  | 'mastodon'
  | 'pinterest-video'
  | 'gmb'

/** Aspect presets useful across all supported video platforms. */
export type AspectPresetId = 'original' | '9:16' | '16:9' | '1:1' | '4:5'

/** Metadata probed or known for the source or derived video. */
export interface SourceVideoFacts {
  bytes: number
  durationMs: number | null
  width: number | null
  height: number | null
  fps?: number | null
  mimeType: string
  hasAudio?: boolean | null
  faststart?: boolean | null
  fileName?: string
}

/** Definition of one destination placement for video preparation. */
export interface VideoPlacementTarget {
  id: VideoPlacementId
  channel: DraftChannel
  placement?: 'story'
  label: string
  shortLabel: string
  profileName: string
  profile: VideoProfileRule
  recommendedAspect: AspectPresetId
  targetCanvas: { width: number; height: number } | null
  supportsVideo: boolean
  supportsCover: boolean
  requiresCover: boolean
  coverMaxBytes: number | null
  captions: DestinationCaptionRules | null
  apiNote: string
}

/** A single compatibility issue or recommendation. */
export interface CompatibilityFinding {
  code:
    | 'unsupported_destination'
    | 'browser_limit'
    | 'shots_ingestion_limit'
    | 'provider_size'
    | 'provider_format'
    | 'provider_duration_min'
    | 'provider_duration_max'
    | 'account_limit'
    | 'cover_required'
    | 'aspect_mismatch'
    | 'resolution_high'
    | 'fps_high'
    | 'faststart_missing'
    | 'placement_caveat'
  tier: 'browser' | 'shots' | 'provider' | 'account'
  severity: 'blocker' | 'recommendation'
  message: string
  proposedAction?: string
}

/** Full compatibility report for one placement against a video. */
export interface PlacementCompatibilityReport {
  target: VideoPlacementTarget
  status: 'compatible' | 'needs_changes' | 'unsupported'
  blockers: CompatibilityFinding[]
  recommendations: CompatibilityFinding[]
  proposedChanges: string[]
  effectiveMaxBytes: number | null
  effectiveMaxMs: number | null
}

/** Three-tier limit summary shown before processing. */
export interface TieredLimitSummary {
  browserMaxBytes: number
  browserCopyFallbackBytes: number
  shotsIngestionMaxBytes: number
  providerMaxBytes: number | null
  effectiveMaxBytes: number | null
}

const ASPECT_CANVAS: Record<
  Exclude<AspectPresetId, 'original'>,
  { width: number; height: number }
> = {
  '9:16': { width: 1080, height: 1920 },
  '16:9': { width: 1920, height: 1080 },
  '1:1': { width: 1080, height: 1080 },
  '4:5': { width: 1080, height: 1350 },
}

function getProfile(name: string): VideoProfileRule {
  return VIDEO_PROFILES[name] ?? VIDEO_PROFILES.standard
}

function rulesFor(channel: DraftChannel, placement?: 'story'): DestinationMedia {
  const base = DESTINATION_MEDIA[channel]
  return placement === 'story' && base.story ? { ...base.story } : base
}

/** Ordered catalog of all 15 destination placements across the 11 Shots channels. */
export const VIDEO_PLACEMENTS: readonly VideoPlacementTarget[] = [
  {
    id: 'instagram-reel',
    channel: 'instagram',
    label: 'Instagram Reel',
    shortLabel: 'IG Reel',
    profileName: 'instagram',
    profile: getProfile('instagram'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: false,
    coverMaxBytes: DESTINATION_MEDIA.instagram.cover?.maxBytes ?? null,
    captions: null,
    apiNote:
      'Reels publish via Graph API media_type=REELS (H.264/HEVC MP4/MOV, 3s–15m, max 300 MB). Burned-in captions recommended.',
  },
  {
    id: 'instagram-story',
    channel: 'instagram',
    placement: 'story',
    label: 'Instagram Story',
    shortLabel: 'IG Story',
    profileName: 'instagram-story',
    profile: getProfile('instagram-story'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Instagram Stories accept 3s–60s video (max 100 MB), no caption text or first comment.',
  },
  {
    id: 'tiktok-direct',
    channel: 'tiktok',
    label: 'TikTok (Direct Post)',
    shortLabel: 'TikTok Direct',
    profileName: 'tiktok',
    profile: getProfile('tiktok'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Direct Post requires verified creator privacy/interaction choices, explicit consent, and supports cover frame timestamp (video_cover_timestamp_ms).',
  },
  {
    id: 'tiktok-app',
    channel: 'tiktok',
    label: 'TikTok (Send to App Draft)',
    shortLabel: 'TikTok App',
    profileName: 'tiktok',
    profile: getProfile('tiktok'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Sends video to the TikTok mobile inbox draft; privacy, cover, and disclosures are finalized in the TikTok app.',
  },
  {
    id: 'youtube-video',
    channel: 'youtube',
    label: 'YouTube Video',
    shortLabel: 'YouTube 16:9',
    profileName: 'youtube',
    profile: getProfile('youtube'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: false,
    coverMaxBytes: DESTINATION_MEDIA.youtube.cover?.maxBytes ?? null,
    captions: DESTINATION_MEDIA.youtube.captions ?? null,
    apiNote:
      'Supports custom thumbnail (up to 20 MB in Shots), privacy/audience/synthetic disclosure, and native SRT/WebVTT caption tracks via captions.insert.',
  },
  {
    id: 'youtube-short',
    channel: 'youtube',
    label: 'YouTube Vertical (Shorts-eligible)',
    shortLabel: 'YT Vertical',
    profileName: 'youtube-short',
    profile: getProfile('youtube-short'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: false,
    coverMaxBytes: DESTINATION_MEDIA.youtube.cover?.maxBytes ?? null,
    captions: DESTINATION_MEDIA.youtube.captions ?? null,
    apiNote:
      'Prepared as 9:16 vertical (≤ 3 min) for Shorts eligibility. YouTube Data API v3 does not expose a guaranteed Shorts flag; YouTube classifies placement after upload.',
  },
  {
    id: 'linkedin',
    channel: 'linkedin',
    label: 'LinkedIn Video',
    shortLabel: 'LinkedIn',
    profileName: 'linkedin',
    profile: getProfile('linkedin'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: false,
    coverMaxBytes: DESTINATION_MEDIA.linkedin.cover?.maxBytes ?? null,
    captions: DESTINATION_MEDIA.linkedin.captions ?? null,
    apiNote:
      'Supports custom JPEG/PNG thumbnail (≤ 5 MB) and one English-only SRT caption track via LinkedIn Videos API.',
  },
  {
    id: 'x',
    channel: 'x',
    label: 'X Video',
    shortLabel: 'X',
    profileName: 'x',
    profile: getProfile('x'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Duration depends on verified X account standing (standard accounts: up to 20:00 in limits.json; verified Premium/long-video accounts allow longer clips within the 512 MB cap).',
  },
  {
    id: 'threads',
    channel: 'threads',
    label: 'Threads Video',
    shortLabel: 'Threads',
    profileName: 'threads',
    profile: getProfile('threads'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Threads accepts MP4/MOV videos up to 5 minutes and 1 GB at Meta (capped at 512 MiB by Shots upload ingestion, up to 1920px wide).',
  },
  {
    id: 'facebook-feed',
    channel: 'facebook',
    label: 'Facebook Page Video',
    shortLabel: 'FB Video',
    profileName: 'facebook',
    profile: getProfile('facebook'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote: 'Facebook Page feed video (MP4 only in Shots, up to 512 MiB upload ingestion).',
  },
  {
    id: 'facebook-story',
    channel: 'facebook',
    placement: 'story',
    label: 'Facebook Page Story',
    shortLabel: 'FB Story',
    profileName: 'facebook-story',
    profile: getProfile('facebook-story'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Facebook Page Stories accept 3s–60s vertical MP4 video (up to 512 MiB in Shots), no caption text.',
  },
  {
    id: 'bluesky',
    channel: 'bluesky',
    label: 'Bluesky Video',
    shortLabel: 'Bluesky',
    profileName: 'bluesky',
    profile: getProfile('bluesky'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: DESTINATION_MEDIA.bluesky.captions ?? null,
    apiNote:
      'MP4 only, up to 3 minutes and 300 MB (bounded by PDS blob limit, daily upload quota, and email verification). Supports up to 20 native WebVTT caption tracks (≤ 20 KB each).',
  },
  {
    id: 'mastodon',
    channel: 'mastodon',
    label: 'Mastodon Video',
    shortLabel: 'Mastodon',
    profileName: 'mastodon',
    profile: getProfile('mastodon'),
    recommendedAspect: '16:9',
    targetCanvas: ASPECT_CANVAS['16:9'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: false,
    coverMaxBytes: DESTINATION_MEDIA.mastodon.cover?.maxBytes ?? null,
    captions: null,
    apiNote:
      'Supports optional JPEG/PNG thumbnail upload. Custom Mastodon servers advertise their own byte and FPS limits via /api/v2/instance.',
  },
  {
    id: 'pinterest-video',
    channel: 'pinterest',
    label: 'Pinterest Video Pin',
    shortLabel: 'Pinterest',
    profileName: 'pinterest',
    profile: getProfile('pinterest'),
    recommendedAspect: '9:16',
    targetCanvas: ASPECT_CANVAS['9:16'],
    supportsVideo: true,
    supportsCover: true,
    requiresCover: true,
    coverMaxBytes: DESTINATION_MEDIA.pinterest.cover?.maxBytes ?? null,
    captions: null,
    apiNote:
      'Pinterest Video Pins require a board selection and a JPEG/PNG cover image (4s–15m MP4/MOV).',
  },
  {
    id: 'gmb',
    channel: 'gmb',
    label: 'Google Business Profile',
    shortLabel: 'Google Business',
    profileName: 'standard',
    profile: getProfile('standard'),
    recommendedAspect: '16:9',
    targetCanvas: null,
    supportsVideo: false,
    supportsCover: false,
    requiresCover: false,
    coverMaxBytes: null,
    captions: null,
    apiNote:
      'Google Business Profile Local Posts API v4 supports PHOTO media only; video posts are unsupported.',
  },
]

const PLACEMENT_BY_ID = new Map(VIDEO_PLACEMENTS.map((p) => [p.id, p]))

/** Look up one placement definition by id. */
export function getVideoPlacement(id: VideoPlacementId): VideoPlacementTarget {
  const found = PLACEMENT_BY_ID.get(id)
  if (!found) throw new Error(`Unknown video placement: ${id}`)
  return found
}

/** Parse an aspect ratio label like "9:16" into a numeric ratio, or null for "original". */
export function aspectRatioValue(preset: AspectPresetId): number | null {
  switch (preset) {
    case '9:16':
      return 9 / 16
    case '16:9':
      return 16 / 9
    case '1:1':
      return 1
    case '4:5':
      return 4 / 5
    default:
      return null
  }
}

/** Return standard 1080p-class canvas dimensions for an aspect preset. */
export function canvasForAspectPreset(
  preset: AspectPresetId
): { width: number; height: number } | null {
  return preset === 'original' ? null : ASPECT_CANVAS[preset]
}

/** Compute the three distinct upload/processing size ceilings for a placement. */
export function tieredLimitSummary(
  placementId: VideoPlacementId,
  standing?: AccountStanding
): TieredLimitSummary {
  const target = getVideoPlacement(placementId)
  const rules = rulesFor(target.channel, target.placement)
  let providerMax = rules.video?.maxBytes ?? null
  if (target.channel === 'mastodon' && standing?.mastodonVideoMaxBytes) {
    providerMax =
      providerMax === null
        ? standing.mastodonVideoMaxBytes
        : Math.min(providerMax, standing.mastodonVideoMaxBytes)
  }
  if (target.channel === 'bluesky' && standing?.blueskyVideoMaxBytes) {
    providerMax =
      providerMax === null
        ? standing.blueskyVideoMaxBytes
        : Math.min(providerMax, standing.blueskyVideoMaxBytes)
  }
  const effectiveMaxBytes =
    providerMax === null ? null : Math.min(providerMax, SHOTS_VIDEO_INGESTION_MAX_BYTES)
  return {
    browserMaxBytes: BROWSER_MAX_FILE_BYTES,
    browserCopyFallbackBytes: 400 * 1024 * 1024,
    shotsIngestionMaxBytes: SHOTS_VIDEO_INGESTION_MAX_BYTES,
    providerMaxBytes: providerMax,
    effectiveMaxBytes,
  }
}

function mb(bytes: number): string {
  return `${(bytes / 1_000_000).toFixed(bytes >= 10_000_000 ? 0 : 1)} MB`
}

/**
 * Evaluate compatibility for one placement against the current video and optional
 * verified account standing. Never silently trims, crops, or mutes.
 */
export function analyzePlacementCompatibility(
  placementId: VideoPlacementId,
  facts: SourceVideoFacts,
  options?: {
    standing?: AccountStanding
    hasCoverSelected?: boolean
  }
): PlacementCompatibilityReport {
  const target = getVideoPlacement(placementId)
  const rules = rulesFor(target.channel, target.placement)
  const blockers: CompatibilityFinding[] = []
  const recommendations: CompatibilityFinding[] = []
  const proposedChanges: string[] = []

  if (!target.supportsVideo || !rules.video) {
    blockers.push({
      code: 'unsupported_destination',
      tier: 'provider',
      severity: 'blocker',
      message: `${LABELS[target.channel]} does not support video posts through its publishing API.`,
    })
    return {
      target,
      status: 'unsupported',
      blockers,
      recommendations,
      proposedChanges,
      effectiveMaxBytes: null,
      effectiveMaxMs: null,
    }
  }

  const video = rules.video
  const standing = options?.standing
  const limits = tieredLimitSummary(placementId, standing)

  // 1. Browser processing ceiling vs Shots ingestion ceiling vs provider ceiling.
  if (facts.bytes > limits.browserMaxBytes) {
    blockers.push({
      code: 'browser_limit',
      tier: 'browser',
      severity: 'blocker',
      message: `Source file (${mb(facts.bytes)}) exceeds the 1 GB browser processing limit.`,
      proposedAction: 'Trim or compress externally before importing, or use a smaller source file.',
    })
  }
  if (facts.bytes > limits.shotsIngestionMaxBytes) {
    blockers.push({
      code: 'shots_ingestion_limit',
      tier: 'shots',
      severity: 'blocker',
      message: `Source file (${mb(facts.bytes)}) exceeds Shots' 512 MiB workspace storage ingestion ceiling.`,
      proposedAction:
        'Export a compressed MP4 variant under 512 MiB before uploading to the library.',
    })
    proposedChanges.push(
      `Compress output under ${mb(limits.effectiveMaxBytes ?? limits.shotsIngestionMaxBytes)}`
    )
  } else if (limits.providerMaxBytes && facts.bytes > limits.providerMaxBytes) {
    blockers.push({
      code: 'provider_size',
      tier: 'provider',
      severity: 'blocker',
      message: `${target.label} accepts videos up to ${mb(limits.providerMaxBytes)}; this file is ${mb(facts.bytes)}.`,
      proposedAction: `Compress to target size under ${mb(limits.providerMaxBytes)}.`,
    })
    proposedChanges.push(`Target-size encode under ${mb(limits.providerMaxBytes)}`)
  }

  // 2. Container format check.
  const normalizedMime = facts.mimeType.toLowerCase()
  if (normalizedMime && !normalizedMime.endsWith('/*') && !video.formats.includes(normalizedMime)) {
    blockers.push({
      code: 'provider_format',
      tier: 'provider',
      severity: 'blocker',
      message: `${target.label} requires ${video.formats.map((f) => f.replace('video/', '').toUpperCase()).join(' or ')}; source is ${normalizedMime}.`,
      proposedAction: 'Re-encode to H.264 / AAC MP4 with +faststart.',
    })
    proposedChanges.push('Convert container to MP4 (H.264 + AAC)')
  }

  // 3. Duration check (with verified account overrides for X & TikTok & YouTube Shorts guidance).
  let effectiveMaxMs = video.maxMs && video.maxMs > 0 ? video.maxMs : null
  if (target.id === 'youtube-short') {
    effectiveMaxMs = effectiveMaxMs ? Math.min(effectiveMaxMs, 180_000) : 180_000
  }
  if (target.channel === 'x' && standing?.xVideoMaxSeconds && standing.xVideoMaxSeconds > 0) {
    effectiveMaxMs = standing.xVideoMaxSeconds * 1000
  }
  if (
    target.channel === 'tiktok' &&
    standing?.tiktokCreator?.maxDurationSeconds &&
    standing.tiktokCreator.maxDurationSeconds > 0
  ) {
    effectiveMaxMs = Math.min(
      effectiveMaxMs ?? standing.tiktokCreator.maxDurationSeconds * 1000,
      standing.tiktokCreator.maxDurationSeconds * 1000
    )
  }

  if (facts.durationMs !== null && facts.durationMs > 0) {
    if (video.minMs && facts.durationMs < video.minMs) {
      blockers.push({
        code: 'provider_duration_min',
        tier: 'provider',
        severity: 'blocker',
        message: `${target.label} requires at least ${clock(video.minMs)}; source is ${clock(facts.durationMs)}.`,
        proposedAction: 'Add an intro/outro card or choose a longer clip.',
      })
    }
    if (effectiveMaxMs && facts.durationMs > effectiveMaxMs) {
      const isShorts = target.id === 'youtube-short'
      const finding: CompatibilityFinding = {
        code: 'provider_duration_max',
        tier: 'provider',
        severity: isShorts ? 'recommendation' : 'blocker',
        message: isShorts
          ? `Videos over 3:00 are treated as standard YouTube videos rather than Shorts (source is ${clock(facts.durationMs)}).`
          : `${target.label} allows up to ${clock(effectiveMaxMs)}; source is ${clock(facts.durationMs)}. Shots will never silently trim your video.`,
        proposedAction: `Explicitly trim or create a clip ≤ ${clock(effectiveMaxMs)} in Video Studio.`,
      }
      if (isShorts) recommendations.push(finding)
      else blockers.push(finding)
      proposedChanges.push(`Trim or clip to ≤ ${clock(effectiveMaxMs)} (requires your approval)`)
    }
  }

  // 4. Connected-account standing checks.
  if (target.channel === 'bluesky' && standing?.blueskyVideoCanUpload === false) {
    blockers.push({
      code: 'account_limit',
      tier: 'account',
      severity: 'blocker',
      message:
        'Bluesky reports this account cannot currently upload video (verify account email and daily upload quota).',
    })
  }
  if (
    target.channel === 'x' &&
    standing?.maxWeightedCharacters &&
    standing.xVideoMaxSeconds !== undefined &&
    !standing.xVideoMaxSeconds
  ) {
    blockers.push({
      code: 'account_limit',
      tier: 'account',
      severity: 'blocker',
      message: "Reconnect X to verify this account's video duration allowance before publishing.",
    })
  }

  // 5. Required cover image (Pinterest Video Pins).
  if (target.requiresCover && !options?.hasCoverSelected) {
    blockers.push({
      code: 'cover_required',
      tier: 'provider',
      severity: 'blocker',
      message: `${target.label} requires a JPEG or PNG cover image alongside the video.`,
      proposedAction: 'Extract a frame or upload a custom cover image in Video Studio.',
    })
    proposedChanges.push('Extract a cover image frame for Pinterest')
  }

  // 6. Aspect ratio, resolution, FPS, and faststart recommendations.
  if (facts.width && facts.height) {
    const ratio = facts.width / facts.height
    const spec = video.spec
    if (spec?.minAspect && ratio < spec.minAspect - 0.03) {
      recommendations.push({
        code: 'aspect_mismatch',
        tier: 'provider',
        severity: 'recommendation',
        message: `Source (${facts.width}×${facts.height}) is narrower than ${target.label}'s preferred framing (${target.recommendedAspect}).`,
        proposedAction: `Reframe to ${target.recommendedAspect} using blur-pad or adjustable focal crop.`,
      })
      proposedChanges.push(`Reframe to ${target.recommendedAspect} (blur-pad or focal crop)`)
    } else if (spec?.maxAspect && ratio > spec.maxAspect + 0.03) {
      recommendations.push({
        code: 'aspect_mismatch',
        tier: 'provider',
        severity: 'recommendation',
        message: `Source (${facts.width}×${facts.height}) is wider than ${target.label}'s preferred framing (${target.recommendedAspect}).`,
        proposedAction: `Reframe to ${target.recommendedAspect} with blur-pad (preserves full UI) or focal crop.`,
      })
      proposedChanges.push(
        `Reframe to ${target.recommendedAspect} (blur-pad preserves readable UI)`
      )
    } else if (target.recommendedAspect === '9:16' && ratio > 1.05) {
      recommendations.push({
        code: 'aspect_mismatch',
        tier: 'provider',
        severity: 'recommendation',
        message: `Landscape source (${facts.width}×${facts.height}) will display small on vertical ${target.label} feeds.`,
        proposedAction:
          'Create a 9:16 blur-pad or focal-cropped variant to fill mobile screens cleanly.',
      })
      proposedChanges.push('Create 9:16 vertical variant (blur-pad keeps full product UI readable)')
    }

    const longEdge = Math.max(facts.width, facts.height)
    if (longEdge > target.profile.maxEdge) {
      recommendations.push({
        code: 'resolution_high',
        tier: 'provider',
        severity: 'recommendation',
        message: `Source (${facts.width}×${facts.height}) exceeds ${target.label}'s ${target.profile.maxEdge}px recommended max edge.`,
        proposedAction: `Downscale to max ${target.profile.maxEdge}px (never upscaling smaller sources).`,
      })
      proposedChanges.push(`Downscale to max ${target.profile.maxEdge}px edge`)
    }
  }

  const maxFps =
    target.channel === 'mastodon' && standing?.mastodonVideoMaxFps
      ? Math.min(target.profile.maxFps, standing.mastodonVideoMaxFps)
      : target.profile.maxFps
  if (facts.fps && facts.fps > maxFps + 1) {
    recommendations.push({
      code: 'fps_high',
      tier: 'provider',
      severity: 'recommendation',
      message: `Source frame rate (${Math.round(facts.fps)} fps) exceeds ${target.label}'s ${maxFps} fps ceiling.`,
      proposedAction: `Cap frame rate at ${maxFps} fps.`,
    })
    proposedChanges.push(`Cap frame rate to ${maxFps} fps`)
  }

  if (facts.faststart === false) {
    recommendations.push({
      code: 'faststart_missing',
      tier: 'provider',
      severity: 'recommendation',
      message:
        'MP4 moov atom is at the end of the file; faststart improves playback startup and provider ingestion.',
      proposedAction: 'Remux/encode with +faststart.',
    })
    proposedChanges.push('Write +faststart MP4 container index')
  }

  if (target.id === 'youtube-short') {
    recommendations.push({
      code: 'placement_caveat',
      tier: 'provider',
      severity: 'recommendation',
      message:
        'YouTube determines Shorts placement automatically after upload (vertical/square ≤ 3 min); Shots does not guarantee Shorts classification.',
    })
  }

  return {
    target,
    status: blockers.length > 0 || proposedChanges.length > 0 ? 'needs_changes' : 'compatible',
    blockers,
    recommendations,
    proposedChanges: [...new Set(proposedChanges)],
    effectiveMaxBytes: limits.effectiveMaxBytes,
    effectiveMaxMs,
  }
}

/** Evaluate compatibility across all selected placements at once. */
export function analyzeSelectedPlacements(
  placementIds: readonly VideoPlacementId[],
  facts: SourceVideoFacts,
  standingsByChannel?: Partial<Record<DraftChannel, AccountStanding>>,
  hasCoverSelected?: boolean
): PlacementCompatibilityReport[] {
  return placementIds.map((id) => {
    const target = getVideoPlacement(id)
    return analyzePlacementCompatibility(id, facts, {
      standing: standingsByChannel?.[target.channel],
      hasCoverSelected,
    })
  })
}
