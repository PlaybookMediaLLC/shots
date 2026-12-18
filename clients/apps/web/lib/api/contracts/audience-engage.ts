import { z } from 'zod'
import type { CrossAccountQuote } from 'screenshot-studio-backend-sdk'
import { defineContract, mirrors } from '@/lib/api/contract'
import { contentDraftIdSchema } from '@/lib/api/contracts/content-drafts'
import { isoInstantSchema } from '@/lib/api/contracts/settings-platform'
import { workspaceDocs } from '@/lib/api/contracts/workspace-docs'
import { draftChannelSchema } from '@/lib/write/document'

const itemParamsSchema = z.object({ itemId: contentDraftIdSchema })
const topicParamsSchema = z.object({ topicId: contentDraftIdSchema })
const postQuoteParamsSchema = z.object({ scheduledPostId: contentDraftIdSchema })
const postQuoteItemParamsSchema = z.object({
  quoteId: contentDraftIdSchema,
  scheduledPostId: contentDraftIdSchema,
})
const draftEntitlement = { 'x-shots-entitlement': { feature: 'content:drafts' } }

/** One ICP Engagement Radar topic watch. */
export const engagementTopicSchema = z.object({
  active: z.boolean(),
  createdAt: isoInstantSchema,
  id: z.string(),
  lastPolledAt: isoInstantSchema.nullish(),
  query: z.string(),
  socialSetId: z.string().nullish(),
  sources: z.array(z.string()),
})

/** Input for creating an ICP Engagement Radar topic watch. */
export const engagementTopicInputSchema = z
  .object({
    query: z.string().trim().min(2).max(120),
    socialSetId: contentDraftIdSchema.nullish(),
    sources: z
      .array(z.enum(['hn', 'bluesky', 'reddit']))
      .max(3)
      .optional(),
  })
  .strict()

/** One surfaced public conversation for human-only engagement. */
export const engagementOpportunitySchema = z.object({
  authorHandle: z.string(),
  discoveredAt: isoInstantSchema,
  draftedReply: z.string().nullish(),
  excerpt: z.string(),
  externalId: z.string(),
  id: z.string(),
  relevanceScore: z.number().int(),
  socialSetId: z.string().nullish(),
  source: z.string(),
  status: z.enum(['NEW', 'SAVED', 'REPLIED', 'DISMISSED']),
  title: z.string(),
  topicId: z.string().nullish(),
  url: z.string(),
})

/** One incoming reply/comment on a published workspace post. */
export const socialInboxReplySchema = z.object({
  authorHandle: z.string(),
  authorName: z.string(),
  body: z.string(),
  channelConnectionId: z.string(),
  createdAt: isoInstantSchema,
  id: z.string(),
  parentRemotePostId: z.string(),
  platform: z.string(),
  remoteCommentId: z.string(),
  remoteUrl: z.string().nullish(),
  repliedAt: isoInstantSchema.nullish(),
  scheduledPostId: z.string().nullish(),
  socialSetId: z.string().nullish(),
  status: z.enum(['UNREAD', 'REPLIED', 'ARCHIVED']),
})

/** One linked pre-launch cross-account quote post. */
export const crossAccountQuoteSchema = mirrors<CrossAccountQuote>()(
  z.object({
    reconfirmation: z
      .object({
        published: z.boolean(),
        target: z.string(),
        url: z.url({ protocol: /^https$/ }).optional(),
      })
      .optional(),
    rootDraftId: z.string().nullish(),
    rootChannelConnectionId: z.string().nullish(),
    caption: z.string(),
    childScheduledPostId: z.string().nullish(),
    createdAt: isoInstantSchema,
    delayMinutes: z.number().int(),
    failureMessage: z.string().nullish(),
    id: z.string(),
    platform: z.string(),
    quoteChannelConnectionId: z.string(),
    quoteSocialSetId: z.string(),
    rootScheduledPostId: z.string(),
    status: z.enum(['PENDING', 'SCHEDULED', 'PUBLISHED', 'CANCELLED', 'FAILED']),
  })
)

/** Input for creating a cross-account delayed quote chain entry. */
export const crossAccountQuoteInputSchema = z
  .object({
    reconfirmQuoteId: contentDraftIdSchema.optional(),
    confirmedTarget: z.string().min(1).max(2048).optional(),
    caption: z.string().trim().min(1).max(3_000),
    delayMinutes: z.number().int().min(1).max(10_080),
    quoteChannelConnectionId: contentDraftIdSchema,
    quoteSocialSetId: contentDraftIdSchema,
  })
  .strict()

/** One generated angle in the 4-Angle Hook Generator. */
export const hookAngleSchema = z.object({
  angle: z.enum(['story', 'proof', 'contrast', 'tactical']),
  hook: z.string(),
  suggestedVisual: z.string(),
})

/** `GET /api/v1/engage/topics` */
export const listEngagementTopicsContract = defineContract({
  method: 'GET',
  name: 'audience-growth.engage.topics.list',
  output: z.object({ items: z.array(engagementTopicSchema) }),
  path: '/api/v1/engage/topics',
  summary: 'List ICP engagement radar topics',
})

/** `POST /api/v1/engage/topics` */
export const createEngagementTopicContract = defineContract({
  body: engagementTopicInputSchema,
  method: 'POST',
  name: 'audience-growth.engage.topics.create',
  output: engagementTopicSchema,
  path: '/api/v1/engage/topics',
  status: 201,
  summary: 'Create an ICP engagement radar topic',
})

/** `DELETE /api/v1/engage/topics/{topicId}` */
export const deleteEngagementTopicContract = defineContract({
  method: 'DELETE',
  name: 'audience-growth.engage.topics.delete',
  output: z.object({ deleted: z.boolean() }),
  params: topicParamsSchema,
  path: '/api/v1/engage/topics/{topicId}',
  summary: 'Delete an ICP engagement radar topic',
})

/** `GET /api/v1/engage/opportunities` */
export const listEngagementOpportunitiesContract = defineContract({
  access: { apiKeyScope: 'artifact:read', feature: 'content:drafts', permission: 'artifact:read' },
  docs: workspaceDocs({
    description:
      'Lists compliant public conversations surfaced across Hacker News, Bluesky, and Reddit for human-reviewed helpful replies. Never posts automated replies.',
    extensions: draftEntitlement,
    operationId: 'listEngagementOpportunities',
    outputName: 'EngagementOpportunityList',
    responses: { '200': 'Surfaced engagement opportunities.' },
    tag: 'Workspace',
  }),
  method: 'GET',
  name: 'audience-growth.engage.opportunities.list',
  output: z.object({ items: z.array(engagementOpportunitySchema) }),
  path: '/api/v1/engage/opportunities',
  query: z.object({
    limit: z.coerce.number().int().min(1).max(100).optional(),
    status: z.enum(['ALL', 'NEW', 'SAVED', 'REPLIED', 'DISMISSED']).optional(),
  }),
  summary: 'List engagement opportunities',
})

/** `PATCH /api/v1/engage/opportunities/{itemId}` */
export const updateEngagementOpportunityContract = defineContract({
  body: z
    .object({
      draftedReply: z.string().max(2_000).nullish(),
      status: z.enum(['NEW', 'SAVED', 'REPLIED', 'DISMISSED']).optional(),
    })
    .strict(),
  method: 'PATCH',
  name: 'audience-growth.engage.opportunities.update',
  output: engagementOpportunitySchema,
  params: itemParamsSchema,
  path: '/api/v1/engage/opportunities/{itemId}',
  summary: 'Update engagement opportunity status or saved reply draft',
})

/** `POST /api/v1/engage/scan` */
export const scanEngagementTopicsContract = defineContract({
  body: z.object({ topicId: contentDraftIdSchema.optional() }).strict().optional(),
  method: 'POST',
  name: 'audience-growth.engage.scan',
  output: z.object({ items: z.array(engagementOpportunitySchema) }),
  path: '/api/v1/engage/scan',
  summary: 'Scan public Hacker News, Bluesky, and Reddit feeds for active topics',
})

/** `GET /api/v1/engage/inbox` */
export const listSocialInboxRepliesContract = defineContract({
  method: 'GET',
  name: 'audience-growth.engage.inbox.list',
  output: z.object({ items: z.array(socialInboxReplySchema) }),
  path: '/api/v1/engage/inbox',
  query: z.object({
    limit: z.coerce.number().int().min(1).max(100).optional(),
    status: z.enum(['ALL', 'UNREAD', 'REPLIED', 'ARCHIVED']).optional(),
  }),
  summary: 'List replies on published workspace posts',
})

/** `PATCH /api/v1/engage/inbox/{itemId}` */
export const updateSocialInboxReplyContract = defineContract({
  body: z.object({ status: z.enum(['UNREAD', 'REPLIED', 'ARCHIVED']) }).strict(),
  method: 'PATCH',
  name: 'audience-growth.engage.inbox.update',
  output: socialInboxReplySchema,
  params: itemParamsSchema,
  path: '/api/v1/engage/inbox/{itemId}',
  summary: 'Update reply inbox status',
})

/** `POST /api/v1/engage/draft-reply` */
export const draftEngagementReplyContract = defineContract({
  body: z
    .object({
      authorHandle: z.string().max(120).optional(),
      excerpt: z.string().trim().min(1).max(3_000),
      socialSetId: contentDraftIdSchema.optional(),
      source: z.string().max(40),
      title: z.string().max(300).optional(),
    })
    .strict(),
  method: 'POST',
  name: 'audience-growth.engage.draft-reply',
  output: z.object({ reply: z.string() }),
  path: '/api/v1/engage/draft-reply',
  summary: 'Draft a helpful, zero-pitch reply for human review before posting',
})

/** `GET /api/v1/scheduled-posts/{scheduledPostId}/cross-quotes` */
export const listCrossAccountQuotesContract = defineContract({
  method: 'GET',
  name: 'audience-growth.cross-quotes.list',
  output: z.object({ items: z.array(crossAccountQuoteSchema) }),
  params: postQuoteParamsSchema,
  path: '/api/v1/scheduled-posts/{scheduledPostId}/cross-quotes',
  summary: 'List delayed cross-account quote posts attached to a scheduled post',
})

/** `POST /api/v1/scheduled-posts/{scheduledPostId}/cross-quotes` */
export const createCrossAccountQuoteContract = defineContract({
  body: crossAccountQuoteInputSchema,
  method: 'POST',
  name: 'audience-growth.cross-quotes.create',
  output: crossAccountQuoteSchema,
  params: postQuoteParamsSchema,
  path: '/api/v1/scheduled-posts/{scheduledPostId}/cross-quotes',
  status: 201,
  summary: 'Attach a delayed cross-account quote post to a scheduled post',
})

/** `DELETE /api/v1/scheduled-posts/{scheduledPostId}/cross-quotes/{quoteId}` */
export const deleteCrossAccountQuoteContract = defineContract({
  method: 'DELETE',
  name: 'audience-growth.cross-quotes.delete',
  output: z.object({ deleted: z.boolean() }),
  params: postQuoteItemParamsSchema,
  path: '/api/v1/scheduled-posts/{scheduledPostId}/cross-quotes/{quoteId}',
  summary: 'Remove a pending cross-account quote post',
})

/** `POST /api/v1/content-drafts/hooks` */
export const generateHooksContract = defineContract({
  body: z
    .object({
      channel: draftChannelSchema,
      draftId: contentDraftIdSchema.optional(),
      socialSetId: contentDraftIdSchema.optional(),
      topic: z.string().trim().min(4).max(3_000),
    })
    .strict(),
  method: 'POST',
  name: 'content-drafts.hooks',
  output: z.object({ angles: z.array(hookAngleSchema).min(1).max(4) }),
  path: '/api/v1/content-drafts/hooks',
  summary:
    'Generate 4 distinct audience-growth hooks (story, proof, contrast, tactical) in brand voice',
})

/** `POST /api/v1/content-drafts/repurpose-url` */
export const repurposeUrlContract = defineContract({
  body: z
    .object({
      channels: z.array(draftChannelSchema).min(1).max(6),
      socialSetId: contentDraftIdSchema.optional(),
      url: z.string().trim().min(8).max(2_000),
    })
    .strict(),
  method: 'POST',
  name: 'content-drafts.repurpose-url',
  output: z.object({
    posts: z.array(
      z.object({
        caption: z.string(),
        channel: draftChannelSchema,
        suggestedVisual: z.string(),
      })
    ),
    sourceTitle: z.string(),
    sourceUrl: z.string(),
  }),
  path: '/api/v1/content-drafts/repurpose-url',
  summary:
    'Fetch a public changelog or blog URL safely and repurpose it into channel-tailored drafts',
})
