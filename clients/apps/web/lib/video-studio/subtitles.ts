import {
  DEFAULT_CAPTION_STYLE,
  type CaptionItem,
  type CaptionStyle,
} from '@/lib/animation/motion-schema'
import { DESTINATION_MEDIA } from '@/lib/write/media-rules'
import type { DraftChannel } from '@/lib/write/document'

/**
 * Timed captions, SRT/WebVTT import & export, reviewable translations,
 * clip-segment timestamp remapping, and Canvas-2D subtitle overlay rendering.
 *
 * Extends the existing `CaptionItem` / `CaptionStyle` model from
 * `lib/animation/motion-schema.ts` rather than duplicating caption schemas.
 */

export type SubtitleFormat = 'srt' | 'vtt'

/** Reviewable subtitle translation retaining the original source transcript. */
export interface CaptionTranslation {
  language: string
  label: string
  reviewed: boolean
  items: CaptionItem[]
}

/** Result of validating caption tracks for native provider upload. */
export interface NativeCaptionCheck {
  supported: boolean
  preferredFormat: SubtitleFormat | null
  problems: string[]
  recommendation: string
}

/** Parse an SRT (`HH:MM:SS,mmm`) or WebVTT (`[HH:]MM:SS.mmm`) timestamp to milliseconds. */
export function parseSubtitleTimestamp(raw: string): number | null {
  const cleaned = raw.trim().replace(',', '.')
  const match = /^(?:(\d+):)?(\d{1,2}):(\d{2})(?:\.(\d{1,3}))?$/.exec(cleaned)
  if (!match) return null
  const hours = match[1] ? Number(match[1]) : 0
  const minutes = Number(match[2])
  const seconds = Number(match[3])
  const millis = match[4] ? Number(match[4].padEnd(3, '0')) : 0
  if (minutes > 59 || seconds > 59) return null
  return ((hours * 60 + minutes) * 60 + seconds) * 1000 + millis
}

/** Format milliseconds to SRT (`HH:MM:SS,mmm`) or WebVTT (`HH:MM:SS.mmm`). */
export function formatSubtitleTimestamp(ms: number, format: SubtitleFormat): string {
  const clamped = Math.max(0, Math.round(ms))
  const hours = Math.floor(clamped / 3_600_000)
  const minutes = Math.floor((clamped % 3_600_000) / 60_000)
  const seconds = Math.floor((clamped % 60_000) / 1_000)
  const millis = clamped % 1_000
  const sep = format === 'srt' ? ',' : '.'
  return (
    `${String(hours).padStart(2, '0')}:` +
    `${String(minutes).padStart(2, '0')}:` +
    `${String(seconds).padStart(2, '0')}${sep}${String(millis).padStart(3, '0')}`
  )
}

/** Strip basic inline subtitle formatting tags like <i>, <b>, <c.color> while keeping readable text. */
function cleanCueText(raw: string): string {
  return raw
    .replace(/<\/?[^>]+>/g, '')
    .replace(/\r/g, '')
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .join('\n')
    .trim()
}

/**
 * Parse an SRT or WebVTT file into normalized, sorted `CaptionItem[]`.
 * Tolerates UTF-8 BOM, CRLF line endings, cue settings after end timestamp, and optional cue IDs.
 */
export function parseSubtitles(content: string): CaptionItem[] {
  const normalized = content
    .replace(/^\uFEFF/, '')
    .replace(/\r\n?/g, '\n')
    .trim()
  if (!normalized) return []

  const blocks = normalized.split(/\n{2,}/)
  const items: CaptionItem[] = []

  for (const block of blocks) {
    const lines = block
      .split('\n')
      .map((l) => l.trim())
      .filter((l) => l.length > 0)
    if (lines.length === 0) continue

    const firstUpper = lines[0].toUpperCase()
    if (
      firstUpper.startsWith('WEBVTT') ||
      firstUpper.startsWith('NOTE') ||
      firstUpper.startsWith('STYLE') ||
      firstUpper.startsWith('REGION')
    ) {
      continue
    }

    const timeLineIndex = lines.findIndex((l) => l.includes('-->'))
    if (timeLineIndex === -1) continue

    const timeLine = lines[timeLineIndex]
    const [rawStart, rawRest] = timeLine.split('-->')
    if (!rawStart || !rawRest) continue
    // Drop trailing WebVTT cue settings like "align:start position:0%".
    const rawEnd = rawRest.trim().split(/\s+/)[0] ?? ''

    const start = parseSubtitleTimestamp(rawStart)
    const end = parseSubtitleTimestamp(rawEnd)
    if (start === null || end === null || end <= start) continue

    const text = cleanCueText(lines.slice(timeLineIndex + 1).join('\n'))
    if (!text) continue

    items.push({
      id: `cue-${items.length + 1}`,
      start,
      end,
      text: text.slice(0, 300),
    })
  }

  return items.sort((a, b) => a.start - b.start || a.end - b.end)
}

/** Serialize `CaptionItem[]` to SubRip SRT format. */
export function formatSrt(items: readonly CaptionItem[]): string {
  const sorted = [...items]
    .filter((item) => item.end > item.start && item.text.trim().length > 0)
    .sort((a, b) => a.start - b.start)
  return sorted
    .map(
      (item, index) =>
        `${index + 1}\n${formatSubtitleTimestamp(item.start, 'srt')} --> ${formatSubtitleTimestamp(item.end, 'srt')}\n${item.text.trim()}`
    )
    .join('\n\n')
    .concat(sorted.length > 0 ? '\n' : '')
}

/** Serialize `CaptionItem[]` to WebVTT format. */
export function formatVtt(items: readonly CaptionItem[]): string {
  const sorted = [...items]
    .filter((item) => item.end > item.start && item.text.trim().length > 0)
    .sort((a, b) => a.start - b.start)
  if (sorted.length === 0) return 'WEBVTT\n'
  const body = sorted
    .map(
      (item) =>
        `${formatSubtitleTimestamp(item.start, 'vtt')} --> ${formatSubtitleTimestamp(item.end, 'vtt')}\n${item.text.trim()}`
    )
    .join('\n\n')
  return `WEBVTT\n\n${body}\n`
}

/**
 * Remap source-timeline captions onto one or more kept clip segments `[startMs, endMs]`.
 * Cues overlapping a segment are clipped to the segment boundary and shifted seamlessly
 * into the joined output timeline.
 */
export function remapCaptionsForSegments(
  items: readonly CaptionItem[],
  segments: readonly { startMs: number; endMs: number }[]
): CaptionItem[] {
  if (segments.length === 0) return [...items]
  const remapped: CaptionItem[] = []
  let outputOffset = 0

  for (const seg of segments) {
    if (seg.endMs <= seg.startMs) continue
    for (const cue of items) {
      const overlapStart = Math.max(cue.start, seg.startMs)
      const overlapEnd = Math.min(cue.end, seg.endMs)
      if (overlapEnd - overlapStart < 120) continue
      remapped.push({
        id: `${cue.id}-seg-${remapped.length + 1}`,
        start: Math.round(outputOffset + (overlapStart - seg.startMs)),
        end: Math.round(outputOffset + (overlapEnd - seg.startMs)),
        text: cue.text,
      })
    }
    outputOffset += seg.endMs - seg.startMs
  }
  return remapped
}

/**
 * Convert plain transcript text into editable timed cues spread proportionally
 * by word count across the video duration when word-level timestamps are unavailable.
 * Guarantees every emitted cue satisfies `0 <= start < end <= durationMs`.
 */
export function transcriptToTimedCues(transcript: string, durationMs: number): CaptionItem[] {
  const cleaned = transcript.replace(/\s+/g, ' ').trim()
  const totalMs = Math.round(durationMs)
  if (!cleaned || totalMs <= 0) return []

  const rawSentences = cleaned
    .split(/(?<=[.!?])\s+/)
    .flatMap((sentence) => {
      const words = sentence.trim().split(/\s+/)
      if (words.length <= 12) return [sentence.trim()]
      const chunks: string[] = []
      for (let i = 0; i < words.length; i += 10) {
        chunks.push(words.slice(i, i + 10).join(' '))
      }
      return chunks
    })
    .filter(Boolean)

  if (rawSentences.length === 0) return []

  // Never emit more cues than can each hold at least 100 ms inside totalMs.
  const maxCues = Math.max(1, Math.floor(totalMs / 100))
  const sentences: string[] =
    rawSentences.length <= maxCues
      ? rawSentences
      : Array.from({ length: maxCues }, (_, i) => {
          const from = Math.floor((i * rawSentences.length) / maxCues)
          const to = Math.floor(((i + 1) * rawSentences.length) / maxCues)
          return rawSentences.slice(from, Math.max(from + 1, to)).join(' ')
        })

  const weights = sentences.map((s) => Math.max(1, s.split(/\s+/).length))
  const totalWeight = weights.reduce((a, b) => a + b, 0)

  const items: CaptionItem[] = []
  let cumulativeWeight = 0
  let cursor = 0
  for (let idx = 0; idx < sentences.length; idx++) {
    cumulativeWeight += weights[idx]
    const remaining = sentences.length - 1 - idx
    const targetEnd =
      idx === sentences.length - 1
        ? totalMs
        : Math.min(
            totalMs - remaining,
            Math.max(cursor + 1, Math.round((cumulativeWeight / totalWeight) * totalMs))
          )
    const end = Math.max(cursor + 1, Math.min(totalMs, targetEnd))
    items.push({
      id: `cue-${idx + 1}`,
      start: cursor,
      end,
      text: sentences[idx].slice(0, 300),
    })
    cursor = end
  }
  return items
}

/** Validate whether a caption track can be uploaded natively to a destination API. */
export function validateNativeCaptionsForChannel(
  channel: DraftChannel,
  items: readonly CaptionItem[],
  language: string
): NativeCaptionCheck {
  const rules = DESTINATION_MEDIA[channel].captions
  if (!rules) {
    return {
      supported: false,
      preferredFormat: null,
      problems: [],
      recommendation:
        'This platform API does not accept separate subtitle files; use burned-in captions for accessible viewing.',
    }
  }

  const problems: string[] = []
  const lang = language.trim().toLowerCase()
  if (!/^[a-z]{2,3}(?:-[a-z0-9]{2,8}){0,3}$/i.test(lang)) {
    problems.push('Use a valid BCP-47 language tag (for example "en", "es", or "fr-CA").')
  }
  if (rules.languages && rules.languages.length > 0) {
    const primary = lang.split('-')[0]
    if (!rules.languages.includes(lang) && !rules.languages.includes(primary)) {
      problems.push(
        `Native captions on this channel support ${rules.languages.join(', ').toUpperCase()} only; burn captions in for other languages.`
      )
    }
  }

  const preferredFormat: SubtitleFormat = rules.formats.includes('text/vtt') ? 'vtt' : 'srt'
  const serialized = preferredFormat === 'vtt' ? formatVtt(items) : formatSrt(items)
  const byteSize = new TextEncoder().encode(serialized).byteLength
  if (byteSize > rules.maxBytes) {
    problems.push(
      `Subtitle track (${Math.ceil(byteSize / 1024)} KB) exceeds this channel's ${Math.floor(rules.maxBytes / 1024)} KB native subtitle limit.`
    )
  }
  if (items.length === 0) {
    problems.push('Add at least one caption cue before exporting a subtitle track.')
  }

  return {
    supported: true,
    preferredFormat,
    problems,
    recommendation:
      preferredFormat === 'vtt'
        ? 'Deliver as native WebVTT (.vtt) sidecar track.'
        : 'Deliver as native SubRip (.srt) sidecar track.',
  }
}

export interface RenderedCaptionOverlay {
  bytes: Uint8Array
  x: number
  y: number
  width: number
  height: number
}

/**
 * Render one styled caption cue into a tightly cropped transparent PNG plus its
 * placement `(x, y)` on the output canvas, keeping WASM decoded overlay memory
 * ~20x smaller than full-canvas RGBA overlays.
 */
export async function renderCaptionCuePng(
  text: string,
  width: number,
  height: number,
  style: CaptionStyle = DEFAULT_CAPTION_STYLE
): Promise<RenderedCaptionOverlay | null> {
  const measureCanvas = document.createElement('canvas')
  const measureCtx = measureCanvas.getContext('2d')
  if (!measureCtx) throw new Error('Canvas 2D context unavailable for caption rendering.')

  const fontPx = Math.max(16, Math.round(width * style.fontSize))
  const weight = style.fontWeight === 'bold' ? '700' : '500'
  const font = `${weight} ${fontPx}px Inter, system-ui, -apple-system, sans-serif`
  measureCtx.font = font

  const maxLineWidth = Math.round(width * 0.84)
  const lines: string[] = []
  for (const paragraph of text.split('\n')) {
    const words = paragraph.split(/\s+/).filter(Boolean)
    let current = ''
    for (const word of words) {
      const candidate = current ? `${current} ${word}` : word
      if (measureCtx.measureText(candidate).width <= maxLineWidth || !current) {
        current = candidate
      } else {
        lines.push(current)
        current = word
      }
    }
    if (current) lines.push(current)
  }

  if (lines.length === 0) return null

  const lineHeight = Math.round(fontPx * 1.32)
  const padX = Math.round(fontPx * 0.65)
  const padY = Math.round(fontPx * 0.4)
  const maxMeasured = Math.max(...lines.map((line) => measureCtx.measureText(line).width))
  const boxW = Math.min(width - 24, Math.round(maxMeasured + padX * 2))
  const boxH = Math.round(lines.length * lineHeight + padY * 2)
  const centerY = Math.round((height * style.y) / 100)
  const boxX = Math.max(0, Math.round((width - boxW) / 2))
  const boxY = Math.max(12, Math.min(height - boxH - 12, Math.round(centerY - boxH / 2)))
  const radius = Math.min(18, Math.round(fontPx * 0.38))

  // Allocate only the tight pill dimensions (+ small shadow margin).
  const margin = 8
  const canvasW = Math.min(width, boxW + margin * 2)
  const canvasH = Math.min(height, boxH + margin * 2)
  const offsetX = Math.max(0, boxX - margin)
  const offsetY = Math.max(0, boxY - margin)
  const localX = boxX - offsetX
  const localY = boxY - offsetY

  const canvas = document.createElement('canvas')
  canvas.width = canvasW
  canvas.height = canvasH
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D context unavailable for caption rendering.')

  ctx.clearRect(0, 0, canvasW, canvasH)
  ctx.font = font
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'

  if (style.background !== 'transparent') {
    ctx.fillStyle = style.background
    ctx.beginPath()
    ctx.roundRect(localX, localY, boxW, boxH, radius)
    ctx.fill()
  }

  ctx.fillStyle = style.color
  ctx.shadowColor = 'rgba(0,0,0,0.45)'
  ctx.shadowBlur = 4
  lines.forEach((line, idx) => {
    const y = localY + padY + lineHeight * (idx + 0.5)
    ctx.fillText(line, localX + boxW / 2, y)
  })

  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
  if (!blob) throw new Error('Failed to encode caption overlay PNG.')
  return {
    bytes: new Uint8Array(await blob.arrayBuffer()),
    x: offsetX,
    y: offsetY,
    width: canvasW,
    height: canvasH,
  }
}
