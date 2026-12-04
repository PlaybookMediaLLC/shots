import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import { contentDraftIdSchema } from '@/lib/api/contracts/content-drafts'
import { isoInstantSchema } from '@/lib/api/contracts/settings-platform'
import { voiceDnaSchema } from '@/lib/api/contracts/social-sets'
import { workspaceDocs } from '@/lib/api/contracts/workspace-docs'
import { draftChannelSchema } from '@/lib/write/document'

const setParamsSchema = z.object({ id: contentDraftIdSchema })
const pillarParamsSchema = z.object({ id: contentDraftIdSchema, pillarId: contentDraftIdSchema })
const itemParamsSchema = z.object({ itemId: contentDraftIdSchema })
const draftEntitlement = { 'x-shots-entitlement': { feature: 'content:drafts' } }

/** One audience-growth content pillar (RFC 037). */
export const contentPillarSchema = z.object({
  active: z.boolean(),
  createdAt: isoInstantSchema,
  description: z.string(),
  exampleAngles: z.array(z.string()),
  id: z.string(),
  name: z.string(),
  requiresProof: z.boolean(),
  socialSetId: z.string().nullable(),
  sortOrder: z.number().int(),
  targetSharePct: z.number().int().min(0).max(100),
  updatedAt: isoInstantSchema,
})

/** Creates or updates a content pillar. */
export const contentPillarInputSchema = z
  .object({
    active: z.boolean().optional(),
    description: z.string().max(300).optional(),
    exampleAngles: z.array(z.string().max(160)).max(8).optional(),
    name: z.string().trim().min(1).max(80),
    requiresProof: z.boolean().optional(),
    sortOrder: z.number().int().min(0).max(100).optional(),
    targetSharePct: z.number().int().min(0).max(100).optional(),
  })
  .strict()

/** Weekly proof-of-work digest configuration (RFC 041). */
export const weeklyDigestConfigSchema = z.object({
  channels: z.array(z.string()),
  dayOfWeek: z.number().int().min(0).max(6),
  enabled: z.boolean(),
  id: z.string(),
  includeGithubPrs: z.boolean(),
  includeReleases: z.boolean(),
  includeVoiceNotes: z.boolean(),
  lastRunAt: isoInstantSchema.nullish(),
  localTime: z.string(),
  nextRunAt: isoInstantSchema.nullish(),
  pausedUntil: isoInstantSchema.nullish(),
  postsPerWeek: z.number().int().min(1).max(7),
  socialSetId: z.string(),
  timeZone: z.string(),
})

/** Input for saving weekly digest settings. */
export const weeklyDigestConfigInputSchema = z
  .object({
    channels: z.array(draftChannelSchema).max(12).optional(),
    dayOfWeek: z.number().int().min(0).max(6).optional(),
    enabled: z.boolean().optional(),
    includeGithubPrs: z.boolean().optional(),
    includeReleases: z.boolean().optional(),
    includeVoiceNotes: z.boolean().optional(),
    localTime: z
      .string()
      .regex(/^(?:[01]\d|2[0-3]):[0-5]\d$/)
      .optional(),
    pausedUntil: isoInstantSchema.nullish(),
    postsPerWeek: z.number().int().min(1).max(7).optional(),
    timeZone: z.string().max(64).optional(),
  })
  .strict()

/** One executed weekly proof digest run. */
export const weeklyDigestRunSchema = z.object({
  createdAt: isoInstantSchema,
  draftIds: z.array(z.string()),
  errorMessage: z.string().nullish(),
  id: z.string(),
  isoWeek: z.number().int(),
  isoYear: z.number().int(),
  pillarBreakdown: z.record(z.string(), z.number().int()),
  signalCount: z.number().int(),
  socialSetId: z.string(),
  status: z.enum(['RUNNING', 'READY_FOR_REVIEW', 'SKIPPED', 'FAILED']),
  summary: z.string(),
})

/** Voice DNA extraction result from published posts and samples. */
export const voiceDnaExtractionSchema = z.object({
  sampleCount: z.number().int(),
  samplesAdded: z.number().int(),
  savedToSet: z.boolean(),
  topSamples: z.array(z.string()),
  voiceDna: voiceDnaSchema,
})

/** One saved inspiration or swipe file snippet. */
export const swipeItemSchema = z.object({
  authorHandle: z.string().nullish(),
  content: z.string(),
  createdAt: isoInstantSchema,
  id: z.string(),
  platform: z.string().nullish(),
  socialSetId: z.string().nullish(),
  sourceUrl: z.string().nullish(),
  tags: z.array(z.string()),
  title: z.string(),
})

/** Input for creating a swipe file snippet. */
export const swipeItemInputSchema = z
  .object({
    authorHandle: z.string().max(80).nullish(),
    content: z.string().trim().min(1).max(5_000),
    platform: z.string().max(40).nullish(),
    socialSetId: contentDraftIdSchema.nullish(),
    sourceUrl: z.string().max(500).nullish(),
    tags: z.array(z.string().max(40)).max(10).optional(),
    title: z.string().max(140).optional(),
  })
  .strict()

/** One top-performing past post eligible for 1-click remixing. */
export const evergreenWinnerSchema = z.object({
  caption: z.string(),
  id: z.string(),
  metrics: z.record(z.string(), z.number()),
  platform: z.string(),
  publishedAt: isoInstantSchema,
  score: z.number(),
  source: z.enum(['scheduled_post', 'analytics_post']),
  url: z.string().nullish(),
})

/** `GET /api/v1/social-sets/{id}/pillars` */
export const listContentPillarsContract = defineContract({
  access: { apiKeyScope: 'artifact:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description: 'Lists structured audience-growth content pillars for a visible social set.',
    extensions: draftEntitlement,
    operationId: 'listContentPillars',
    outputName: 'ContentPillarList',
    responses: { '200': 'Content pillars.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.pillars.list',
  output: z.object({ items: z.array(contentPillarSchema) }),
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/pillars',
  summary: 'List content pillars for a social set',
})

/** `POST /api/v1/social-sets/{id}/pillars/seed` */
export const seedContentPillarsContract = defineContract({
  method: 'POST',
  name: 'audience-growth.pillars.seed',
  output: z.object({ items: z.array(contentPillarSchema) }),
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/pillars/seed',
  summary: 'Seed default developer/founder content pillars for a social set',
})

/** `POST /api/v1/social-sets/{id}/pillars` */
export const createContentPillarContract = defineContract({
  body: contentPillarInputSchema,
  method: 'POST',
  name: 'audience-growth.pillars.create',
  output: contentPillarSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/pillars',
  status: 201,
  summary: 'Create a content pillar',
})

/** `PATCH /api/v1/social-sets/{id}/pillars/{pillarId}` */
export const updateContentPillarContract = defineContract({
  body: contentPillarInputSchema.partial(),
  method: 'PATCH',
  name: 'audience-growth.pillars.update',
  output: contentPillarSchema,
  params: pillarParamsSchema,
  path: '/api/v1/social-sets/{id}/pillars/{pillarId}',
  summary: 'Update a content pillar',
})

/** `DELETE /api/v1/social-sets/{id}/pillars/{pillarId}` */
export const deleteContentPillarContract = defineContract({
  method: 'DELETE',
  name: 'audience-growth.pillars.delete',
  output: z.object({ deleted: z.boolean() }),
  params: pillarParamsSchema,
  path: '/api/v1/social-sets/{id}/pillars/{pillarId}',
  summary: 'Delete a content pillar',
})

/** `GET /api/v1/social-sets/{id}/weekly-digest` */
export const getWeeklyDigestContract = defineContract({
  method: 'GET',
  name: 'audience-growth.digest.get',
  output: weeklyDigestConfigSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/weekly-digest',
  summary: 'Read weekly proof-of-work digest settings',
})

/** `PUT /api/v1/social-sets/{id}/weekly-digest` */
export const upsertWeeklyDigestContract = defineContract({
  body: weeklyDigestConfigInputSchema,
  method: 'PUT',
  name: 'audience-growth.digest.upsert',
  output: weeklyDigestConfigSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/weekly-digest',
  summary: 'Save weekly proof-of-work digest settings',
})

/** `GET /api/v1/social-sets/{id}/weekly-digest/runs` */
export const listWeeklyDigestRunsContract = defineContract({
  method: 'GET',
  name: 'audience-growth.digest.runs',
  output: z.object({ items: z.array(weeklyDigestRunSchema) }),
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/weekly-digest/runs',
  summary: 'List recent weekly proof digest runs',
})

/** `POST /api/v1/social-sets/{id}/weekly-digest/run-now` */
export const runWeeklyDigestContract = defineContract({
  access: { apiKeyScope: 'draft:write', feature: 'content:drafts', permission: 'artifact:edit' },
  body: z.object({ force: z.boolean().optional() }).strict().optional(),
  docs: workspaceDocs({
    description:
      'Gathers the past 7 days of real shipping signals and generates 3-5 review-ready draft posts aligned with active content pillars. Never auto-approves or auto-publishes.',
    extensions: draftEntitlement,
    operationId: 'runWeeklyProofDigest',
    outputName: 'WeeklyDigestRun',
    responses: { '200': 'Generated digest batch ready for review.' },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'audience-growth.digest.run',
  output: weeklyDigestRunSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/weekly-digest/run-now',
  summary: 'Run weekly proof digest now',
})

/** `POST /api/v1/social-sets/{id}/writing-assistant/extract-voice` */
export const extractVoiceDnaContract = defineContract({
  body: z.object({ apply: z.boolean().optional() }).strict().optional(),
  method: 'POST',
  name: 'audience-growth.voice.extract',
  output: voiceDnaExtractionSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/writing-assistant/extract-voice',
  summary: 'Extract Voice DNA traits from published posts and writing samples',
})

/** `GET /api/v1/swipe-items` */
export const listSwipeItemsContract = defineContract({
  access: { apiKeyScope: 'artifact:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description:
      'Lists saved inspiration snippets, hooks, and bookmarked posts in the workspace Swipe File.',
    extensions: draftEntitlement,
    operationId: 'listSwipeItems',
    outputName: 'SwipeItemList',
    responses: { '200': 'Swipe items.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.swipe.list',
  output: z.object({ items: z.array(swipeItemSchema) }),
  path: '/api/v1/swipe-items',
  query: z.object({
    limit: z.coerce.number().int().min(1).max(100).optional(),
    socialSetId: contentDraftIdSchema.optional(),
  }),
  summary: 'List workspace swipe file items',
})

/** `POST /api/v1/swipe-items` */
export const createSwipeItemContract = defineContract({
  access: { apiKeyScope: 'draft:write', feature: 'content:drafts', permission: 'artifact:edit' },
  body: swipeItemInputSchema,
  docs: workspaceDocs({
    description:
      'Saves an inspiration quote, hook, or bookmarked post into the workspace Swipe File.',
    extensions: draftEntitlement,
    operationId: 'createSwipeItem',
    outputName: 'SwipeItem',
    responses: { '201': 'Saved swipe item.' },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'audience-growth.swipe.create',
  output: swipeItemSchema,
  path: '/api/v1/swipe-items',
  status: 201,
  summary: 'Save a swipe file item',
})

/** `DELETE /api/v1/swipe-items/{itemId}` */
export const deleteSwipeItemContract = defineContract({
  method: 'DELETE',
  name: 'audience-growth.swipe.delete',
  output: z.object({ deleted: z.boolean() }),
  params: itemParamsSchema,
  path: '/api/v1/swipe-items/{itemId}',
  summary: 'Delete a swipe file item',
})

/** `GET /api/v1/social-sets/{id}/evergreen-winners` */
export const listEvergreenWinnersContract = defineContract({
  method: 'GET',
  name: 'audience-growth.evergreen.list',
  output: z.object({ items: z.array(evergreenWinnerSchema) }),
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/evergreen-winners',
  query: z.object({
    limit: z.coerce.number().int().min(1).max(30).optional(),
    minAgeDays: z.coerce.number().int().min(0).max(365).optional(),
  }),
  summary: 'List top-performing past posts eligible for evergreen remixing',
})
