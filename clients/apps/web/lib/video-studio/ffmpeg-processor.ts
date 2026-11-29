'use client'

import {
  DEFAULT_CAPTION_STYLE,
  type CaptionItem,
  type CaptionStyle,
} from '@/lib/animation/motion-schema'
import { terminateFFmpeg } from '@/lib/export/ffmpeg-encoder'
import { mountSource, withEngine } from '@/lib/video-compression/compress'
import {
  OUTPUT_FILE,
  PASS_LOG_FILES,
  encoderThreads,
  parseProgressTime,
  type VideoInfo,
} from '@/lib/video-compression/settings'
import { VIDEO_PROFILES } from '@/lib/write/media-rules'
import { captureVideoFrame } from '@/lib/workspace/video-poster'
import {
  analyzePlacementCompatibility,
  type PlacementCompatibilityReport,
  type VideoPlacementId,
} from './compatibility'
import {
  buildVideoStudioPasses,
  estimateOutputDurationSec,
  resolveOutputDimensions,
  type BrandTreatment,
  type OverlayInputSpec,
  type TitleCardConfig,
  type VideoEditRecipe,
} from './recipe'
import { remapCaptionsForSegments, renderCaptionCuePng } from './subtitles'

/**
 * Browser-side FFmpeg WASM processor for Shots Video Studio.
 *
 * Reuses the shared FFmpeg engine lease (`withEngine`) and WORKERFS mount
 * helper (`mountSource`) from `lib/video-compression/compress.ts`, plus browser
 * Canvas 2D rendering for Brand Kit overlays, intro/outro cards, and tight-cropped
 * burned-in captions. Measures every produced output before returning it.
 */

const MAX_BURN_IN_CUES = 48

export interface ProcessedVideoOutput {
  blob: Blob
  fileName: string
  bytes: number
  width: number
  height: number
  durationMs: number | null
  hasAudio: boolean
  elapsedMs: number
  meetsTargetSize: boolean
  warnings: string[]
  compatibility?: PlacementCompatibilityReport
}

export interface ProcessVideoVariantInput {
  file: File
  info: VideoInfo
  recipe: VideoEditRecipe
  fileName: string
  placementId?: VideoPlacementId
  extraAudioFile?: File | null
  captions?: readonly CaptionItem[]
  captionStyle?: CaptionStyle
  onProgress?: (progress: number) => void
  signal?: AbortSignal
}

/** Render the Brand Kit corner badge and optional lower-third release callout PNG. */
async function renderBrandOverlayPng(
  width: number,
  height: number,
  brand: BrandTreatment
): Promise<Uint8Array | null> {
  const badge = brand.brandName.trim()
  const callout = brand.overlayText.trim()
  if (!brand.enabled || (!badge && !callout)) return null

  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) return null
  ctx.clearRect(0, 0, width, height)

  const margin = Math.round(Math.min(width, height) * 0.045)
  const isRight = brand.logoPosition.endsWith('right')
  const isBottom = brand.logoPosition.startsWith('bottom')

  ctx.save()
  ctx.globalAlpha = brand.logoOpacity

  if (badge) {
    const fontSize = Math.max(16, Math.round(Math.min(width, height) * 0.026))
    ctx.font = `600 ${fontSize}px Inter, system-ui, -apple-system, sans-serif`
    const textWidth = ctx.measureText(badge).width
    const padX = Math.round(fontSize * 0.7)
    const padY = Math.round(fontSize * 0.45)
    const boxW = Math.round(textWidth + padX * 2)
    const boxH = Math.round(fontSize + padY * 2)
    const x = isRight ? width - margin - boxW : margin
    const y = isBottom ? height - margin - boxH : margin

    ctx.fillStyle = brand.accentColor
    ctx.beginPath()
    ctx.roundRect(x, y, boxW, boxH, Math.round(boxH / 2))
    ctx.fill()

    ctx.fillStyle = '#ffffff'
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText(badge, x + boxW / 2, y + boxH / 2 + 1)
  }

  if (callout) {
    const fontSize = Math.max(18, Math.round(Math.min(width, height) * 0.028))
    ctx.font = `600 ${fontSize}px Inter, system-ui, -apple-system, sans-serif`
    const textWidth = Math.min(width - margin * 2 - 32, ctx.measureText(callout).width)
    const padX = Math.round(fontSize * 0.8)
    const padY = Math.round(fontSize * 0.45)
    const boxW = Math.round(textWidth + padX * 2)
    const boxH = Math.round(fontSize + padY * 2)
    const x = margin
    const y = height - margin - boxH

    ctx.fillStyle = 'rgba(15, 23, 42, 0.82)'
    ctx.beginPath()
    ctx.roundRect(x, y, boxW, boxH, 10)
    ctx.fill()

    ctx.fillStyle = '#ffffff'
    ctx.textAlign = 'left'
    ctx.textBaseline = 'middle'
    ctx.fillText(callout, x + padX, y + boxH / 2 + 1, boxW - padX * 2)
  }

  ctx.restore()
  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
  if (!blob) return null
  return new Uint8Array(await blob.arrayBuffer())
}

/** Render a Brand Kit intro or outro title card PNG at exact output dimensions. */
async function renderTitleCardPng(
  width: number,
  height: number,
  card: TitleCardConfig,
  accentColor: string
): Promise<Uint8Array> {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D context unavailable for title card rendering.')

  ctx.fillStyle = card.backgroundColor
  ctx.fillRect(0, 0, width, height)

  ctx.fillStyle = accentColor
  ctx.fillRect(0, 0, width, Math.max(8, Math.round(height * 0.01)))

  const headline = card.title.trim() || 'Shots Release'
  const subline = card.subtitle.trim()
  const headPx = Math.max(28, Math.round(Math.min(width, height) * 0.06))
  const subPx = Math.max(18, Math.round(headPx * 0.48))

  ctx.fillStyle = card.textColor
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.font = `700 ${headPx}px Inter, system-ui, -apple-system, sans-serif`
  ctx.fillText(headline, width / 2, height * (subline ? 0.45 : 0.5), width * 0.84)

  if (subline) {
    ctx.globalAlpha = 0.82
    ctx.font = `500 ${subPx}px Inter, system-ui, -apple-system, sans-serif`
    ctx.fillText(subline, width / 2, height * 0.56, width * 0.8)
  }

  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
  if (!blob) throw new Error('Failed to render Brand Kit title card.')
  return new Uint8Array(await blob.arrayBuffer())
}

/** Extract a JPEG frame at any arbitrary timestamp using the shared browser poster helper. */
export async function extractVideoFrameAt(
  source: Blob,
  timestampMs: number,
  maxWidth = 1920
): Promise<{ blob: Blob; width: number; height: number; timestampMs: number }> {
  const safeMs = Math.max(0, Math.round(timestampMs))
  const frame = await captureVideoFrame(source, {
    atSeconds: safeMs / 1000,
    maxWidth,
  })
  if (!frame) {
    throw new Error('Could not decode a frame from this video in your browser.')
  }
  return { blob: frame.poster, width: frame.width, height: frame.height, timestampMs: safeMs }
}

/**
 * Extract compact 16 kHz mono audio (M4A) from a video file in the browser
 * so workspace AI transcription stays well below the 10 MB upload ceiling.
 */
export async function extractAudioForTranscription(
  file: File,
  maxSeconds = 300,
  signal?: AbortSignal
): Promise<{ audio: Blob; mediaType: string }> {
  return withEngine(signal, async (ffmpeg, check) => {
    const source = await mountSource(ffmpeg, file, check)
    const outPath = '/transcribe-audio.m4a'
    let crashed = false
    try {
      const exitCode = await ffmpeg.exec([
        '-hide_banner',
        '-i',
        source.path,
        '-vn',
        '-t',
        String(maxSeconds),
        '-ac',
        '1',
        '-ar',
        '16000',
        '-c:a',
        'aac',
        '-b:a',
        '48k',
        '-y',
        outPath,
      ])
      check()
      if (exitCode !== 0) {
        throw new Error('This video has no extractable audio track for transcription.')
      }
      const data = await ffmpeg.readFile(outPath)
      const bytes = typeof data === 'string' ? new TextEncoder().encode(data) : new Uint8Array(data)
      return { audio: new Blob([bytes], { type: 'audio/mp4' }), mediaType: 'audio/mp4' }
    } catch (error) {
      if (signal?.aborted) {
        crashed = true
        check()
      }
      if (error instanceof Error && error.message.includes('audio track')) throw error
      crashed = true
      terminateFFmpeg(ffmpeg)
      throw error
    } finally {
      if (!crashed && !signal?.aborted) {
        await ffmpeg.deleteFile(outPath).catch(() => {})
        await source.release()
      }
    }
  })
}

/**
 * Process one destination-aware video variant in browser FFmpeg WASM, then
 * measure the actual output blob and re-check destination compatibility.
 */
export async function processVideoVariant({
  file,
  info,
  recipe,
  fileName,
  placementId,
  extraAudioFile,
  captions,
  captionStyle = DEFAULT_CAPTION_STYLE,
  onProgress,
  signal,
}: ProcessVideoVariantInput): Promise<ProcessedVideoOutput> {
  const startedAt = performance.now()

  return withEngine(signal, async (ffmpeg, check) => {
    const source = await mountSource(ffmpeg, file, check)
    const tempFiles: string[] = []
    let crashed = false
    let onLog: ((ev: { message: string }) => void) | null = null
    const warnings: string[] = []

    try {
      const threads = encoderThreads(
        typeof navigator !== 'undefined' ? navigator.hardwareConcurrency : 4,
        globalThis.crossOriginIsolated === true
      )
      const dims = resolveOutputDimensions(info, recipe)
      const profile = VIDEO_PROFILES[recipe.profileName] ?? VIDEO_PROFILES.standard

      let extraAudioPath: string | undefined
      if (extraAudioFile) {
        extraAudioPath = '/extra-audio.bin'
        await ffmpeg.writeFile(extraAudioPath, new Uint8Array(await extraAudioFile.arrayBuffer()))
        tempFiles.push(extraAudioPath)
      }

      let brandOverlayPath: string | undefined
      if (recipe.brand?.enabled) {
        const overlayBytes = await renderBrandOverlayPng(dims.width, dims.height, recipe.brand)
        if (overlayBytes) {
          brandOverlayPath = '/brand-overlay.png'
          await ffmpeg.writeFile(brandOverlayPath, overlayBytes)
          tempFiles.push(brandOverlayPath)
        }
      }

      const captionOverlays: OverlayInputSpec[] = []
      if (recipe.burnInCaptions && captions && captions.length > 0) {
        const remapped = remapCaptionsForSegments(captions, recipe.segments)
        if (remapped.length > MAX_BURN_IN_CUES) {
          warnings.push(
            `Burned in the first ${MAX_BURN_IN_CUES} of ${remapped.length} caption cues to fit browser WASM memory; export native SRT/VTT captions for full-length subtitles.`
          )
        }
        const activeCues = remapped.slice(0, MAX_BURN_IN_CUES)
        for (let i = 0; i < activeCues.length; i++) {
          check()
          const cue = activeCues[i]
          const rendered = await renderCaptionCuePng(
            cue.text,
            dims.width,
            dims.height,
            captionStyle
          )
          if (!rendered) continue
          const cuePath = `/cap-${i}.png`
          await ffmpeg.writeFile(cuePath, rendered.bytes)
          tempFiles.push(cuePath)
          captionOverlays.push({
            path: cuePath,
            x: rendered.x,
            y: rendered.y,
            startSec: cue.start / 1000,
            endSec: cue.end / 1000,
          })
        }
      }

      const hasIntro = Boolean(recipe.brand?.enabled && recipe.brand.introCard.enabled)
      const hasOutro = Boolean(recipe.brand?.enabled && recipe.brand.outroCard.enabled)
      const bodyOutPath = hasIntro || hasOutro ? '/body.mp4' : OUTPUT_FILE
      if (bodyOutPath !== OUTPUT_FILE) tempFiles.push(bodyOutPath)

      const passes = buildVideoStudioPasses({
        inputPath: source.path,
        info,
        recipe,
        threads,
        extraAudioPath,
        brandOverlayPath,
        captionOverlays,
        outputPath: bodyOutPath,
      })

      const estimatedDuration =
        estimateOutputDurationSec(info.durationSec, recipe) ?? info.durationSec ?? 10
      const shares = passes.length === 1 ? [0.9] : [0.45, 0.45]
      let progressBase = 0
      let progressShare = shares[0]
      const tail: string[] = []

      onLog = ({ message }: { message: string }) => {
        tail.push(message)
        if (tail.length > 25) tail.shift()
        if (!onProgress) return
        const sec = parseProgressTime(message)
        if (sec !== null && estimatedDuration > 0) {
          onProgress(
            Math.min(0.95, progressBase + progressShare * Math.min(1, sec / estimatedDuration))
          )
        }
      }

      ffmpeg.on('log', onLog)

      for (const [idx, args] of passes.entries()) {
        check()
        progressShare = shares[idx] ?? 0.45
        const code = await ffmpeg.exec(args)
        check()
        if (code !== 0) {
          throw new Error(`FFmpeg encoding failed (code ${code}): ${tail.slice(-3).join(' ')}`)
        }
        progressBase += progressShare
      }

      // Stitch intro/outro Brand Kit title cards with matching codec, audio, and frame rate.
      if ((hasIntro || hasOutro) && recipe.brand) {
        const concatPaths: string[] = []
        const hasAudioOut = (info.hasAudio && !recipe.audio.mute) || Boolean(extraAudioPath)
        const cardFps = String(recipe.maxFps ?? profile.maxFps)
        const audioK = `${profile.audioBitrateK}k`
        const makeCardClip = async (card: TitleCardConfig, name: string) => {
          const pngPath = `/${name}.png`
          const mp4Path = `/${name}.mp4`
          tempFiles.push(pngPath, mp4Path)
          const png = await renderTitleCardPng(
            dims.width,
            dims.height,
            card,
            recipe.brand?.accentColor ?? '#2563eb'
          )
          await ffmpeg.writeFile(pngPath, png)
          const dur = (card.durationMs / 1000).toFixed(2)
          const cardArgs = [
            '-hide_banner',
            '-loop',
            '1',
            '-t',
            dur,
            '-i',
            pngPath,
            ...(hasAudioOut
              ? ['-f', 'lavfi', '-t', dur, '-i', 'anullsrc=channel_layout=stereo:sample_rate=48000']
              : []),
            '-c:v',
            'libx264',
            '-preset',
            'veryfast',
            '-pix_fmt',
            'yuv420p',
            '-r',
            cardFps,
            ...(hasAudioOut
              ? ['-c:a', 'aac', '-b:a', audioK, '-ac', '2', '-ar', '48000', '-shortest']
              : ['-an']),
            '-movflags',
            '+faststart',
            '-y',
            mp4Path,
          ]
          const code = await ffmpeg.exec(cardArgs)
          if (code !== 0) throw new Error(`Failed to render ${name} title card.`)
          return mp4Path
        }

        if (hasIntro) concatPaths.push(await makeCardClip(recipe.brand.introCard, 'intro-card'))
        concatPaths.push(bodyOutPath)
        if (hasOutro) concatPaths.push(await makeCardClip(recipe.brand.outroCard, 'outro-card'))

        // Join via filter_complex concat so differing stream timebases/VFR never freeze playback.
        const joinInputs: string[] = []
        const joinFilters: string[] = []
        const concatRefs: string[] = []
        concatPaths.forEach((clipPath, i) => {
          joinInputs.push('-i', clipPath)
          joinFilters.push(`[${i}:v:0]fps=${cardFps},setsar=1,setpts=PTS-STARTPTS[jv${i}]`)
          concatRefs.push(`[jv${i}]`)
          if (hasAudioOut) {
            joinFilters.push(`[${i}:a:0]asetpts=PTS-STARTPTS[ja${i}]`)
            concatRefs.push(`[ja${i}]`)
          }
        })
        joinFilters.push(
          hasAudioOut
            ? `${concatRefs.join('')}concat=n=${concatPaths.length}:v=1:a=1[jvo][jao]`
            : `${concatRefs.join('')}concat=n=${concatPaths.length}:v=1:a=0[jvo]`
        )
        const joinCode = await ffmpeg.exec([
          '-hide_banner',
          ...joinInputs,
          '-filter_complex',
          joinFilters.join(';'),
          '-map',
          '[jvo]',
          ...(hasAudioOut ? ['-map', '[jao]'] : []),
          '-c:v',
          'libx264',
          '-preset',
          'veryfast',
          '-crf',
          String(profile.crf),
          '-pix_fmt',
          'yuv420p',
          '-threads',
          String(threads),
          ...(hasAudioOut ? ['-c:a', 'aac', '-b:a', audioK, '-ac', '2', '-ar', '48000'] : ['-an']),
          '-movflags',
          '+faststart',
          '-y',
          OUTPUT_FILE,
        ])
        if (joinCode !== 0) {
          throw new Error('Failed to join intro/outro cards with the processed video.')
        }
      }

      check()
      const data = await ffmpeg.readFile(OUTPUT_FILE)
      const bytes = typeof data === 'string' ? new TextEncoder().encode(data) : new Uint8Array(data)
      const blob = new Blob([bytes], { type: 'video/mp4' })
      onProgress?.(1)

      const measured = await captureVideoFrame(blob, { atSeconds: 0.1, maxWidth: 320 }).catch(
        () => null
      )
      const outWidth = measured?.width ?? dims.width
      const outHeight = measured?.height ?? dims.height
      const outDurationMs =
        measured?.durationMs ?? (estimatedDuration ? Math.round(estimatedDuration * 1000) : null)
      const hasAudioOut = (info.hasAudio && !recipe.audio.mute) || Boolean(extraAudioPath)
      const targetBytes =
        recipe.rateMode === 'target_mb' && recipe.targetMb ? recipe.targetMb * 1024 * 1024 : null

      const compatibility = placementId
        ? analyzePlacementCompatibility(placementId, {
            bytes: blob.size,
            durationMs: outDurationMs,
            width: outWidth,
            height: outHeight,
            mimeType: 'video/mp4',
            hasAudio: hasAudioOut,
            faststart: true,
          })
        : undefined

      return {
        blob,
        fileName,
        bytes: blob.size,
        width: outWidth,
        height: outHeight,
        durationMs: outDurationMs,
        hasAudio: hasAudioOut,
        elapsedMs: Math.round(performance.now() - startedAt),
        meetsTargetSize: targetBytes === null ? true : blob.size <= targetBytes * 1.03,
        warnings,
        compatibility,
      }
    } catch (error) {
      if (signal?.aborted) {
        crashed = true
        check()
      }
      if (
        error instanceof Error &&
        (error.message.includes('FFmpeg') || error.message.includes('Target size'))
      ) {
        throw error
      }
      crashed = true
      terminateFFmpeg(ffmpeg)
      throw error instanceof Error
        ? error
        : new Error('Video encoding stopped unexpectedly in browser memory.')
    } finally {
      if (!crashed && !signal?.aborted) {
        if (onLog) ffmpeg.off('log', onLog)
        for (const p of [OUTPUT_FILE, ...PASS_LOG_FILES, ...tempFiles]) {
          await ffmpeg.deleteFile(p).catch(() => {})
        }
        await source.release()
      }
    }
  })
}
