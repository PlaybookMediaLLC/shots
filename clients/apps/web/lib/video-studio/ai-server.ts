import 'server-only'

import { generateText } from 'ai'
import { z } from 'zod'
import { models } from '@/lib/ai/models'
import { withAiCredits } from '@/lib/ai/metering'
import type { CaptionItem } from '@/lib/animation/motion-schema'
import {
  videoCaptionItemSchema,
  videoHighlightSuggestionSchema,
  type VideoHighlightSuggestion,
} from '@/lib/api/contracts/video-studio'
import type { OrganizationAccess } from '@/lib/auth/access'
import { transcribeVoiceMemo } from '@/lib/write/transcribe'
import { transcriptToTimedCues } from './subtitles'

export type { VideoHighlightSuggestion }

/**
 * Workspace-scoped, metered AI helpers for Video Studio:
 * - Transcription (reuses `transcribeVoiceMemo` + timed cue generation)
 * - Reviewable subtitle translation (preserves source transcript & cue timing)
 * - Highlight clip suggestions grounded in source transcript timestamps
 */

const TRANSLATION_BATCH_SIZE = 50

const translatedCueSchema = z.object({
  id: z.string(),
  text: z.string().trim().min(1).max(300),
})

const rawHighlightSuggestionSchema = videoHighlightSuggestionSchema.omit({ id: true })

function extractJsonArray(raw: string): unknown[] {
  const start = raw.indexOf('[')
  const end = raw.lastIndexOf(']')
  if (start === -1 || end === -1 || end <= start) return []
  try {
    const parsed: unknown = JSON.parse(raw.slice(start, end + 1))
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

/**
 * Transcribe extracted video audio through the workspace's metered transcription
 * model and map the transcript into editable timed captions.
 */
export async function transcribeVideoAudio(
  access: OrganizationAccess,
  audio: Uint8Array,
  mediaType: string,
  durationMs: number
): Promise<{ transcript: string; items: CaptionItem[] }> {
  const { transcript } = await transcribeVoiceMemo(access, audio, mediaType)
  const items = transcriptToTimedCues(transcript, Math.max(1_000, durationMs))
  return { transcript, items }
}

/**
 * Translate timed captions into `targetLanguage` for explicit author review.
 * Original cue IDs and timestamps are strictly preserved and the caller retains
 * the source transcript untouched. Chunks large tracks into 50-cue batches and
 * throws an explicit error if the model returns malformed or empty translations.
 */
export async function translateCaptionCues(
  access: OrganizationAccess,
  items: readonly CaptionItem[],
  targetLanguage: string,
  targetLanguageLabel?: string
): Promise<{ language: string; items: CaptionItem[] }> {
  if (items.length === 0) return { language: targetLanguage, items: [] }

  return withAiCredits(access, async () => {
    const label = targetLanguageLabel?.trim() || targetLanguage
    const translatedById = new Map<string, string>()

    for (let offset = 0; offset < items.length; offset += TRANSLATION_BATCH_SIZE) {
      const batch = items.slice(offset, offset + TRANSLATION_BATCH_SIZE)
      const payload = batch.map((cue) => ({ id: cue.id, text: cue.text }))
      const result = await generateText({
        model: models.languageModel('fast'),
        system:
          'You are a careful subtitle translator for product demos and release videos. Translate every caption faithfully into the target language, keeping concise subtitle phrasing and preserving exact product names, numbers, and claims. Return ONLY a JSON array of objects with keys "id" and "text", matching every input id in order. Never omit or invent claims.',
        prompt: `Target language: ${label} (${targetLanguage})\nCaptions JSON:\n${JSON.stringify(payload)}`,
        abortSignal: AbortSignal.timeout(60_000),
        maxRetries: 0,
      })

      const rawItems = extractJsonArray(result.text)
      let batchMatched = 0
      for (const candidate of rawItems) {
        const parsed = translatedCueSchema.safeParse(candidate)
        if (parsed.success && batch.some((cue) => cue.id === parsed.data.id)) {
          translatedById.set(parsed.data.id, parsed.data.text)
          batchMatched++
        }
      }
      if (batchMatched === 0) {
        throw new Error(
          'The translation model returned an unreadable response. Your original captions were kept unchanged; please retry.'
        )
      }
    }

    const translated: CaptionItem[] = items.map((source) =>
      videoCaptionItemSchema.parse({
        id: source.id,
        start: source.start,
        end: source.end,
        text: translatedById.get(source.id) ?? source.text,
      })
    )
    return { language: targetLanguage, items: translated }
  })
}

/**
 * Suggest short highlight clips grounded strictly in the timed transcript.
 * Every clip preserves complete product claims and exact source timestamps so
 * users can inspect and adjust in/out points before rendering.
 */
export async function suggestVideoHighlights(
  access: OrganizationAccess,
  items: readonly CaptionItem[],
  durationMs: number,
  targetCount = 3,
  maxClipSeconds = 45
): Promise<{ suggestions: VideoHighlightSuggestion[] }> {
  if (items.length === 0) return { suggestions: [] }

  return withAiCredits(access, async () => {
    const timeline = items.map((cue) => ({
      startMs: cue.start,
      endMs: cue.end,
      text: cue.text,
    }))
    const maxClipMs = maxClipSeconds * 1_000
    const result = await generateText({
      model: models.languageModel('drafting'),
      system:
        'You identify standalone short highlight clips from a timestamped product demo, release recording, or testimonial transcript. Every clip MUST start and end on complete sentences so product claims, caveats, and numbers keep their exact original meaning—never cut mid-claim or exaggerate. Return ONLY a JSON array of objects with keys: "title", "startMs", "endMs", "rationale", "preservedClaim". All timestamps must be integer milliseconds within the source duration.',
      prompt: `Total video duration: ${durationMs}ms\nRequested clips: up to ${targetCount}\nMaximum clip length: ${maxClipMs}ms\nTranscript JSON:\n${JSON.stringify(timeline)}`,
      abortSignal: AbortSignal.timeout(60_000),
      maxRetries: 0,
    })

    const raw = extractJsonArray(result.text)
    const suggestions: VideoHighlightSuggestion[] = []
    for (const entry of raw) {
      const parsed = rawHighlightSuggestionSchema.safeParse(entry)
      if (!parsed.success) continue
      // Discard inverted or out-of-range model outputs instead of fabricating clips.
      if (parsed.data.endMs <= parsed.data.startMs) continue
      const startMs = Math.max(0, Math.min(durationMs - 1_000, parsed.data.startMs))
      const clampedEnd = Math.min(durationMs, parsed.data.endMs, startMs + maxClipMs)
      if (clampedEnd <= startMs) continue
      suggestions.push({
        id: `hl-${suggestions.length + 1}`,
        title: parsed.data.title,
        startMs,
        endMs: clampedEnd,
        rationale: parsed.data.rationale,
        preservedClaim: parsed.data.preservedClaim,
      })
      if (suggestions.length >= targetCount) break
    }
    return { suggestions }
  })
}
