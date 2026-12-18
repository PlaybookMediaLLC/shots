import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import {
  addressedCommentsSchema,
  assistantInputSchema,
  refineInputSchema,
} from '@/lib/write/refine-actions'
import { voiceMemoSchema } from '@/lib/write/voice-memo'

/** `POST /api/v1/content-drafts/transcribe`; returns text for explicit author review. */
export const transcribeContract = defineContract({
  body: voiceMemoSchema,
  method: 'POST',
  name: 'content-drafts.transcribe',
  output: z.object({ transcript: z.string().min(1).max(7_600) }),
  path: '/api/v1/content-drafts/transcribe',
  summary: 'Transcribe a voice memo for review in the writing assistant',
})

/**
 * AI in the Write composer (RFC 025): Refine and the writing assistant.
 * Signed-in members who edit drafts use them; each call is charged to the
 * workspace's AI credits. Neither changes a draft: the composer applies a
 * refinement only when the writer accepts it.
 */

/** `POST /api/v1/content-drafts/refine` */
export const refineContract = defineContract({
  body: refineInputSchema,
  method: 'POST',
  name: 'content-drafts.refine',
  output: z.object({ texts: z.array(z.string()).min(1) }),
  path: '/api/v1/content-drafts/refine',
  summary: 'Refine texts of a draft with AI, one answer per text',
})

/** `POST /api/v1/content-drafts/assistant` */
export const assistantContract = defineContract({
  body: assistantInputSchema,
  method: 'POST',
  name: 'content-drafts.assistant',
  output: z.object({
    addressedComments: addressedCommentsSchema,
    memorySuggestion: z.string().max(240).optional(),
    proposedDraft: z.array(z.string()).max(25).optional(),
    reply: z.string(),
  }),
  path: '/api/v1/content-drafts/assistant',
  summary: "Ask the writing assistant about a draft, in the set's voice",
})
