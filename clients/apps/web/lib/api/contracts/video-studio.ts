import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import { voiceMemoSchema } from '@/lib/write/voice-memo'

/** Maximum video duration (2 hours in ms) supported by Video Studio caption timelines. */
const VIDEO_MAX_DURATION_MS = 7_200_000

/**
 * Timed caption cue schema for Video Studio (same shape as Motion Editor's
 * `CaptionItem`, with timestamps up to 2 hours instead of Motion's 10-minute cap).
 */
export const videoCaptionItemSchema = z
  .object({
    id: z.string().min(1).max(64),
    start: z.number().int().min(0).max(VIDEO_MAX_DURATION_MS),
    end: z.number().int().min(0).max(VIDEO_MAX_DURATION_MS),
    text: z.string().trim().min(1).max(300),
  })
  .refine((cue) => cue.end > cue.start, { message: 'Caption end must be after start.' })

/** Request payload for transcribing extracted video audio into editable timed captions. */
export const videoTranscribeBodySchema = voiceMemoSchema
  .pick({ audio: true, mediaType: true })
  .extend({
    durationMs: z.number().int().min(1_000).max(VIDEO_MAX_DURATION_MS),
  })
  .strict()

/** Response payload returning the full transcript and editable timed caption cues. */
export const videoTranscribeOutputSchema = z.object({
  transcript: z.string(),
  items: z.array(videoCaptionItemSchema),
})

/** `POST /api/v1/video/transcribe` */
export const videoTranscribeContract = defineContract({
  body: videoTranscribeBodySchema,
  maxBodyBytes: 15 * 1024 * 1024,
  method: 'POST',
  name: 'video.transcribe',
  output: videoTranscribeOutputSchema,
  path: '/api/v1/video/transcribe',
  summary: 'Transcribe extracted video audio into editable timed caption cues',
})

/** Request payload for translating timed caption cues for explicit author review. */
export const videoTranslateCaptionsBodySchema = z.strictObject({
  items: z.array(videoCaptionItemSchema).min(1).max(500),
  targetLanguage: z.string().regex(/^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8}){0,3}$/),
  targetLanguageLabel: z.string().trim().min(1).max(80).optional(),
})

/** Response payload containing reviewed translated cues with original timings preserved. */
export const videoTranslateCaptionsOutputSchema = z.object({
  language: z.string(),
  items: z.array(videoCaptionItemSchema),
})

/** `POST /api/v1/video/translate-captions` */
export const videoTranslateCaptionsContract = defineContract({
  body: videoTranslateCaptionsBodySchema,
  maxBodyBytes: 512 * 1024,
  method: 'POST',
  name: 'video.translate-captions',
  output: videoTranslateCaptionsOutputSchema,
  path: '/api/v1/video/translate-captions',
  summary: 'Translate timed captions into another language while retaining the source transcript',
})

/** Request payload for suggesting short highlight clips grounded in transcript timestamps. */
export const videoSuggestHighlightsBodySchema = z.strictObject({
  items: z.array(videoCaptionItemSchema).min(1).max(500),
  durationMs: z.number().int().min(1_000).max(VIDEO_MAX_DURATION_MS),
  targetCount: z.number().int().min(1).max(8).default(3),
  maxClipSeconds: z.number().int().min(5).max(180).default(45),
})

/** One suggested short highlight clip with exact source timestamps and claim note. */
export const videoHighlightSuggestionSchema = z.object({
  id: z.string(),
  title: z.string().trim().min(2).max(90),
  startMs: z.number().int().min(0),
  endMs: z.number().int().positive(),
  rationale: z.string().trim().min(4).max(240),
  preservedClaim: z.string().trim().min(2).max(240),
})

/** Type for a suggested highlight clip, derived from `videoHighlightSuggestionSchema`. */
export type VideoHighlightSuggestion = z.infer<typeof videoHighlightSuggestionSchema>

/** Response payload containing suggested highlight clips. */
export const videoSuggestHighlightsOutputSchema = z.object({
  suggestions: z.array(videoHighlightSuggestionSchema),
})

/** `POST /api/v1/video/suggest-highlights` */
export const videoSuggestHighlightsContract = defineContract({
  body: videoSuggestHighlightsBodySchema,
  maxBodyBytes: 512 * 1024,
  method: 'POST',
  name: 'video.suggest-highlights',
  output: videoSuggestHighlightsOutputSchema,
  path: '/api/v1/video/suggest-highlights',
  summary: 'Suggest short highlight clips with source timestamps preserving product claims',
})
