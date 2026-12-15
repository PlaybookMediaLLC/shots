import { z } from 'zod'
import {
  OUTPUT_FILE,
  PASS_LOG_PREFIX,
  targetVideoKbps,
  type VideoInfo,
} from '@/lib/video-compression/settings'
import { VIDEO_PROFILES } from '@/lib/write/media-rules'
import { canvasForAspectPreset, type AspectPresetId } from './compatibility'

/**
 * Deterministic edit recipe + FFmpeg argument builder for Shots Video Studio.
 *
 * Keeps all transforms explicit and user-controlled:
 * - Never silently trims, crops, or mutes without an explicit recipe entry.
 * - Uses fast per-segment input seeking (-ss/-to before -i) so trims jump via
 *   container index instead of decoding from t=0 or buffering raw frames.
 * - Builds video-only Pass 1 filtergraphs in 2-pass target_mb mode so FFmpeg
 *   never fails on unconnected audio filter pads.
 * - Uses 1/8-scale blur_pad (~50x faster than full-resolution gblur).
 */

export const clipSegmentSchema = z
  .object({
    id: z.string().min(1),
    label: z.string().max(80).default('Clip'),
    startMs: z.number().int().min(0),
    endMs: z.number().int().positive(),
  })
  .refine((s) => s.endMs > s.startMs, { message: 'Clip end must be after start.' })

export type ClipSegment = z.infer<typeof clipSegmentSchema>

export const cropRectSchema = z
  .object({
    x: z.number().min(0).max(1),
    y: z.number().min(0).max(1),
    w: z.number().min(0.02).max(1),
    h: z.number().min(0.02).max(1),
  })
  .refine((c) => c.x + c.w <= 1 && c.y + c.h <= 1, {
    message: 'Crop rectangle must lie within [0, 1].',
  })

export type CropRect = z.infer<typeof cropRectSchema>

export const reframeModeSchema = z.enum(['original', 'cover', 'contain', 'blur_pad'])
export type ReframeMode = z.infer<typeof reframeModeSchema>

export const videoAudioEditSchema = z.object({
  mute: z.boolean().default(false),
  gainDb: z.number().min(-24).max(18).default(0),
  fadeInMs: z.number().int().min(0).max(15_000).default(0),
  fadeOutMs: z.number().int().min(0).max(15_000).default(0),
  normalizeLoudness: z.boolean().default(false),
  extraAudioGainDb: z.number().min(-30).max(12).default(-10),
  extraAudioStartMs: z.number().int().min(0).default(0),
})

export type VideoAudioEdit = z.infer<typeof videoAudioEditSchema>

export const titleCardSchema = z.object({
  enabled: z.boolean().default(false),
  title: z.string().max(120).default(''),
  subtitle: z.string().max(180).default(''),
  durationMs: z.number().int().min(500).max(8_000).default(2_000),
  backgroundColor: z
    .string()
    .regex(/^#[0-9a-fA-F]{6}$/)
    .default('#111827'),
  textColor: z
    .string()
    .regex(/^#[0-9a-fA-F]{6}$/)
    .default('#ffffff'),
})

export type TitleCardConfig = z.infer<typeof titleCardSchema>

export const brandTreatmentSchema = z.object({
  enabled: z.boolean().default(false),
  brandName: z.string().max(80).default(''),
  overlayText: z.string().max(120).default(''),
  logoPosition: z
    .enum(['top-left', 'top-right', 'bottom-left', 'bottom-right'])
    .default('top-right'),
  logoOpacity: z.number().min(0.1).max(1).default(0.85),
  accentColor: z
    .string()
    .regex(/^#[0-9a-fA-F]{6}$/)
    .default('#2563eb'),
  introCard: titleCardSchema.default({
    enabled: false,
    title: '',
    subtitle: '',
    durationMs: 2_000,
    backgroundColor: '#111827',
    textColor: '#ffffff',
  }),
  outroCard: titleCardSchema.default({
    enabled: false,
    title: '',
    subtitle: '',
    durationMs: 2_000,
    backgroundColor: '#111827',
    textColor: '#ffffff',
  }),
})

export type BrandTreatment = z.infer<typeof brandTreatmentSchema>

export const videoEditRecipeSchema = z.object({
  segments: z.array(clipSegmentSchema).max(32).default([]),
  rotationDeg: z.union([z.literal(0), z.literal(90), z.literal(180), z.literal(270)]).default(0),
  crop: cropRectSchema.optional(),
  aspectPreset: z.enum(['original', '9:16', '16:9', '1:1', '4:5']).default('original'),
  reframeMode: reframeModeSchema.default('original'),
  focusX: z.number().min(0).max(1).default(0.5),
  focusY: z.number().min(0).max(1).default(0.5),
  padColor: z
    .string()
    .regex(/^#[0-9a-fA-F]{6}$/)
    .default('#0f172a'),
  profileName: z.string().default('standard'),
  rateMode: z.enum(['profile', 'crf', 'target_mb']).default('profile'),
  crf: z.number().int().min(16).max(35).default(22),
  targetMb: z.number().min(1).max(512).optional(),
  maxEdge: z.number().int().min(360).max(3840).optional(),
  maxFps: z.number().int().min(15).max(60).optional(),
  avoidUpscale: z.boolean().default(true),
  audio: videoAudioEditSchema.default({
    mute: false,
    gainDb: 0,
    fadeInMs: 0,
    fadeOutMs: 0,
    normalizeLoudness: false,
    extraAudioGainDb: -10,
    extraAudioStartMs: 0,
  }),
  brand: brandTreatmentSchema.optional(),
  burnInCaptions: z.boolean().default(false),
})

export type VideoEditRecipe = z.infer<typeof videoEditRecipeSchema>

/** Create a default non-destructive recipe (no silent trim, crop, or mute). */
export function createDefaultRecipe(overrides?: Partial<VideoEditRecipe>): VideoEditRecipe {
  return videoEditRecipeSchema.parse(overrides ?? {})
}

function even(v: number): number {
  const n = Math.max(2, Math.floor(v))
  return n - (n % 2)
}

/** Predict output canvas dimensions (accounting for rotation, crop, reframe, and avoidUpscale). */
export function resolveOutputDimensions(
  source: Pick<VideoInfo, 'width' | 'height'>,
  recipe: VideoEditRecipe
): { width: number; height: number } {
  const profile = VIDEO_PROFILES[recipe.profileName] ?? VIDEO_PROFILES.standard
  const maxEdge = recipe.maxEdge ?? profile.maxEdge

  let w = recipe.rotationDeg === 90 || recipe.rotationDeg === 270 ? source.height : source.width
  let h = recipe.rotationDeg === 90 || recipe.rotationDeg === 270 ? source.width : source.height
  if (recipe.crop) {
    w = Math.max(2, Math.round(w * recipe.crop.w))
    h = Math.max(2, Math.round(h * recipe.crop.h))
  }

  const srcLongEdge = Math.max(w, h)
  const hasValidSource = Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0 && srcLongEdge > 0

  if (recipe.aspectPreset !== 'original' && recipe.reframeMode !== 'original') {
    const preset = canvasForAspectPreset(recipe.aspectPreset as AspectPresetId)
    if (preset) {
      const presetLongEdge = Math.max(preset.width, preset.height)
      const capEdge = recipe.avoidUpscale && hasValidSource ? Math.min(maxEdge, srcLongEdge) : maxEdge
      const scale = Math.min(1, capEdge / presetLongEdge)
      return {
        width: even(preset.width * scale),
        height: even(preset.height * scale),
      }
    }
  }

  if (!hasValidSource) {
    const fallbackWidth = even(Math.min(maxEdge, 1920))
    const fallbackHeight = even((fallbackWidth * 9) / 16)
    return { width: fallbackWidth, height: fallbackHeight }
  }

  if (srcLongEdge > maxEdge) {
    const scale = maxEdge / srcLongEdge
    return { width: even(w * scale), height: even(h * scale) }
  }
  if (!recipe.avoidUpscale && srcLongEdge < maxEdge) {
    const scale = maxEdge / srcLongEdge
    return { width: even(w * scale), height: even(h * scale) }
  }
  return { width: even(w), height: even(h) }
}

/** Compute total output duration in seconds across kept segments (and optional intro/outro cards). */
export function estimateOutputDurationSec(
  sourceDurationSec: number | null,
  recipe: VideoEditRecipe
): number | null {
  const bodySec =
    recipe.segments.length > 0
      ? recipe.segments.reduce((acc, s) => acc + Math.max(0, s.endMs - s.startMs) / 1000, 0)
      : sourceDurationSec
  if (bodySec === null || bodySec <= 0) return null
  const introSec =
    recipe.brand?.enabled && recipe.brand.introCard.enabled
      ? recipe.brand.introCard.durationMs / 1000
      : 0
  const outroSec =
    recipe.brand?.enabled && recipe.brand.outroCard.enabled
      ? recipe.brand.outroCard.durationMs / 1000
      : 0
  return bodySec + introSec + outroSec
}

export interface OverlayInputSpec {
  path: string
  x?: number
  y?: number
  startSec?: number
  endSec?: number
}

export interface BuildRecipePassesOptions {
  inputPath: string
  info: VideoInfo
  recipe: VideoEditRecipe
  threads?: number
  extraAudioPath?: string
  brandOverlayPath?: string
  captionOverlays?: readonly OverlayInputSpec[]
  outputPath?: string
}

interface BuiltFilterPass {
  inputs: string[]
  filterArgs: string[]
  videoMap: string[]
  audioMap: string[]
  bodyDurationSec: number
  hasAnyAudio: boolean
  extraAudioOnly: boolean
}

function buildPassGraph({
  inputPath,
  info,
  recipe,
  threads,
  extraAudioPath,
  brandOverlayPath,
  captionOverlays,
  includeAudio,
}: {
  inputPath: string
  info: VideoInfo
  recipe: VideoEditRecipe
  threads: number
  extraAudioPath?: string
  brandOverlayPath?: string
  captionOverlays: readonly OverlayInputSpec[]
  includeAudio: boolean
}): BuiltFilterPass {
  const targetDims = resolveOutputDimensions(info, recipe)
  const inputs: string[] = ['-hide_banner', '-threads', String(Math.min(2, threads))]

  const filters: string[] = []
  const hasSourceAudio = includeAudio && info.hasAudio && !recipe.audio.mute
  let nextInputIdx = 0
  let videoLabel = '0:v:0'
  let audioLabel = '0:a:0'
  let bodyDurationSec = info.durationSec ?? 0

  // 1. Trim / split / join via per-segment fast input seeking (-ss/-to before -i).
  if (recipe.segments.length > 0) {
    bodyDurationSec = 0
    const concatInputs: string[] = []
    recipe.segments.forEach((seg, idx) => {
      const startSec = seg.startMs / 1000
      const endSec = seg.endMs / 1000
      bodyDurationSec += Math.max(0, endSec - startSec)
      const segInputIdx = nextInputIdx++
      inputs.push('-ss', startSec.toFixed(3), '-to', endSec.toFixed(3), '-i', inputPath)
      const vOut = `vseg${idx}`
      filters.push(`[${segInputIdx}:v:0]setpts=PTS-STARTPTS[${vOut}]`)
      concatInputs.push(`[${vOut}]`)
      if (hasSourceAudio) {
        const aOut = `aseg${idx}`
        filters.push(`[${segInputIdx}:a:0]asetpts=PTS-STARTPTS[${aOut}]`)
        concatInputs.push(`[${aOut}]`)
      }
    })
    if (recipe.segments.length === 1) {
      videoLabel = 'vseg0'
      if (hasSourceAudio) audioLabel = 'aseg0'
    } else if (hasSourceAudio) {
      filters.push(`${concatInputs.join('')}concat=n=${recipe.segments.length}:v=1:a=1[vcat][acat]`)
      videoLabel = 'vcat'
      audioLabel = 'acat'
    } else {
      filters.push(`${concatInputs.join('')}concat=n=${recipe.segments.length}:v=1:a=0[vcat]`)
      videoLabel = 'vcat'
    }
  } else {
    nextInputIdx++
    inputs.push('-i', inputPath)
  }

  const extraAudioIdx = includeAudio && extraAudioPath ? nextInputIdx++ : null
  if (includeAudio && extraAudioPath) {
    inputs.push('-i', extraAudioPath)
  }
  const brandOverlayIdx = brandOverlayPath ? nextInputIdx++ : null
  if (brandOverlayPath) {
    inputs.push('-i', brandOverlayPath)
  }
  const captionInputIndices: {
    idx: number
    x: number
    y: number
    startSec: number
    endSec: number
  }[] = []
  for (const overlay of captionOverlays) {
    inputs.push('-i', overlay.path)
    captionInputIndices.push({
      idx: nextInputIdx++,
      x: Math.max(0, Math.round(overlay.x ?? 0)),
      y: Math.max(0, Math.round(overlay.y ?? 0)),
      startSec: overlay.startSec ?? 0,
      endSec: overlay.endSec ?? 99999,
    })
  }

  // 2. Spatial chain: rotation -> crop -> reframe/scale.
  const vChain: string[] = []
  if (recipe.rotationDeg === 90) vChain.push('transpose=1')
  else if (recipe.rotationDeg === 180) vChain.push('transpose=1,transpose=1')
  else if (recipe.rotationDeg === 270) vChain.push('transpose=2')

  if (recipe.crop) {
    vChain.push(
      `crop=max(2\\,min(iw-trunc(iw*${recipe.crop.x.toFixed(6)})\\,trunc(iw*${recipe.crop.w.toFixed(6)}/2)*2)):max(2\\,min(ih-trunc(ih*${recipe.crop.y.toFixed(6)})\\,trunc(ih*${recipe.crop.h.toFixed(6)}/2)*2)):trunc(iw*${recipe.crop.x.toFixed(6)}):trunc(ih*${recipe.crop.y.toFixed(6)})`
    )
  }

  if (recipe.aspectPreset !== 'original' && recipe.reframeMode !== 'original') {
    const { width: tw, height: th } = targetDims
    let preLabel = videoLabel
    if (vChain.length > 0) {
      filters.push(`[${videoLabel}]${vChain.join(',')}[vpre]`)
      preLabel = 'vpre'
    }
    if (recipe.reframeMode === 'cover') {
      filters.push(
        `[${preLabel}]scale=${tw}:${th}:force_original_aspect_ratio=increase,crop=${tw}:${th}:trunc((iw-${tw})*${recipe.focusX.toFixed(4)}):trunc((ih-${th})*${recipe.focusY.toFixed(4)}),setsar=1[vframed]`
      )
    } else if (recipe.reframeMode === 'contain') {
      const hex = `0x${recipe.padColor.replace('#', '')}`
      filters.push(
        `[${preLabel}]scale=${tw}:${th}:force_original_aspect_ratio=decrease,pad=${tw}:${th}:(ow-iw)/2:(oh-ih)/2:color=${hex},setsar=1[vframed]`
      )
    } else {
      // Blur at 1/8 scale then bilinearly upscale (~50x faster than full-res gblur).
      const bw = even(Math.max(16, Math.round(tw / 8)))
      const bh = even(Math.max(16, Math.round(th / 8)))
      filters.push(
        `[${preLabel}]split=2[vbg][vfg];[vbg]scale=${bw}:${bh}:force_original_aspect_ratio=increase,crop=${bw}:${bh},gblur=sigma=3,scale=${tw}:${th}:flags=bilinear[bgblur];[vfg]scale=${tw}:${th}:force_original_aspect_ratio=decrease[fgscaled];[bgblur][fgscaled]overlay=(W-w)/2:(H-h)/2,setsar=1[vframed]`
      )
    }
    videoLabel = 'vframed'
  } else {
    vChain.push(
      `scale=${targetDims.width}:${targetDims.height}:force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1`
    )
    filters.push(`[${videoLabel}]${vChain.join(',')}[vframed]`)
    videoLabel = 'vframed'
  }

  // 3. Brand overlay PNG (logo / text badge).
  if (brandOverlayIdx !== null) {
    filters.push(`[${videoLabel}][${brandOverlayIdx}:v]overlay=0:0:format=auto[vbrand]`)
    videoLabel = 'vbrand'
  }

  // 4. Tight-cropped burned-in caption PNG overlays with exact enable windows.
  captionInputIndices.forEach((cap, i) => {
    const outLabel = `vcap${i}`
    filters.push(
      `[${videoLabel}][${cap.idx}:v]overlay=${cap.x}:${cap.y}:enable='between(t,${cap.startSec.toFixed(3)},${cap.endSec.toFixed(3)})'[${outLabel}]`
    )
    videoLabel = outLabel
  })

  // 5. Audio chain: gain, loudness normalization, fades, and optional music/VO mix.
  const hasAnyAudio = hasSourceAudio || extraAudioIdx !== null
  if (hasSourceAudio) {
    const aChain: string[] = []
    if (Math.abs(recipe.audio.gainDb) > 0.05) {
      aChain.push(`volume=${recipe.audio.gainDb.toFixed(2)}dB`)
    }
    if (recipe.audio.normalizeLoudness) {
      aChain.push('loudnorm=I=-16:TP=-1.5:LRA=11')
    }
    if (recipe.audio.fadeInMs > 0) {
      aChain.push(`afade=t=in:st=0:d=${(recipe.audio.fadeInMs / 1000).toFixed(3)}`)
    }
    if (recipe.audio.fadeOutMs > 0 && bodyDurationSec > 0) {
      const fadeOutSec = recipe.audio.fadeOutMs / 1000
      const startOut = Math.max(0, bodyDurationSec - fadeOutSec)
      aChain.push(`afade=t=out:st=${startOut.toFixed(3)}:d=${fadeOutSec.toFixed(3)}`)
    }
    if (aChain.length > 0) {
      filters.push(`[${audioLabel}]${aChain.join(',')}[asrc]`)
      audioLabel = 'asrc'
    }
  }

  if (extraAudioIdx !== null) {
    const extraChain = [`volume=${recipe.audio.extraAudioGainDb.toFixed(2)}dB`]
    if (recipe.audio.extraAudioStartMs > 0) {
      extraChain.push(`adelay=${recipe.audio.extraAudioStartMs}|${recipe.audio.extraAudioStartMs}`)
    }
    filters.push(`[${extraAudioIdx}:a]${extraChain.join(',')}[aextra]`)
    if (hasSourceAudio) {
      filters.push(
        `[${audioLabel}][aextra]amix=inputs=2:duration=first:dropout_transition=2[amixed]`
      )
      audioLabel = 'amixed'
    } else {
      audioLabel = 'aextra'
    }
  }

  const filterArgs = ['-filter_threads', '1', '-filter_complex', filters.join(';')]
  const videoMap = ['-map', `[${videoLabel}]`]
  const audioMap = hasAnyAudio
    ? ['-map', audioLabel === '0:a:0' ? '0:a:0?' : `[${audioLabel}]`]
    : []

  return {
    inputs,
    filterArgs,
    videoMap,
    audioMap,
    bodyDurationSec,
    hasAnyAudio,
    extraAudioOnly: extraAudioIdx !== null && !hasSourceAudio,
  }
}

/**
 * Build deterministic FFmpeg argument passes (1 pass for CRF/profile, 2 passes
 * for target-MB) for browser FFmpeg WASM execution.
 */
export function buildVideoStudioPasses({
  inputPath,
  info,
  recipe,
  threads = 1,
  extraAudioPath,
  brandOverlayPath,
  captionOverlays = [],
  outputPath = OUTPUT_FILE,
}: BuildRecipePassesOptions): string[][] {
  const profile = VIDEO_PROFILES[recipe.profileName] ?? VIDEO_PROFILES.standard
  const maxFps = recipe.maxFps ?? profile.maxFps
  const audioK = profile.audioBitrateK
  const crf = recipe.rateMode === 'crf' ? recipe.crf : profile.crf

  const videoCodec = [
    '-fpsmax',
    String(maxFps),
    '-c:v',
    'libx264',
    '-preset',
    'veryfast',
    '-pix_fmt',
    'yuv420p',
    '-threads',
    String(threads),
  ]

  const finalPass = buildPassGraph({
    inputPath,
    info,
    recipe,
    threads,
    extraAudioPath,
    brandOverlayPath,
    captionOverlays,
    includeAudio: true,
  })

  const audioCodec = finalPass.hasAnyAudio
    ? [
        '-c:a',
        'aac',
        '-b:a',
        `${audioK}k`,
        '-ac',
        '2',
        '-ar',
        '48000',
        ...(finalPass.extraAudioOnly ? ['-shortest'] : []),
      ]
    : ['-an']

  const muxTail = ['-movflags', '+faststart', '-y', outputPath]

  if (recipe.rateMode === 'target_mb' && recipe.targetMb && finalPass.bodyDurationSec > 0) {
    const kbps = targetVideoKbps(
      recipe.targetMb,
      finalPass.bodyDurationSec,
      finalPass.hasAnyAudio ? 'keep' : 'remove'
    )
    if (kbps === null) {
      throw new Error(
        `Target size ${recipe.targetMb} MB is too small for a ${Math.round(finalPass.bodyDurationSec)}s video without severe quality loss.`
      )
    }
    // Pass 1 builds a video-only graph so audio filters/extra tracks are never left unconnected under -an.
    const pass1 = buildPassGraph({
      inputPath,
      info,
      recipe,
      threads,
      brandOverlayPath,
      captionOverlays,
      includeAudio: false,
    })
    const rate = ['-b:v', `${kbps}k`, '-passlogfile', PASS_LOG_PREFIX]
    return [
      [
        ...pass1.inputs,
        ...pass1.filterArgs,
        ...pass1.videoMap,
        ...videoCodec,
        ...rate,
        '-pass',
        '1',
        '-an',
        '-f',
        'null',
        '-y',
        '/dev/null',
      ],
      [
        ...finalPass.inputs,
        ...finalPass.filterArgs,
        ...finalPass.videoMap,
        ...finalPass.audioMap,
        ...videoCodec,
        ...rate,
        '-pass',
        '2',
        ...audioCodec,
        ...muxTail,
      ],
    ]
  }

  return [
    [
      ...finalPass.inputs,
      ...finalPass.filterArgs,
      ...finalPass.videoMap,
      ...finalPass.audioMap,
      ...videoCodec,
      '-crf',
      String(crf),
      ...audioCodec,
      ...muxTail,
    ],
  ]
}

/** Deterministic fingerprint of a variant so completed outputs can be reused without re-encoding. */
export function variantFingerprint(
  sourceKey: string,
  recipe: VideoEditRecipe,
  captionHash = ''
): string {
  return JSON.stringify({
    sourceKey,
    segments: recipe.segments.map((s) => [s.startMs, s.endMs]),
    rotationDeg: recipe.rotationDeg,
    crop: recipe.crop ?? null,
    aspectPreset: recipe.aspectPreset,
    reframeMode: recipe.reframeMode,
    focusX: recipe.focusX,
    focusY: recipe.focusY,
    padColor: recipe.padColor,
    profileName: recipe.profileName,
    rateMode: recipe.rateMode,
    crf: recipe.crf,
    targetMb: recipe.targetMb ?? null,
    maxEdge: recipe.maxEdge ?? null,
    maxFps: recipe.maxFps ?? null,
    avoidUpscale: recipe.avoidUpscale,
    audio: recipe.audio,
    brand: recipe.brand?.enabled ? recipe.brand : null,
    burnInCaptions: recipe.burnInCaptions ? captionHash : '',
  })
}
