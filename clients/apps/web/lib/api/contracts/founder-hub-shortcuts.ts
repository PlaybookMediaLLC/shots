import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'

/** Schema for a public curated Founder Hub AI prompt shortcut suggestion. */
export const webShortcutSuggestionSchema = z.object({
  slug: z.string().min(1),
  title: z.string().min(1),
  description: z.string(),
  category: z.string().min(1),
  prompt: z.string().min(1),
  targets: z.array(z.string()).default([]),
})

/** Validated curated AI prompt shortcut item served by `/api/shortcuts`. */
export type WebShortcutSuggestion = z.infer<typeof webShortcutSuggestionSchema>

/** Public curated AI prompt shortcuts consumed by Shots Founder Hub Desktop. */
export const getPublicFounderHubShortcutsContract = defineContract({
  method: 'GET',
  name: 'founder-hub.shortcuts.catalog',
  path: '/api/shortcuts',
  summary: 'List curated Shots Founder Hub AI prompt shortcuts',
  allowCors: true,
  output: z.array(webShortcutSuggestionSchema),
})
