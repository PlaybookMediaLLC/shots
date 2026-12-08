/**
 * Settings sections, each its own route under /settings; shared by the
 * settings sidebar, the page and its content map (RFC 024). Sections are
 * grouped by who owns what they change: the person, the workspace, or a
 * publishing identity (a profile).
 *
 * To add a section, add it here. TypeScript then asks for its icon in
 * `SettingsNav.tsx` and its content in `WorkspaceSettingDetail.tsx`.
 */

import { z } from 'zod'

/** Who a section's settings belong to. */
export const settingGroupSchema = z.enum([
  'personal',
  'workspace',
  'ai',
  'brand',
  'publishing',
  'integrations',
  'advanced',
])

/** One of {@link settingGroupSchema}'s values. */
export type SettingGroup = z.infer<typeof settingGroupSchema>

type SettingSectionDefinition = {
  description: string
  group: SettingGroup
  id: string
  /** Extra search terms the settings search matches but the page does not show. */
  keywords?: string
  /** URL segment under /settings; General lives at /settings itself. */
  slug: string
  title: string
}

/** Group headings, in display order. */
export const SETTING_GROUPS: { id: SettingGroup; title: string }[] = [
  { id: 'personal', title: 'My account' },
  { id: 'workspace', title: 'Workspace & team' },
  { id: 'ai', title: 'AI & Agents' },
  { id: 'brand', title: 'Brand resources & content' },
  { id: 'publishing', title: 'Publishing' },
  { id: 'integrations', title: 'Integrations' },
  { id: 'advanced', title: 'Advanced' },
]

/** Every section, in the order the navigation lists them within their group. */
const SECTIONS = [
  {
    description: 'Founder Hub preferences, connected computers, and meeting settings.',
    group: 'personal',
    id: 'founder-hub',
    slug: 'founder-hub',
    title: 'Founder Hub',
    keywords: 'desktop meetings transcription intelligence dictionary automations',
  },
  {
    description: 'Your name, sign-in email, sessions, privacy, and account deletion.',
    group: 'personal',
    id: 'profile',
    keywords: 'privacy policy terms of service delete account sign out sessions',
    slug: 'account',
    title: 'Account',
  },
  {
    description: 'Email preferences, activity alerts, delivery channels, and Slack notifications.',
    group: 'personal',
    id: 'notifications',
    keywords: 'automation emails post failure alerts post summary emails digest',
    slug: 'notifications',
    title: 'Notifications',
  },
  {
    description: 'Theme, navigation, calendar, time format, and editor direction.',
    group: 'personal',
    id: 'appearance',
    keywords: '24-hour clock 12-hour dark mode light mode week start',
    slug: 'appearance',
    title: 'Appearance',
  },
  {
    description: 'Two-factor authentication and sign out all devices.',
    group: 'personal',
    id: 'security',
    keywords: 'sign out all devices revoke sessions oauth 2fa authenticator',
    slug: 'security',
    title: 'Security',
  },
  {
    description: 'Use Shots as an app on your computer or phone.',
    group: 'personal',
    id: 'install',
    slug: 'install',
    title: 'Install',
  },
  {
    description: 'Workspace name, slug, logo, time zone, release preferences, and defaults.',
    group: 'workspace',
    id: 'general',
    keywords: 'timezone',
    slug: '',
    title: 'General',
  },
  {
    description: 'Manage your subscription, payment methods, and billing information.',
    group: 'workspace',
    id: 'billing',
    slug: 'billing',
    title: 'Billing',
  },
  {
    description: 'Invite, manage, and remove workspace members.',
    group: 'workspace',
    id: 'members',
    slug: 'members',
    title: 'Members',
  },
  {
    description: 'Workspace roles and least-privilege permissions.',
    group: 'workspace',
    id: 'roles',
    slug: 'roles',
    title: 'Roles',
  },
  {
    description:
      'Voice notes from the Shots app, audio upload, drafts from notes, and voice commands.',
    group: 'workspace',
    id: 'voice',
    keywords: 'microphone recording transcript dictation',
    slug: 'voice-notes',
    title: 'Voice notes',
  },
  {
    description: 'Start a separate workspace for a team, project, or client.',
    group: 'workspace',
    id: 'new-team',
    slug: 'new-team',
    title: 'Create workspace',
  },
  {
    description: 'Default AI models per surface, reasoning effort, and monthly AI credit usage.',
    group: 'ai',
    id: 'ai-models',
    keywords: 'model effort credits quota haiku sonnet opus claude tier usage',
    slug: 'ai-models',
    title: 'Models & usage',
  },
  {
    description:
      'Standing workspace rules followed by Shots AI across Ask AI and in-editor copilots.',
    group: 'ai',
    id: 'ai-instructions',
    keywords: 'prompt rules custom instructions guidelines memory system',
    slug: 'ai-instructions',
    title: 'Instructions',
  },
  {
    description:
      'Agents connect with OAuth and show up under connected agents. API keys are for the REST API, CLI, and clients without OAuth.',
    group: 'ai',
    id: 'agents',
    keywords:
      'mcp oauth api key claude chatgpt cursor codex opencode grok openclaw hermes gemini muse cli plugin skill',
    slug: 'ai-agents',
    title: 'Agents & API keys',
  },
  {
    description: 'Brand voice for AI copy, plus colors and typography for visuals.',
    group: 'brand',
    id: 'brand',
    slug: 'brand-kit',
    title: 'Brand voice & visual kits',
  },
  {
    description: 'What your product is, who it is for, and what campaigns can claim.',
    group: 'brand',
    id: 'product',
    slug: 'product',
    title: 'Product',
  },
  {
    description: 'The product pages campaigns screenshot, and how fresh each capture is.',
    group: 'brand',
    id: 'surfaces',
    slug: 'product-pages',
    title: 'Product pages',
  },
  {
    description: 'Weekly posting slots, time zone, and randomized posting time windows.',
    group: 'publishing',
    id: 'queue-schedule',
    keywords: 'queue schedule slots randomize posting time natural timing jitter',
    slug: 'queue-schedule',
    title: 'Queue schedule',
  },
  {
    description: 'Platform preferences, video processing, 24-hour clock, and weekly posting goal.',
    group: 'publishing',
    id: 'publishing-preferences',
    keywords: 'filename caption 24-hour video processing transcode weekly posting goal target',
    slug: 'publishing-preferences',
    title: 'Preferences',
  },
  {
    description: 'Every design published at a link: copy, restrict, or revoke.',
    group: 'publishing',
    id: 'sharing',
    slug: 'shared-links',
    title: 'Shared links',
  },
  {
    description:
      'The people and companies you post as: their accounts, schedules, defaults, and voice.',
    group: 'publishing',
    id: 'social-sets',
    keywords: 'queue schedule randomize posting time',
    slug: 'publishing-brands',
    title: 'Profiles',
  },
  {
    description:
      'Manage the social accounts this workspace posts from, and the profile each belongs to.',
    group: 'publishing',
    id: 'channels',
    slug: 'channels',
    title: 'Channels',
  },
  {
    description: 'Every agent and app Shots connects to, what each needs, and how to set it up.',
    group: 'integrations',
    id: 'integrations',
    slug: 'integrations',
    title: 'Integrations',
  },
  {
    description: 'Single sign-on and SCIM provisioning controls.',
    group: 'advanced',
    id: 'sso',
    slug: 'sso',
    title: 'SSO',
  },
  {
    description: 'Restrict what groups of members may do, beyond their roles.',
    group: 'advanced',
    id: 'permission-groups',
    keywords: 'access control restrict deny',
    slug: 'permission-groups',
    title: 'Permission groups',
  },
  {
    description: 'Your name, logo and colors in the signed-in app.',
    group: 'advanced',
    id: 'whitelabel',
    keywords: 'branding logo favicon theme colors',
    slug: 'white-label',
    title: 'White label',
  },
  {
    description: 'Searchable events, retention, and SIEM log drains.',
    group: 'advanced',
    id: 'audit',
    slug: 'audit-log',
    title: 'Audit log',
  },
  {
    description: 'API keys, outbound webhooks, development mode, and debug logs.',
    group: 'advanced',
    id: 'api',
    slug: 'developers',
    title: 'Developer API',
  },
  {
    description: 'Try features before they ship to everyone.',
    group: 'advanced',
    id: 'experimental',
    slug: 'experimental',
    title: 'Experimental',
  },
] as const satisfies readonly SettingSectionDefinition[]

/** A section's stable id, from {@link SETTINGS_SECTIONS}. */
export type SettingId = (typeof SECTIONS)[number]['id']

export type SettingSection = SettingSectionDefinition & { id: SettingId }

export const SETTINGS_SECTIONS: readonly SettingSection[] = SECTIONS

/** The pages of one brand's settings, in display order. */
export const SOCIAL_SET_PAGES = [
  { slug: 'general', title: 'General' },
  { slug: 'scheduling', title: 'Scheduling' },
  { slug: 'new-draft', title: 'New draft' },
  { slug: 'public-profile', title: 'Public profile' },
  { slug: 'writing-assistant', title: 'Writing Assistant' },
] as const

/** One of {@link SOCIAL_SET_PAGES}' slugs. */
export type SocialSetPage = (typeof SOCIAL_SET_PAGES)[number]['slug']

export function settingsHref(section: SettingSection): string {
  return section.slug ? `/settings/${section.slug}` : '/settings'
}

/** The address of one brand's settings page. */
export function socialSetHref(id: string, page: SocialSetPage = 'general'): string {
  return `/settings/publishing-brands/${encodeURIComponent(id)}${page === 'general' ? '' : `/${page}`}`
}

export function findSettingsSection(slug: string | undefined): SettingSection | undefined {
  return SETTINGS_SECTIONS.find((section) => section.slug === (slug ?? ''))
}

/**
 * The section a pathname shows, from its first segment under /settings, so a
 * brand's own pages light Profiles. Pass the pathname without a locale.
 */
export function settingsSectionAt(pathname: string): SettingSection | undefined {
  const [area, slug] = pathname.split('/').filter(Boolean)
  return area === 'settings' ? findSettingsSection(slug) : undefined
}

/** A brand settings page by its slug; General when omitted. */
export function findSocialSetPage(slug: string | undefined): SocialSetPage | undefined {
  return SOCIAL_SET_PAGES.find((page) => page.slug === (slug ?? 'general'))?.slug
}

export interface SettingsNavGroup {
  id: string
  items: SettingSection[]
  title: string
}

export interface SettingsNavPartition {
  expandSecondaryByDefault: boolean
  primaryCount: number
  primaryGroups: SettingsNavGroup[]
  searching: boolean
  searchMatches: SettingSection[]
  secondaryCount: number
  secondaryGroups: SettingsNavGroup[]
}

const SECTION_BY_ID = new Map<SettingId, SettingSection>(
  SETTINGS_SECTIONS.map((section) => [section.id, section])
)

const ADMIN_ONLY_SECONDARY_IDS = new Set<SettingId>([
  'roles',
  'sso',
  'permission-groups',
  'whitelabel',
  'audit',
  'api',
])

const PAID_ONLY_IDS = new Set<SettingId>([
  'ai-models',
  'ai-instructions',
  'product',
  'surfaces',
  'sharing',
  'voice',
])

const DRAFTS_ONLY_IDS = new Set<SettingId>([
  'social-sets',
  'queue-schedule',
  'publishing-preferences',
])

const PRIMARY_GROUP_SPEC: readonly { id: string; itemIds: readonly SettingId[]; title: string }[] =
  [
    {
      id: 'personal',
      itemIds: ['profile', 'appearance', 'notifications', 'security'],
      title: 'My account',
    },
    {
      id: 'workspace',
      itemIds: ['general', 'billing', 'members'],
      title: 'Workspace',
    },
    {
      id: 'brand-publishing',
      itemIds: ['brand', 'channels', 'social-sets'],
      title: 'Brand & publishing',
    },
    {
      id: 'ai-integrations',
      itemIds: ['ai-models', 'integrations'],
      title: 'AI & integrations',
    },
  ]

const SECONDARY_GROUP_SPEC: readonly {
  id: string
  itemIds: readonly SettingId[]
  title: string
}[] = [
  {
    id: 'more-workspace',
    itemIds: ['roles', 'product', 'surfaces', 'voice'],
    title: 'Team & brand',
  },
  {
    id: 'more-publishing',
    itemIds: ['queue-schedule', 'publishing-preferences', 'sharing', 'ai-instructions', 'agents'],
    title: 'Publishing & AI',
  },
  {
    id: 'more-enterprise',
    itemIds: [
      'sso',
      'permission-groups',
      'whitelabel',
      'audit',
      'api',
      'experimental',
      'install',
      'founder-hub',
    ],
    title: 'Enterprise & advanced',
  },
]

const GROUP_TITLE_BY_ID = new Map<SettingId, string>([
  ...PRIMARY_GROUP_SPEC.flatMap((group) => group.itemIds.map((id) => [id, group.title] as const)),
  ...SECONDARY_GROUP_SPEC.flatMap((group) => group.itemIds.map((id) => [id, group.title] as const)),
])

/** The sidebar group title for a settings section, reused in page eyebrows and search hints. */
export function settingsGroupTitle(id: SettingId): string {
  const fromNav = GROUP_TITLE_BY_ID.get(id)
  if (fromNav) return fromNav
  const section = SECTION_BY_ID.get(id)
  if (!section) return 'Settings'
  return SETTING_GROUPS.find((group) => group.id === section.group)?.title ?? 'Settings'
}

function isSectionEligible(
  id: SettingId,
  options: {
    canManageBilling: boolean
    canManageWorkspace: boolean
    currentId?: SettingId
    draftsEnabled: boolean
    founderHubConnected: boolean
    paidPlan: boolean
  }
): boolean {
  if (id === 'new-team') return false
  if (id === options.currentId) return true
  if (id === 'founder-hub') return options.founderHubConnected
  if (id === 'billing') return options.canManageBilling || options.canManageWorkspace
  if (ADMIN_ONLY_SECONDARY_IDS.has(id) && !options.canManageWorkspace) return false
  if (PAID_ONLY_IDS.has(id) && !options.paidPlan) return false
  if (DRAFTS_ONLY_IDS.has(id) && !options.draftsEnabled) return false
  return true
}

function matchesSettingSearch(section: SettingSection, needle: string): boolean {
  return `${section.title} ${section.description} ${section.keywords ?? ''}`
    .toLowerCase()
    .includes(needle)
}

/**
 * Partitions Settings navigation into <=12 role- and plan-aware primary essentials
 * plus a collapsed "More & Enterprise" disclosure. Keeps every /settings/* route
 * searchable and auto-expands the disclosure whenever the active route sits inside it.
 */
export function partitionSettingsNav({
  canManageBilling = false,
  canManageWorkspace = false,
  currentId,
  draftsEnabled = true,
  founderHubConnected = false,
  paidPlan = true,
  search = '',
}: {
  canManageBilling?: boolean
  canManageWorkspace?: boolean
  currentId?: SettingId
  draftsEnabled?: boolean
  founderHubConnected?: boolean
  paidPlan?: boolean
  search?: string
}): SettingsNavPartition {
  const eligibility = {
    canManageBilling,
    canManageWorkspace,
    currentId,
    draftsEnabled,
    founderHubConnected,
    paidPlan,
  }
  const needle = search.trim().toLowerCase()
  const searching = needle.length > 0

  const primaryIds = new Set<SettingId>()
  const primaryGroups: SettingsNavGroup[] = []
  for (const spec of PRIMARY_GROUP_SPEC) {
    const items: SettingSection[] = []
    for (const id of spec.itemIds) {
      if (!isSectionEligible(id, eligibility)) continue
      const section = SECTION_BY_ID.get(id)
      if (!section) continue
      items.push(section)
      primaryIds.add(id)
    }
    if (items.length > 0) {
      primaryGroups.push({ id: spec.id, items, title: spec.title })
    }
  }

  const secondaryIds = new Set<SettingId>()
  const secondaryGroups: SettingsNavGroup[] = []
  for (const spec of SECONDARY_GROUP_SPEC) {
    const items: SettingSection[] = []
    for (const id of spec.itemIds) {
      if (primaryIds.has(id) || !isSectionEligible(id, eligibility)) continue
      const section = SECTION_BY_ID.get(id)
      if (!section) continue
      items.push(section)
      secondaryIds.add(id)
    }
    if (items.length > 0) {
      secondaryGroups.push({ id: spec.id, items, title: spec.title })
    }
  }

  // Guarantee any future section not listed in either spec stays reachable under More & Enterprise.
  const extras: SettingSection[] = []
  for (const section of SETTINGS_SECTIONS) {
    if (
      section.id === 'new-team' ||
      primaryIds.has(section.id) ||
      secondaryIds.has(section.id) ||
      !isSectionEligible(section.id, eligibility)
    ) {
      continue
    }
    extras.push(section)
    secondaryIds.add(section.id)
  }
  if (extras.length > 0) {
    secondaryGroups.push({ id: 'more-other', items: extras, title: 'Other' })
  }

  const searchMatches = searching
    ? SETTINGS_SECTIONS.filter((section) => {
        if (section.id === 'new-team') return false
        if (section.id === 'founder-hub') return matchesSettingSearch(section, needle)
        return isSectionEligible(section.id, eligibility) && matchesSettingSearch(section, needle)
      })
    : []

  const primaryCount = primaryGroups.reduce((sum, group) => sum + group.items.length, 0)
  const secondaryCount = secondaryGroups.reduce((sum, group) => sum + group.items.length, 0)
  const expandSecondaryByDefault = Boolean(currentId && secondaryIds.has(currentId))

  return {
    expandSecondaryByDefault,
    primaryCount,
    primaryGroups,
    searching,
    searchMatches,
    secondaryCount,
    secondaryGroups,
  }
}
