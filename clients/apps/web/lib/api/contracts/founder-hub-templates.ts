import {
  founderHubTemplateSchema,
  founderHubTemplatePageSchema,
  founderHubTemplateQuerySchema,
  founderHubTemplateUpdateSchema,
} from 'screenshot-studio-backend-sdk'
import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'

/** Read the person's own summary templates, independent of workspace membership. */
export const getFounderHubTemplatesContract = defineContract({
  method: 'GET',
  name: 'founder-hub.templates.list',
  path: '/api/founder-hub/templates',
  summary: 'Read Founder Hub summary templates',
  query: founderHubTemplateQuerySchema,
  output: founderHubTemplatePageSchema,
})

/** Preserve content, ordering and concurrent edits in the Shots-owned library. */
export const updateFounderHubTemplateContract = defineContract({
  method: 'PATCH',
  name: 'founder-hub.templates.update',
  path: '/api/founder-hub/templates/{id}',
  summary: 'Update a Founder Hub summary template',
  params: z.object({ id: founderHubTemplateSchema.shape.id }),
  body: founderHubTemplateUpdateSchema,
  output: founderHubTemplateSchema,
})

/** Schema for a public curated Founder Hub meeting summary template suggestion. */
export const webTemplateSuggestionSchema = z.object({
  slug: z.string().min(1),
  title: z.string().min(1),
  description: z.string(),
  category: z.string().min(1),
  targets: z.array(z.string()).default([]),
  sections: z.array(
    z.object({
      title: z.string().min(1),
      description: z.string().default(''),
    })
  ),
})
/** Validated curated meeting summary template item served by `/api/templates`. */
export type WebTemplateSuggestion = z.infer<typeof webTemplateSuggestionSchema>

/** Public curated meeting summary templates consumed by Shots Founder Hub Desktop. */
export const getPublicFounderHubTemplatesContract = defineContract({
  method: 'GET',
  name: 'founder-hub.templates.catalog',
  path: '/api/templates',
  summary: 'List curated Shots Founder Hub meeting summary templates',
  allowCors: true,
  output: z.array(webTemplateSuggestionSchema),
})
