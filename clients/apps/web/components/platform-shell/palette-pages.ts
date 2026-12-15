import {
  partitionSettingsNav,
  type SettingId,
  settingsHref,
} from '@/components/workspace/settings-sections'
import {
  activeLink,
  AREA_LINKS,
  AUTOMATE_COMMANDS,
  automateLinks,
  campaignLinks,
  CREATE_TOOLS,
  createLinks,
  IN_APP_TOOLS,
  PLATFORM_DESTINATIONS,
  type PlatformArea,
  publishLinks,
} from '@/lib/platform/navigation'

/** One page or tool Search opens, named with the section it is in ("Deliveries · Campaigns"). */
export type PalettePage = {
  href: string
  /** Distinguishes creation tools and commands from navigation pages in result badges. */
  kind?: 'command' | 'page' | 'tool'
  label: string
  /** The section's name; empty for a section that is one page, such as Home. */
  section: string
  /** What a search matches: the page's name, synonyms, and settings keywords. */
  terms: string
}

const TWEET_IMAGE_TOOL = {
  href: '/create/tweet',
  label: 'Tweet image',
  synonyms: 'tweet x post social quote card screenshot',
} as const

const CREATE_TOOL_SYNONYMS: Record<string, string> = {
  '/editor?start=new': 'screenshot editor mockup frame annotate design',
  '/canvas/new': 'canvas artboard board multi-frame layout',
  '/create/video': 'video studio clip recording captions motion reel mp4',
  '/library?type=story': 'story set creative set carousel slides social series',
  '/create/store': 'app store google play ios android play store screenshots',
  '/create/code': 'code studio snippet syntax highlight terminal carbon',
}

const IN_APP_TOOL_SYNONYMS: Record<(typeof IN_APP_TOOLS)[number]['slug'], string> = {
  'compress-image': 'compress image optimize shrink filesize smaller png jpg webp',
  'convert-image': 'convert image format png jpg jpeg webp avif',
  'resize-image': 'resize image dimensions pixels scale width height',
  'crop-image': 'crop image trim aspect ratio square cut',
  'rotate-image': 'rotate flip mirror turn 90 degrees',
  'remove-background': 'remove background bg cutout transparent erase matte',
  'compress-video': 'compress video shrink mp4 mb size reduce',
}

const AREA_LINK_SYNONYMS: Record<string, string> = {
  '/create/store': 'app store google play ios android play store screenshots',
  '/create/voice': 'voice notes audio recording transcript dictation memo',
  '/library?type=canvas': 'canvas boards artboards',
  '/library?type=code': 'code images snippets',
  '/library?type=store': 'app store google play screenshots',
  '/library?type=story': 'story sets creative sets carousel',
  '/library?view=assets&type=video': 'videos clips recordings media',
  '/library?view=brand': 'brand colors brand kit palette fonts logos typography',
  '/publish': 'posts drafts write compose',
  '/publish/calendar': 'schedule calendar queue posting plan slots',
}

const SETTING_SYNONYMS: Partial<Record<SettingId, string>> = {
  billing: 'plan subscription payment card invoice upgrade',
  brand: 'brand colors brand kit palette fonts logos typography voice',
  channels: 'connect account connect x twitter linkedin bluesky mastodon threads social accounts',
  'queue-schedule': 'schedule posting slots queue calendar time',
  'social-sets': 'publishing profiles brands accounts',
}

function joinTerms(...parts: (string | undefined)[]): string {
  return parts
    .map((part) => part?.trim())
    .filter((part): part is string => Boolean(part))
    .join(' ')
}

function mergePage(existing: PalettePage, incoming: PalettePage): PalettePage {
  return {
    ...existing,
    kind:
      existing.kind === 'tool' || incoming.kind === 'tool'
        ? 'tool'
        : (existing.kind ?? incoming.kind),
    terms: joinTerms(existing.terms, incoming.terms),
  }
}

/**
 * Every page, studio, creation tool, and eligible settings section this workspace
 * sees, derived directly from the canonical navigation and settings registries.
 */
export function palettePages({
  campaignsEnabled,
  canManage = true,
  canManageBilling = canManage,
  draftsEnabled,
  founderHubConnected = false,
  paidPlan = true,
  sectionLabel,
  voiceNotes = false,
}: {
  campaignsEnabled: boolean
  /** Owners and admins also get Automate's setup pages, actions, and admin settings. */
  canManage?: boolean
  /** Billing managers see Billing in Settings search; defaults to `canManage`. */
  canManageBilling?: boolean
  draftsEnabled: boolean
  /** Founder Hub settings stay hidden until Founder Hub is connected. */
  founderHubConnected?: boolean
  /** Paid workspaces see paid-only settings sections. */
  paidPlan?: boolean
  sectionLabel: (key: PlatformArea) => string
  /** Workspace voice notes toggle; adds Voice notes under Create when enabled. */
  voiceNotes?: boolean
}): PalettePage[] {
  const createSection = sectionLabel('create')
  const areas: PalettePage[] = PLATFORM_DESTINATIONS.filter(
    (item) => item.key !== 'settings' && (campaignsEnabled || item.key !== 'campaigns')
  ).flatMap(({ href, key }) => {
    const links =
      key === 'create'
        ? createLinks(voiceNotes)
        : key === 'publish'
          ? draftsEnabled
            ? publishLinks()
            : [{ href: '/publish/link-checks', label: 'Link checks' }]
          : key === 'campaigns'
            ? campaignLinks(draftsEnabled)
            : key === 'automate'
              ? automateLinks(canManage)
              : AREA_LINKS[key]
    return links
      ? links.map((link) => ({
          href: link.href,
          kind: 'page' as const,
          label: link.label,
          section: sectionLabel(key),
          terms: joinTerms(link.label, AREA_LINK_SYNONYMS[link.href]),
        }))
      : [
          {
            href,
            kind: 'page' as const,
            label: sectionLabel(key),
            section: '',
            terms: sectionLabel(key),
          },
        ]
  })

  const createTools: PalettePage[] = [
    ...CREATE_TOOLS.map((tool) => ({
      href: tool.create,
      kind: 'tool' as const,
      label: tool.label,
      section: createSection,
      terms: joinTerms(tool.label, CREATE_TOOL_SYNONYMS[tool.create]),
    })),
    {
      href: TWEET_IMAGE_TOOL.href,
      kind: 'tool' as const,
      label: TWEET_IMAGE_TOOL.label,
      section: createSection,
      terms: joinTerms(TWEET_IMAGE_TOOL.label, TWEET_IMAGE_TOOL.synonyms),
    },
    ...IN_APP_TOOLS.map((tool) => ({
      href: `/create/tools/${tool.slug}`,
      kind: 'tool' as const,
      label: tool.title,
      section: createSection,
      terms: joinTerms(
        tool.label,
        tool.title,
        tool.slug.replace(/-/g, ' '),
        IN_APP_TOOL_SYNONYMS[tool.slug]
      ),
    })),
  ]

  const settingsPartition = partitionSettingsNav({
    canManageBilling,
    canManageWorkspace: canManage,
    draftsEnabled,
    founderHubConnected,
    paidPlan,
  })
  const eligibleSettings = [
    ...settingsPartition.primaryGroups.flatMap((group) => group.items),
    ...settingsPartition.secondaryGroups.flatMap((group) => group.items),
  ]
  const settings: PalettePage[] = eligibleSettings.map((section) => ({
    href: settingsHref(section),
    kind: 'page' as const,
    label: section.title,
    section: sectionLabel('settings'),
    terms: joinTerms(section.title, section.keywords, SETTING_SYNONYMS[section.id]),
  }))

  const commands: PalettePage[] = canManage
    ? AUTOMATE_COMMANDS.map((command) => ({
        ...command,
        kind: 'command' as const,
        section: sectionLabel('automate'),
      }))
    : []

  const merged: PalettePage[] = []
  const bySectionHref = new Map<string, number>()
  for (const page of [...areas, ...createTools, ...settings]) {
    const key = `${page.section}:${page.href}`
    const existingIndex = bySectionHref.get(key)
    if (existingIndex === undefined) {
      bySectionHref.set(key, merged.length)
      merged.push(page)
    } else {
      merged[existingIndex] = mergePage(merged[existingIndex]!, page)
    }
  }
  return [...merged, ...commands]
}

function splitSearchWords(value: string): string[] {
  return value
    .toLowerCase()
    .split(/[\s·/,-]+/)
    .filter(Boolean)
}

function scorePage(page: PalettePage, search: string, tokens: string[]): number {
  const label = page.label.toLowerCase()
  const terms = page.terms.toLowerCase()
  if (!tokens.every((token) => terms.includes(token))) return -1
  if (label.startsWith(search)) return 0
  if (splitSearchWords(label).some((word) => word.startsWith(search))) return 1
  if (splitSearchWords(terms).some((word) => word.startsWith(search))) return 2
  if (label.includes(search)) return 3
  return 4
}

/** The pages and tools a search names, ranked so prefix and task-synonym matches surface first. */
export function searchPages(pages: readonly PalettePage[], query: string): PalettePage[] {
  const search = query.trim().toLowerCase()
  if (!search) return []
  const tokens = search.split(/\s+/).filter(Boolean)
  const scored: { index: number; page: PalettePage; score: number }[] = []
  for (let index = 0; index < pages.length; index += 1) {
    const page = pages[index]!
    const score = scorePage(page, search, tokens)
    if (score >= 0) scored.push({ index, page, score })
  }
  scored.sort((a, b) => (a.score !== b.score ? a.score - b.score : a.index - b.index))
  return scored.map((entry) => entry.page)
}

/** The known pages among visited addresses (without their locale), newest first, once each. */
export function visitedPages(
  pages: readonly PalettePage[],
  visits: readonly string[]
): PalettePage[] {
  const found = visits.flatMap((visit) => {
    const [path = '', query = ''] = visit.split('?')
    const page = activeLink(pages, path, new URLSearchParams(query))
    return page ? [page] : []
  })
  return found.filter((page, index) => found.findIndex((item) => item.href === page.href) === index)
}
