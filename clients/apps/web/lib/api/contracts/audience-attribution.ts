import { z } from 'zod'
import { defineContract } from '@/lib/api/contract'
import { contentDraftIdSchema } from '@/lib/api/contracts/content-drafts'
import { isoInstantSchema } from '@/lib/api/contracts/settings-platform'
import { workspaceDocs } from '@/lib/api/contracts/workspace-docs'

const setParamsSchema = z.object({ id: contentDraftIdSchema })
const briefInsightParamsSchema = z.object({
  briefId: contentDraftIdSchema,
  id: contentDraftIdSchema,
  insightId: contentDraftIdSchema,
})
const draftEntitlement = { 'x-shots-entitlement': { feature: 'content:drafts' } }

/** One workspace-scoped tracked short link. */
export const shortLinkSchema = z.object({
  clickCount: z.number().int(),
  code: z.string(),
  createdAt: isoInstantSchema,
  destinationUrl: z.string(),
  draftId: z.string().nullish(),
  id: z.string(),
  lastClickedAt: isoInstantSchema.nullish(),
  platform: z.string().nullish(),
  scheduledPostId: z.string().nullish(),
  utmCampaign: z.string().nullish(),
  utmMedium: z.string().nullish(),
  utmSource: z.string().nullish(),
})

/** Input for creating a tracked short link with automatic UTM tagging. */
export const createShortLinkInputSchema = z
  .object({
    destinationUrl: z.string().trim().min(8).max(2_000),
    draftId: contentDraftIdSchema.nullish(),
    platform: z.string().max(40).nullish(),
    scheduledPostId: contentDraftIdSchema.nullish(),
    utmCampaign: z.string().max(120).nullish(),
    utmMedium: z.string().max(80).nullish(),
    utmSource: z.string().max(80).nullish(),
  })
  .strict()

/** Aggregated attribution summary of clicks and signups. */
export const attributionSummarySchema = z.object({
  attributedSignups: z.number().int(),
  clicksByPlatform: z.record(z.string(), z.number().int()),
  organizationId: z.string(),
  signupsBySource: z.record(z.string(), z.number().int()),
  topLinks: z.array(shortLinkSchema),
  totalClicks: z.number().int(),
  totalShortLinks: z.number().int(),
})

/** One evidence-backed insight inside a Growth Brief (RFC 040). */
export const growthInsightSchema = z.object({
  applied: z.boolean(),
  evidence: z.string(),
  id: z.string(),
  suggestedRule: z.string().optional(),
  title: z.string(),
})

/** One inspectable Weekly Growth Brief (RFC 040). */
export const growthBriefSchema = z.object({
  attributedSignups: z.number().int(),
  createdAt: isoInstantSchema,
  id: z.string(),
  insights: z.array(growthInsightSchema),
  periodEnd: isoInstantSchema,
  periodStart: isoInstantSchema,
  postsAnalyzed: z.number().int(),
  socialSetId: z.string(),
  topFormat: z.string(),
  topPillar: z.string(),
  totalClicks: z.number().int(),
  totalEngagements: z.number(),
})

/** `GET /api/v1/short-links` */
export const listShortLinksContract = defineContract({
  access: { apiKeyScope: 'analytics:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description: 'Lists workspace-scoped tracked short links and click counts.',
    extensions: draftEntitlement,
    operationId: 'listShortLinks',
    outputName: 'ShortLinkList',
    responses: { '200': 'Short links.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.short-links.list',
  output: z.object({ items: z.array(shortLinkSchema) }),
  path: '/api/v1/short-links',
  query: z.object({ limit: z.coerce.number().int().min(1).max(100).optional() }),
  summary: 'List tracked short links',
})

/** `POST /api/v1/short-links` */
export const createShortLinkContract = defineContract({
  access: { apiKeyScope: 'draft:write', feature: 'content:drafts', permission: 'artifact:edit' },
  body: createShortLinkInputSchema,
  docs: workspaceDocs({
    description: 'Creates a tracked redirect link with automatic UTM query parameters.',
    extensions: draftEntitlement,
    operationId: 'createShortLink',
    outputName: 'ShortLink',
    responses: { '201': 'Created short link.' },
    tag: 'Workspace',
  }),
  method: 'POST',
  name: 'audience-growth.short-links.create',
  output: shortLinkSchema,
  path: '/api/v1/short-links',
  status: 201,
  summary: 'Create a tracked short link',
})

/** `GET /api/v1/attribution/summary` */
export const getAttributionSummaryContract = defineContract({
  access: { apiKeyScope: 'analytics:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description: 'Returns short-link clicks by platform and attributed signups by source.',
    extensions: draftEntitlement,
    operationId: 'getAttributionSummary',
    outputName: 'AttributionSummary',
    responses: { '200': 'Attribution summary.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.attribution.summary',
  output: attributionSummarySchema,
  path: '/api/v1/attribution/summary',
  query: z.object({ days: z.coerce.number().int().min(1).max(366).optional() }),
  summary: 'Get social attribution summary',
})

/** `GET /api/v1/social-sets/{id}/growth-briefs` */
export const listGrowthBriefsContract = defineContract({
  access: { apiKeyScope: 'analytics:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description:
      'Lists inspectable weekly growth briefs with evidence-backed format, cadence, and attribution insights (RFC 040).',
    extensions: draftEntitlement,
    operationId: 'listGrowthBriefs',
    outputName: 'GrowthBriefList',
    responses: { '200': 'Growth briefs.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.briefs.list',
  output: z.object({ items: z.array(growthBriefSchema) }),
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/growth-briefs',
  query: z.object({ limit: z.coerce.number().int().min(1).max(20).optional() }),
  summary: 'List inspectable weekly growth briefs',
})

/** `POST /api/v1/social-sets/{id}/growth-briefs/generate` */
export const generateGrowthBriefContract = defineContract({
  body: z
    .object({ days: z.number().int().min(7).max(90).optional() })
    .strict()
    .optional(),
  method: 'POST',
  name: 'audience-growth.briefs.generate',
  output: growthBriefSchema,
  params: setParamsSchema,
  path: '/api/v1/social-sets/{id}/growth-briefs/generate',
  status: 201,
  summary: 'Generate an inspectable weekly growth brief',
})

/** `POST /api/v1/social-sets/{id}/growth-briefs/{briefId}/insights/{insightId}/apply` */
export const applyGrowthInsightContract = defineContract({
  method: 'POST',
  name: 'audience-growth.briefs.apply',
  output: growthBriefSchema,
  params: briefInsightParamsSchema,
  path: '/api/v1/social-sets/{id}/growth-briefs/{briefId}/insights/{insightId}/apply',
  summary: 'Apply a growth brief insight directly to the social set voice memory rules',
})

/** `POST /api/public/attribution/{orgId}` */
export const recordPublicAttributionContract = defineContract({
  body: z
    .object({
      detail: z.string().max(300).optional(),
      externalUserRef: z.string().max(120).optional(),
      shortLinkCode: z.string().max(32).optional(),
      source: z.string().trim().min(1).max(80),
      utmCampaign: z.string().max(120).optional(),
      utmMedium: z.string().max(80).optional(),
      utmSource: z.string().max(80).optional(),
    })
    .strict(),
  allowCors: true,
  cookieFree: true,
  method: 'POST',
  name: 'public.attribution.record',
  output: z.object({ recorded: z.boolean() }),
  params: z.object({ orgId: z.string().regex(/^[a-zA-Z0-9_-]{4,64}$/) }),
  path: '/api/public/attribution/{orgId}',
  status: 201,
  summary: 'Record a public signup attribution event from the embeddable widget',
})

/** `POST /api/public/profiles/{slug}/subscribe` */
export const subscribePublicProfileContract = defineContract({
  body: z
    .object({
      email: z.string().trim().email().max(320),
      name: z.string().trim().max(200).optional(),
    })
    .strict(),
  cookieFree: true,
  method: 'POST',
  name: 'public.profile.subscribe',
  output: z.object({ subscribed: z.boolean() }),
  params: z.object({ slug: z.string().regex(/^[0-9a-f]{24}$/) }),
  path: '/api/public/profiles/{slug}/subscribe',
  summary: 'Subscribe an email address through a public social-set Creator Hub',
})
