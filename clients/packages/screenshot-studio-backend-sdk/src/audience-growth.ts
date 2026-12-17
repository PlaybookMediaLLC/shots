import type { VoiceDNA } from './settings-platform.ts'

/** One audience-growth content pillar (RFC 037). */
export type ContentPillar = {
  active: boolean
  createdAt: string
  description: string
  exampleAngles: string[]
  id: string
  name: string
  requiresProof: boolean
  socialSetId: string | null
  sortOrder: number
  targetSharePct: number
  updatedAt: string
}

/** Creates or updates a content pillar. */
export type ContentPillarInput = {
  active?: boolean
  description?: string
  exampleAngles?: string[]
  name: string
  requiresProof?: boolean
  sortOrder?: number
  targetSharePct?: number
}

/** Weekly proof-of-work digest schedule settings (RFC 041). */
export type WeeklyDigestConfig = {
  channels: string[]
  dayOfWeek: number
  enabled: boolean
  id: string
  includeGithubPrs: boolean
  includeReleases: boolean
  includeVoiceNotes: boolean
  lastRunAt?: string | null
  localTime: string
  nextRunAt?: string | null
  pausedUntil?: string | null
  postsPerWeek: number
  socialSetId: string
  timeZone: string
}

/** Updates weekly proof-of-work digest settings. */
export type WeeklyDigestConfigInput = {
  channels?: string[]
  dayOfWeek?: number
  enabled?: boolean
  includeGithubPrs?: boolean
  includeReleases?: boolean
  includeVoiceNotes?: boolean
  localTime?: string
  pausedUntil?: string | null
  postsPerWeek?: number
  timeZone?: string
}

/** One executed weekly proof digest batch. */
export type WeeklyDigestRun = {
  createdAt: string
  draftIds: string[]
  errorMessage?: string | null
  id: string
  isoWeek: number
  isoYear: number
  pillarBreakdown: Record<string, number>
  signalCount: number
  socialSetId: string
  status: 'RUNNING' | 'READY_FOR_REVIEW' | 'SKIPPED' | 'FAILED'
  summary: string
}

/** Voice DNA extraction result from published posts and samples. */
export type VoiceDNAExtractionResult = {
  sampleCount: number
  samplesAdded: number
  savedToSet: boolean
  topSamples: string[]
  voiceDna: VoiceDNA
}

/** One saved inspiration / swipe file snippet. */
export type SwipeItem = {
  authorHandle?: string | null
  content: string
  createdAt: string
  id: string
  platform?: string | null
  socialSetId?: string | null
  sourceUrl?: string | null
  tags: string[]
  title: string
}

/** Creates a swipe file snippet. */
export type SwipeItemInput = {
  authorHandle?: string | null
  content: string
  platform?: string | null
  socialSetId?: string | null
  sourceUrl?: string | null
  tags?: string[]
  title?: string
}

/** One ICP Engagement Radar search watch. */
export type EngagementTopic = {
  active: boolean
  createdAt: string
  id: string
  lastPolledAt?: string | null
  query: string
  socialSetId?: string | null
  sources: string[]
}

/** Creates an engagement topic watch. */
export type EngagementTopicInput = {
  query: string
  socialSetId?: string | null
  sources?: string[]
}

/** One surfaced public conversation for human-only engagement. */
export type EngagementOpportunity = {
  authorHandle: string
  discoveredAt: string
  draftedReply?: string | null
  excerpt: string
  externalId: string
  id: string
  relevanceScore: number
  socialSetId?: string | null
  source: string
  status: 'NEW' | 'SAVED' | 'REPLIED' | 'DISMISSED'
  title: string
  topicId?: string | null
  url: string
}

/** One incoming reply/comment on a published workspace post. */
export type SocialInboxReply = {
  authorHandle: string
  authorName: string
  body: string
  channelConnectionId: string
  createdAt: string
  id: string
  parentRemotePostId: string
  platform: string
  remoteCommentId: string
  remoteUrl?: string | null
  repliedAt?: string | null
  scheduledPostId?: string | null
  socialSetId?: string | null
  status: 'UNREAD' | 'REPLIED' | 'ARCHIVED'
}

/** One linked pre-launch cross-account quote post. */
export type CrossAccountQuote = {
  reconfirmation?: { published: boolean; target: string; url?: string }
  caption: string
  childScheduledPostId?: string | null
  createdAt: string
  delayMinutes: number
  failureMessage?: string | null
  id: string
  platform: string
  quoteChannelConnectionId: string
  quoteSocialSetId: string
  rootDraftId?: string | null
  rootChannelConnectionId?: string | null
  rootScheduledPostId: string
  status: 'PENDING' | 'SCHEDULED' | 'PUBLISHED' | 'CANCELLED' | 'FAILED'
}

/** Creates a linked cross-account quote post. */
export type CrossAccountQuoteInput = {
  reconfirmQuoteId?: string
  confirmedTarget?: string
  caption: string
  delayMinutes: number
  quoteChannelConnectionId: string
  quoteSocialSetId: string
}

/** One top-performing past post eligible for 1-click remixing. */
export type EvergreenWinner = {
  caption: string
  id: string
  metrics: Record<string, number>
  platform: string
  publishedAt: string
  score: number
  source: 'scheduled_post' | 'analytics_post'
  url?: string | null
}

/** One workspace-scoped tracked short link. */
export type ShortLink = {
  clickCount: number
  code: string
  createdAt: string
  destinationUrl: string
  draftId?: string | null
  id: string
  lastClickedAt?: string | null
  platform?: string | null
  scheduledPostId?: string | null
  utmCampaign?: string | null
  utmMedium?: string | null
  utmSource?: string | null
}

/** Creates a tracked short link with optional UTMs. */
export type CreateShortLinkInput = {
  destinationUrl: string
  draftId?: string | null
  platform?: string | null
  scheduledPostId?: string | null
  utmCampaign?: string | null
  utmMedium?: string | null
  utmSource?: string | null
}

/** Records a public signup attribution event. */
export type AttributionEventInput = {
  detail?: string | null
  externalUserRef?: string | null
  shortLinkCode?: string | null
  source: string
  utmCampaign?: string | null
  utmMedium?: string | null
  utmSource?: string | null
}

/** Workspace attribution clicks & signups summary. */
export type AttributionSummary = {
  attributedSignups: number
  clicksByPlatform: Record<string, number>
  organizationId: string
  signupsBySource: Record<string, number>
  topLinks: ShortLink[]
  totalClicks: number
  totalShortLinks: number
}

/** One evidence-backed insight inside a Growth Brief (RFC 040). */
export type GrowthInsight = {
  applied: boolean
  evidence: string
  id: string
  suggestedRule?: string
  title: string
}

/** One inspectable Weekly Growth Brief (RFC 040). */
export type GrowthBrief = {
  attributedSignups: number
  createdAt: string
  id: string
  insights: GrowthInsight[]
  periodEnd: string
  periodStart: string
  postsAnalyzed: number
  socialSetId: string
  topFormat: string
  topPillar: string
  totalClicks: number
  totalEngagements: number
}
