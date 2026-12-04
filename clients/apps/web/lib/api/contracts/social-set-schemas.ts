import { z } from 'zod'
import { draftChannelSchema } from '@/lib/write/document'

/** One X follow-up a new draft starts with. */
export const engagementRuleSchema = z.object({
  atLikes: z.number().int().min(0).max(1_000_000),
  enabled: z.boolean(),
  text: z.string().max(1_000).optional(),
})

/** One reusable Auto-Plug CTA preset saved on a social set. */
export const plugPresetSchema = z.object({
  atLikes: z.number().int().min(1).max(1_000_000),
  id: z.string().max(64),
  metric: z.string().max(20).optional(),
  name: z.string().min(1).max(60),
  text: z.string().min(1).max(1_000),
})

/** A set's default X follow-ups and growth settings. */
export const engagementSchema = z.object({
  autoPlug: engagementRuleSchema,
  autoRepost: engagementRuleSchema,
  autoUtm: z.boolean().optional(),
  plugPresets: z.array(plugPresetSchema).max(10).optional(),
  utmCampaignDefault: z.string().max(80).optional(),
})

/** A draft platform a default or guidance can name. */
export const draftPlatformSchema = draftChannelSchema

/** Measurable structural traits extracted from past posts (Voice DNA). */
export const voiceDnaSchema = z.object({
  medianWords: z.number().int().min(0).max(5_000).optional(),
  neverSays: z.array(z.string().max(80)).max(20).optional(),
  perspectiveRatio: z.string().max(100).optional(),
  punctuationStyle: z.string().max(200).optional(),
  rhetoricalFrames: z.array(z.string().max(120)).max(10).optional(),
})

/** Reusable slash-command writing transform saved on a social set. */
export const customPromptSchema = z.object({
  id: z.string().max(64),
  instruction: z.string().min(1).max(500),
  label: z.string().min(1).max(60),
})

/** How a set writes; it refines the workspace brand voice. */
export const styleGuideSchema = z.object({
  audience: z.string().max(300),
  customPrompts: z.array(customPromptSchema).max(15).optional(),
  endings: z.array(z.string().max(280)).max(10),
  formatting: z.string().max(600),
  memoryRules: z.array(z.string().max(240)).max(30).optional(),
  openings: z.array(z.string().max(280)).max(10),
  platformGuidance: z.record(z.string(), z.string().max(600)),
  prohibitedPhrases: z.array(z.string().max(80)).max(30),
  terminology: z.array(z.string().max(80)).max(30),
  tone: z.string().max(300),
  voiceDna: voiceDnaSchema.nullish(),
})
