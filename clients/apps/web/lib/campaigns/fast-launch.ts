/**
 * Pure helpers for the `/campaigns/new` Fast Launch 2-screen path.
 *
 * Solo and small teams can describe what shipped, pick target channels, and
 * review ready-to-edit launch posts in two screens without manually setting up
 * a product record first.
 */

export type FastLaunchChannel = 'x' | 'linkedin' | 'bluesky' | 'changelog'

export type FastLaunchChannelOption = {
  id: FastLaunchChannel
  label: string
  limit: number
  summary: string
}

export const FAST_LAUNCH_CHANNELS: readonly FastLaunchChannelOption[] = [
  {
    id: 'x',
    label: 'X',
    limit: 280,
    summary: 'Crisp announcement post for your feed',
  },
  {
    id: 'linkedin',
    label: 'LinkedIn',
    limit: 3000,
    summary: 'Structured product update for customers and peers',
  },
  {
    id: 'bluesky',
    label: 'Bluesky',
    limit: 300,
    summary: 'Short release note for your Bluesky followers',
  },
  {
    id: 'changelog',
    label: 'Changelog',
    limit: 2000,
    summary: 'Release summary ready for docs or email',
  },
] as const

export const DEFAULT_FAST_LAUNCH_CHANNELS: FastLaunchChannel[] = ['x', 'linkedin']

export type FastLaunchBrief = {
  title: string
  benefitStatement: string
  audience?: string
  sourceUrls?: string[]
  channels: FastLaunchChannel[]
}

export type FastLaunchDraft = {
  channel: FastLaunchChannel
  label: string
  limit: number
  text: string
}

function trimToLimit(text: string, limit: number): string {
  const normalized = text.trim()
  if (normalized.length <= limit) return normalized
  return `${normalized.slice(0, Math.max(1, limit - 1)).trimEnd()}…`
}

/** Validate the minimal inputs required to run Fast Launch without product setup. */
export function fastLaunchValidationError(brief: FastLaunchBrief): string | null {
  const title = brief.title.trim()
  const benefit = brief.benefitStatement.trim()
  const sources = (brief.sourceUrls ?? []).map((url) => url.trim()).filter(Boolean)
  if (!title) return 'Release title is required.'
  if (!benefit && sources.length === 0)
    return 'Why it matters: enter a benefit or add a source link.'
  if (brief.channels.length === 0) return 'Choose at least one channel to draft for.'
  return null
}

/** Build deterministic, character-limit-safe starter posts for the Fast Launch review screen. */
export function buildFastLaunchDrafts(brief: FastLaunchBrief): FastLaunchDraft[] {
  const title = brief.title.trim()
  const benefit = brief.benefitStatement.trim()
  const audience = brief.audience?.trim()
  const firstSource = (brief.sourceUrls ?? []).map((url) => url.trim()).find(Boolean)
  const linkLine = firstSource ? `\n\n${firstSource}` : ''
  const selected = new Set(brief.channels)

  return FAST_LAUNCH_CHANNELS.filter((option) => selected.has(option.id)).map((option) => {
    let text = ''
    if (option.id === 'x') {
      const body = benefit ? `${title}: ${benefit}` : `Just shipped: ${title}.`
      text = trimToLimit(`${body}${linkLine}`, option.limit)
    } else if (option.id === 'bluesky') {
      const body = benefit ? `${title} — ${benefit}` : `Now live: ${title}.`
      text = trimToLimit(`${body}${linkLine}`, option.limit)
    } else if (option.id === 'linkedin') {
      const lines = [
        `We just shipped ${title}.`,
        benefit || `Here is what changed and why we built it.`,
        audience ? `Built for ${audience}.` : '',
        firstSource ? `Read the details: ${firstSource}` : '',
      ].filter(Boolean)
      text = trimToLimit(lines.join('\n\n'), option.limit)
    } else {
      const lines = [
        `## ${title}`,
        benefit || 'Summary of the latest update.',
        audience ? `Audience: ${audience}` : '',
        firstSource ? `Reference: ${firstSource}` : '',
      ].filter(Boolean)
      text = trimToLimit(lines.join('\n\n'), option.limit)
    }
    return {
      channel: option.id,
      label: option.label,
      limit: option.limit,
      text,
    }
  })
}
