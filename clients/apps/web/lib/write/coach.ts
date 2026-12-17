import type { DraftChannel } from '@/lib/write/document'

/** Severity of one pre-flight coaching signal. */
export type CoachSeverity = 'warn' | 'tip' | 'good'

/** One deterministic pre-flight coaching finding shown in the Write composer. */
export type CoachFinding = {
  id: string
  label: string
  detail: string
  severity: CoachSeverity
  /** Optional quick action the composer can run when clicked. */
  action?: 'move-link-to-reply' | 'add-visual' | 'open-hooks'
}

/** Result of evaluating a draft's pre-flight audience & anti-slop signals. */
export type CoachReport = {
  score: number
  findings: CoachFinding[]
  slopMatches: string[]
}

/** Common LLM clichés that trigger immediate developer skepticism on X & LinkedIn. */
export const AI_SLOP_PHRASES = [
  'delve',
  'delving',
  'tapestry',
  'game-changer',
  'game changer',
  "in today's fast-paced world",
  'in the ever-evolving',
  'fast-paced digital landscape',
  'unlock your potential',
  'revolutionize',
  'supercharge your',
  'elevate your',
  'synergy',
  'leverage the power of',
  'embark on a journey',
  'testament to',
  'excited to announce',
  'thrilled to share',
  'humbled and honored',
  'dive deep into',
  'at the end of the day',
] as const

const URL_RE = /https?:\/\/[^\s)]+/gi
const HASHTAG_RE = /(?:^|\s)#[A-Za-z0-9_]+/g

/** Input for evaluating a draft in the pre-flight Audience & Anti-Slop Coach. */
export type CoachInput = {
  channel: DraftChannel
  firstPostText: string
  allPostsText?: string[]
  hasMedia?: boolean
  hasPoll?: boolean
  hasAutoPlug?: boolean
  prohibitedPhrases?: readonly string[]
}

/**
 * Pure, zero-LLM deterministic pre-flight coach (Phase 1.5).
 * Checks for AI cliché slop, brand prohibited phrases, X inline-link penalty,
 * LinkedIn hashtag/question/visual heuristics, and opening-line hook clarity.
 */
export function analyzeDraftCoach(input: CoachInput): CoachReport {
  const first = input.firstPostText.trim()
  const fullText = (input.allPostsText?.length ? input.allPostsText : [first]).join('\n')
  const lower = fullText.toLowerCase()
  const findings: CoachFinding[] = []
  let score = 100

  if (!first) {
    return { findings: [], score: 100, slopMatches: [] }
  }

  // 1. AI-slop cliché detector
  const slopMatches = AI_SLOP_PHRASES.filter((phrase) => lower.includes(phrase))
  if (slopMatches.length > 0) {
    score -= Math.min(35, slopMatches.length * 14)
    findings.push({
      id: 'ai-slop',
      severity: 'warn',
      label: `AI cliché detected (${slopMatches.slice(0, 3).join(', ')})`,
      detail:
        'Technical audiences tune out generic AI phrasing. Replace with plain, concrete engineering language.',
    })
  }

  // 2. Workspace / SocialSet prohibited terms
  const customBlocked = (input.prohibitedPhrases ?? [])
    .map((p) => p.trim())
    .filter((p) => p.length > 1 && lower.includes(p.toLowerCase()))
  if (customBlocked.length > 0) {
    score -= Math.min(30, customBlocked.length * 15)
    findings.push({
      id: 'prohibited-terms',
      severity: 'warn',
      label: `Blocked voice term: ${customBlocked.slice(0, 3).join(', ')}`,
      detail: 'Matches your Brand Profile or Social Set prohibited-terms list.',
    })
  }

  // 3. Optional X link placement when no automatic reply is set
  const firstLinks = first.match(URL_RE) ?? []
  if (input.channel === 'x' && firstLinks.length > 0 && !input.hasAutoPlug) {
    score -= 12
    findings.push({
      id: 'x-inline-link',
      severity: 'tip',
      label: 'Optional edit for links in the first X post',
      detail:
        'Move the links to an automatic X reply. The reply appears only if the post reaches the trigger set in X options. This advice is optional and does not guarantee more reach.',
      action: 'move-link-to-reply',
    })
  }

  // 4. LinkedIn empirical reach heuristics
  if (input.channel === 'linkedin') {
    const hashtags = fullText.match(HASHTAG_RE) ?? []
    if (hashtags.length >= 3) {
      score -= 10
      findings.push({
        id: 'linkedin-hashtags',
        severity: 'tip',
        label: `${hashtags.length} hashtags on LinkedIn`,
        detail: 'Posts with 3+ hashtags frequently underperform; keep 0–2 specific tags at most.',
      })
    }
    if (input.hasPoll) {
      score -= 8
      findings.push({
        id: 'linkedin-poll',
        severity: 'tip',
        label: 'LinkedIn polls average lower reach',
        detail: 'A concrete takeaway with a screenshot or PDF carousel usually outperforms polls.',
      })
    }
    const lastLine = first.split('\n').map((l) => l.trim()).filter(Boolean).at(-1) ?? ''
    if (
      lastLine.endsWith('?') &&
      /(?:what do you think|thoughts|agree|disagree|let me know)/i.test(lastLine)
    ) {
      score -= 8
      findings.push({
        id: 'linkedin-bait-question',
        severity: 'tip',
        label: 'Generic engagement-bait closing question',
        detail:
          'Swap "What do you think?" for a specific technical question or end cleanly on the takeaway.',
      })
    }
    if (!input.hasMedia && first.length > 160) {
      score -= 6
      findings.push({
        id: 'linkedin-visual',
        severity: 'tip',
        label: 'Text-only LinkedIn post',
        detail: 'Adding a product screenshot, code snippet, or PDF carousel improves dwell time.',
        action: 'add-visual',
      })
    }
  }

  // 5. Opening hook length / above-the-fold scannability
  const firstLine = first.split('\n').map((l) => l.trim()).find(Boolean) ?? ''
  if (firstLine.length > 180) {
    score -= 8
    findings.push({
      id: 'long-opening',
      severity: 'tip',
      label: 'Dense opening paragraph (>180 chars)',
      detail: 'Break line 1 into a crisp hook so mobile readers see the point before "See more".',
      action: 'open-hooks',
    })
  }

  // 6. Positive proof signal (concrete numbers, metrics, code, or attached visual)
  const hasSpecifics = /\b\d+(?:\.\d+)?(?:%|ms|s|x|k|m|mb|kb|\+)?\b/i.test(first) || first.includes('`')
  if (hasSpecifics || input.hasMedia) {
    findings.push({
      id: 'proof-grounded',
      severity: 'good',
      label: input.hasMedia ? 'Visual proof attached' : 'Concrete specifics detected',
      detail: 'Grounded numbers, code, or visuals consistently outperform abstract opinions.',
    })
  }

  return {
    findings,
    score: Math.max(0, Math.min(100, score)),
    slopMatches: [...slopMatches],
  }
}
