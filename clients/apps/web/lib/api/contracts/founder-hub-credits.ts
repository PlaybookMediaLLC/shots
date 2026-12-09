import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'

/** Request body for metering hosted Founder Hub AI, STT, and research credits. */
export const founderHubConsumeCreditsBodySchema = z.object({
  credits: z.number().int().min(1).max(10_000),
  action: z.enum(['llm', 'stt', 'research', 'diarization']).default('llm'),
})

/** Response payload reporting debited and remaining monthly AI credits. */
export const founderHubConsumeCreditsOutputSchema = z.object({
  consumed: z.number().int().min(1),
  remaining: z.number().int().min(0),
})

/**
 * Meters Founder Hub hosted AI, STT, and research usage against the active
 * Shots workspace's monthly AI credit allowance and purchased credit packs.
 */
export const founderHubConsumeCreditsContract = defineContract({
  method: 'POST',
  name: 'founder-hub.credits.consume',
  path: '/api/founder-hub/credits/consume',
  summary: 'Consume Shots workspace AI credits for Founder Hub hosted AI/STT',
  maxBodyBytes: 4 * 1024,
  body: founderHubConsumeCreditsBodySchema,
  output: founderHubConsumeCreditsOutputSchema,
})
