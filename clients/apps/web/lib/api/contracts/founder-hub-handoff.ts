import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'

/** Destination surface in Shots for a Founder Hub desktop meeting handoff. */
export const founderHubHandoffTargetSchema = z.enum([
  'draft_post',
  'release_evidence',
  'studio_visual',
])
/** Validated destination surface for a Founder Hub desktop handoff. */
export type FounderHubHandoffTarget = z.infer<typeof founderHubHandoffTargetSchema>

/** Request body sent by Founder Hub desktop when handing off a session to Shots. */
export const founderHubHandoffBodySchema = z.object({
  target: founderHubHandoffTargetSchema,
  title: z.string().trim().min(1).max(200),
  content: z.string().trim().min(1).max(20_000),
  sessionId: z.string().trim().max(128).optional(),
  quote: z.string().trim().max(2_000).optional(),
})

/** Response payload returning the created entity id (when persisted) and Shots URL. */
export const founderHubHandoffOutputSchema = z.object({
  id: z.string().optional(),
  target: founderHubHandoffTargetSchema,
  url: z.string().url(),
})

/**
 * Turn a Founder Hub desktop meeting summary, transcript quote, or voice memo
 * into a reviewable Shots draft post, release brief, or Studio visual handoff.
 * Never auto-publishes; human review stays enforced in Shots.
 */
export const founderHubHandoffContract = defineContract({
  method: 'POST',
  name: 'founder-hub.handoff.create',
  path: '/api/founder-hub/handoff',
  summary: 'Send a Founder Hub meeting takeaway or quote to Shots',
  maxBodyBytes: 128 * 1024,
  body: founderHubHandoffBodySchema,
  output: founderHubHandoffOutputSchema,
})
