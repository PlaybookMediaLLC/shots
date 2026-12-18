import { tiktokCreatorSchema } from './video-publishing.ts'
import { z } from 'zod'

/** A person's preferences (RFC 024); they follow the person across workspaces. */
export type UserPreferences = {
  /** Empty uses the standard palette. */
  accentColor: string
  automationEmails: boolean
  developerMode: boolean
  dismissedTips: string[]
  emailNotifications: boolean
  experiments: Record<string, boolean>
  navigation: 'compact' | 'dynamic' | 'expanded'
  postFailureAlerts: boolean
  postSummaryEmails: boolean
  showScrollbars: boolean
  textDirection: 'ltr' | 'rtl'
  theme: 'light' | 'dark' | 'system'
  /** The clock times read on; `auto` follows the browser locale. */
  timeFormat: 'auto' | '12h' | '24h'
  /** The display time zone; null follows the browser. */
  timeZone: string | null
  updatedAt: string | null
  useFilenameAsCaption: boolean
  version: number
  weekStart: 'monday' | 'sunday'
}

/** Changes the fields set; `baseVersion` refuses a stale save with 409. */
export type UserPreferencesUpdate = {
  accentColor?: string
  automationEmails?: boolean
  baseVersion?: number
  developerMode?: boolean
  dismissTip?: string
  emailNotifications?: boolean
  experiments?: Record<string, boolean>
  navigation?: UserPreferences['navigation']
  postFailureAlerts?: boolean
  postSummaryEmails?: boolean
  resetTips?: boolean
  showScrollbars?: boolean
  textDirection?: UserPreferences['textDirection']
  theme?: UserPreferences['theme']
  timeFormat?: UserPreferences['timeFormat']
  /** An empty string follows the browser. */
  timeZone?: string
  useFilenameAsCaption?: boolean
  weekStart?: UserPreferences['weekStart']
}

/** Result of signing out of all browser sessions and OAuth tokens atomically. */
export type RevokeAllSessionsResult = {
  revokedSessions: number
  revokedOAuthTokens: number
}

/** Current-week publishing progress against the workspace weekly posting goal. */
export type WeeklyGoalProgress = {
  goal: number | null
  publishedCount: number
  scheduledCount: number
  totalCount: number
  weekStart: string
  weekEnd: string
  timeZone: string
}

/** Partial workspace publishing settings update (weekly goal and server video processing). */
export type UpdateWorkspacePublishingSettingsInput = {
  weeklyPostingGoal?: number | null
  processVideosOnServer?: boolean
}

/** One experiment as a person sees it in a workspace. */
export type ExperimentState = {
  dependencies: string[]
  description: string
  disabledByAdmin: boolean
  enabled: boolean
  enforcement: string
  entitled: boolean
  entitlement: string
  id: string
  minAppVersion: string
  name: string
  optedIn: boolean
  status: 'experimental' | 'available' | 'promoted' | 'unavailable'
  userEditable: boolean
}

/** Something that must be resolved before an account can be deleted. */
export type AccountDeletionBlocker = {
  code: 'owns_workspace' | 'shared_attachments'
  message: string
  workspaceId: string
  workspaceName: string
}

/** The open account deletion request, if any, and what blocks one. */
export type AccountDeletionStatus = {
  blockers: AccountDeletionBlocker[]
  request: {
    executeAfter: string
    id: string
    requestedAt: string
    status: 'REQUESTED' | 'PROCESSING' | 'CANCELLED' | 'COMPLETED'
  } | null
}

/** An account's state, verified against its tenant-bound provider record. */
export const socialAccountHealthSchema = z.enum([
  'connected',
  'unverified',
  'reconnect_required',
  'expired',
  'revoked',
  'removed',
  'permission_required',
])

/** An account's verified health. */
export type SocialAccountHealth = z.output<typeof socialAccountHealthSchema>

/** A provider account and its durable social-set association. */
export const socialAccountSchema = z.object({
  avatarUrl: z.string().nullable(),
  createdAt: z.iso.datetime({ offset: true }),
  displayName: z.string().nullable(),
  handle: z.string().nullable(),
  health: socialAccountHealthSchema,
  id: z.string(),
  platform: z.string(),
  /** Legacy display field; never authorizes long posts or Articles. */
  premium: z.boolean(),
  /** Verified X weighted text limit; older API responses remain unknown. */
  tiktokCreator: tiktokCreatorSchema.nullish(),
  xCaptionLimit: z.union([z.literal(280), z.literal(25_000)]).nullish(),
  /** Verified Articles access, separate from long-post access. */
  xArticles: z.boolean().nullish(),
  /** Native quotes require the deployed app's approved X Enterprise grant. */
  xMixedMedia: z.boolean().optional(),
  xQuotes: z.boolean().optional(),
  /** The verified X account's video length in seconds; absent values do not permit X video. */
  xVideoMaxSeconds: z.number().int().nonnegative().nullish(),
  /** Verified Mastodon server poll limits; absent values do not permit a poll. */
  mastodonQuotes: z.boolean().nullish(),
  mastodonVideoMaxBytes: z.number().int().nonnegative().nullish(),
  mastodonVideoMaxFps: z.number().int().nonnegative().nullish(),
  mastodonMediaMimeTypes: z.array(z.string()).nullish(),
  blueskyVideoCanUpload: z.boolean().nullish(),
  blueskyVideoMaxBytes: z.number().int().nonnegative().nullish(),
  pollLimits: z
    .object({
      maxOptions: z.number().int(),
      maxOptionCharacters: z.number().int(),
      minDurationSeconds: z.number().int(),
      maxDurationSeconds: z.number().int(),
    })
    .nullish(),
  socialSetId: z.string().nullable(),
})

/** One connected account in a social set. */
export type SocialAccount = z.output<typeof socialAccountSchema>

/** One X follow-up a new draft starts with. */
export type EngagementRule = { atLikes: number; enabled: boolean; text?: string }

/** One reusable Auto-Plug CTA preset saved on a SocialSet. */
export type PlugPreset = {
  atLikes: number
  id: string
  metric?: string
  name: string
  text: string
}

/** A set's default X follow-ups and growth settings. */
export type Engagement = {
  autoPlug: EngagementRule
  autoRepost: EngagementRule
  autoUtm?: boolean
  plugPresets?: PlugPreset[]
  utmCampaignDefault?: string
}

/** Measurable structural voice traits extracted from past posts. */
export type VoiceDNA = {
  medianWords?: number
  neverSays?: string[]
  perspectiveRatio?: string
  punctuationStyle?: string
  rhetoricalFrames?: string[]
}

/** Reusable slash-command writing prompt saved on a SocialSet. */
export type CustomPrompt = {
  id: string
  instruction: string
  label: string
}

/** How a set writes; it refines the workspace brand voice. */
export type StyleGuide = {
  audience: string
  customPrompts?: CustomPrompt[]
  endings: string[]
  formatting: string
  memoryRules?: string[]
  openings: string[]
  platformGuidance: Record<string, string>
  prohibitedPhrases: string[]
  terminology: string[]
  tone: string
  voiceDna?: VoiceDNA | null
}

/** A set's Writing Assistant with its derived status. */
export type WritingAssistant = {
  configuredAt: string | null
  sampleCount: number
  status: 'not_configured' | 'in_progress' | 'configured' | 'disabled' | 'attention'
  styleGuide: StyleGuide
}

/** A weekly posting slot: a weekday (0 is Sunday) and HH:MM. */
export type QueueSlot = { time: string; weekday: number }

/** A publishing identity: one person's or brand's accounts and settings. */
export type SocialSet = {
  accounts: SocialAccount[]
  color: string
  createdAt: string
  defaultPlatforms: string[]
  engagementDefaults: Engagement
  id: string
  isOwner: boolean
  name: string
  naturalPostingTimes: boolean
  naturalPostingWindowMinutes: number
  needsAttention: boolean
  ownerUserId: string | null
  postingSlots: QueueSlot[]
  primaryPlatform: string | null
  publicBio?: string | null
  publicEmailCapture?: boolean
  publicIndexable?: boolean
  publicProfile: boolean
  publicSlug: string
  publicWebsiteUrl?: string | null
  timeZone: string
  updatedAt: string
  version: number
  visibility: 'WORKSPACE' | 'PRIVATE'
  weeklySlotCount: number
  writingAssistant: WritingAssistant
}

/** The sets a person sees, accounts in no set, and orphaned private sets. */
export type SocialSetList = {
  items: SocialSet[]
  orphaned: { accountCount: number; id: string; name: string }[]
  unassigned: SocialAccount[]
}

/** Creates a set. */
export type SocialSetInput = {
  color?: string
  name: string
  timeZone?: string
  visibility?: SocialSet['visibility']
}

/** Changes the fields set, based on `baseVersion`. */
export type SocialSetUpdate = {
  baseVersion: number
  color?: string
  defaultPlatforms?: string[]
  engagementDefaults?: Engagement
  name?: string
  naturalPostingTimes?: boolean
  naturalPostingWindowMinutes?: number
  postingSlots?: QueueSlot[]
  /** An empty string clears it. */
  primaryPlatform?: string
  publicBio?: string
  publicEmailCapture?: boolean
  publicIndexable?: boolean
  publicProfile?: boolean
  publicWebsiteUrl?: string
  timeZone?: string
}

/** What removing an account or deleting a set did. */
export type SocialSetRemoval = { cancelledPostIds: string[]; draftsArchived: number }

/** A set of another workspace that can be copied here. */
export type CopyableSocialSet = {
  id: string
  name: string
  workspaceId: string
  workspaceName: string
}

/** One writing sample. */
export type WritingSample = {
  createdAt: string
  createdByUserId: string | null
  id: string
  source: 'manual' | 'draft'
  sourceDraftId: string | null
  text: string
}

/** What AI help writes with for one draft on one channel. */
export type WritingContext = {
  audience: string
  /** From the brand profile; a social set does not change it. */
  ctaConventions?: string
  endings: string[]
  formatting: string
  memoryRules?: string[]
  openings: string[]
  platformGuidance: string
  /** From the brand profile. */
  preferredStyles?: string[]
  /** From the brand profile. */
  productDescription?: string
  prohibitedPhrases: string[]
  samples: string[]
  /** From the brand profile: network to handle. */
  socialHandles?: Record<string, string>
  socialSetName: string
  source: 'brand' | 'social_set'
  /** From the brand profile. */
  tagline?: string
  terminology: string[]
  tone: string
  voiceDna?: VoiceDNA | null
}

/** One published post item shown on a public profile hub. */
export type PublicPostItem = {
  caption: string
  platform: string
  publishedAt: string
  url?: string | null
}

/** A set's public profile: nothing but public identity and already-published showcase. */
export type PublicProfile = {
  accounts: {
    avatarUrl: string | null
    displayName: string | null
    handle: string | null
    platform: string
  }[]
  bio?: string | null
  color: string
  emailCapture?: boolean
  indexable?: boolean
  name: string
  recentPosts?: PublicPostItem[]
  websiteUrl?: string | null
}

/** An outbound webhook, without its secret. */
export type Webhook = {
  createdAt: string
  enabled: boolean
  events: string[]
  id: string
  lastFailureAt: string | null
  lastSuccessAt: string | null
  name: string
  previousSecretExpiresAt: string | null
  updatedAt: string
  url: string
}

/** A webhook just made or rotated, with its secret, returned this once. */
export type WebhookWithSecret = { secret: string; webhook: Webhook }

/** One event owed to a webhook, and its attempts. */
export type WebhookDelivery = {
  attempts: number
  createdAt: string
  errorClass: string | null
  eventId: string
  eventType: string
  history: {
    attemptNumber: number
    durationMs: number
    errorClass: string | null
    outcome: 'SUCCEEDED' | 'FAILED'
    responseStatus: number | null
    startedAt: string
  }[]
  id: string
  lastAttemptAt: string | null
  manual: boolean
  nextAttemptAt: string | null
  responseStatus: number | null
  status: 'PENDING' | 'SENDING' | 'SUCCEEDED' | 'DEAD'
}
