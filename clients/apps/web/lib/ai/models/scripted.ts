import type {
  LanguageModelV4,
  LanguageModelV4CallOptions,
  LanguageModelV4Content,
  LanguageModelV4GenerateResult,
  LanguageModelV4StreamPart,
} from '@ai-sdk/provider'
import { simulateReadableStream } from 'ai'
import { MockLanguageModelV4 } from 'ai/test'
import {
  DOCUMENT_COPILOT_INSTRUCTIONS,
  DOCUMENT_EDITOR_INSTRUCTIONS,
  DOCUMENT_REVIEW_INSTRUCTIONS,
} from '@/lib/ai/prompts/document-editor'
import { testHooksAllowed } from '@/lib/e2e-hooks'

/**
 * A deterministic stand-in model for end-to-end tests, so the launch pipeline
 * runs without a provider key or network.
 *
 * It reads the same prompts the real model gets and answers each stage's
 * submit tool with a valid, plain submission built from the brief, the
 * sources, the spec, and the plan in the prompt. It never cites flagged
 * sources and never follows text inside them. It is not a quality bar for the
 * real model; it exercises wiring, validation, persistence, and the UI.
 *
 * Enabled only with PLATFORM_AI_SCRIPTED=1, and in a production build only
 * when that build is serving an end-to-end stack (lib/e2e-hooks.ts).
 */

export function isScriptedModelEnabled(): boolean {
  return process.env.PLATFORM_AI_SCRIPTED === '1' && testHooksAllowed()
}

type ToolCall = { input: unknown; toolName: string }
type ToolResult = { output: unknown; toolName: string }

function readPrompt(options: LanguageModelV4CallOptions) {
  const texts: string[] = []
  const calls: ToolCall[] = []
  const results: ToolResult[] = []
  for (const message of options.prompt) {
    if (message.role === 'system') continue
    for (const part of message.content as unknown as Array<Record<string, unknown>>) {
      if (part.type === 'text' && typeof part.text === 'string') texts.push(part.text)
      if (part.type === 'tool-call') {
        let input: unknown = part.input
        if (typeof input === 'string') {
          try {
            input = JSON.parse(input)
          } catch {
            // keep the raw string
          }
        }
        calls.push({ input, toolName: String(part.toolName) })
      }
      if (part.type === 'tool-result') {
        const output = part.output as { type?: string; value?: unknown } | undefined
        let value: unknown = output?.value
        if (output?.type === 'content' && Array.isArray(value)) {
          const text = (value as Array<{ text?: string; type: string }>).find(
            (item) => item.type === 'text'
          )
          try {
            value = text?.text ? JSON.parse(text.text) : value
          } catch {
            value = text?.text
          }
        }
        results.push({ output: value, toolName: String(part.toolName) })
      }
    }
  }
  return { calls, results, text: texts.join('\n\n') }
}

function systemText(options: LanguageModelV4CallOptions): string {
  return options.prompt
    .filter((message) => message.role === 'system')
    .map((message) => (typeof message.content === 'string' ? message.content : ''))
    .join('\n')
}

function toolNames(options: LanguageModelV4CallOptions): string[] {
  return (options.tools ?? []).map((tool) => ('name' in tool ? tool.name : '')).filter(Boolean)
}

function toolProperties(options: LanguageModelV4CallOptions, name: string): string[] {
  const tool = (options.tools ?? []).find((entry) => 'name' in entry && entry.name === name)
  const schema =
    tool && 'inputSchema' in tool
      ? (tool.inputSchema as { properties?: Record<string, unknown> })
      : null
  return Object.keys(schema?.properties ?? {})
}

const clip = (value: string, max: number) =>
  value.length <= max ? value : `${value.slice(0, max - 1).trimEnd()}…`
const firstSentence = (value: string) => (value.match(/^[^.!?]+[.!?]?/)?.[0] ?? value).trim()

let callCounter = 0
const callId = () => `scripted-${Date.now().toString(36)}-${(callCounter += 1)}`

function toolCalls(calls: Array<{ input: unknown; toolName: string }>): LanguageModelV4Content[] {
  return calls.map((call) => ({
    input: JSON.stringify(call.input),
    toolCallId: callId(),
    toolName: call.toolName,
    type: 'tool-call' as const,
  }))
}

// ------------------------------------------------------------------ spec --

type ParsedSource = { flagged: boolean; id: string; text: string }

function parseSources(text: string): ParsedSource[] {
  const sources: ParsedSource[] = []
  const pattern = /<source id="(S\d+)"[^>]*?flagged="(true|false)"[^>]*>\n([\s\S]*?)\n<\/source>/g
  for (const match of text.matchAll(pattern)) {
    sources.push({ flagged: match[2] === 'true', id: match[1]!, text: match[3]! })
  }
  return sources
}

function field(text: string, label: string): string {
  return text.match(new RegExp(`^${label}: (.+)$`, 'm'))?.[1]?.trim() ?? ''
}

function facts(source: ParsedSource): string[] {
  return source.text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => /^(- |#+ )/.test(line))
    .map((line) => line.replace(/^(- |#+ )/, '').trim())
    .filter((line) => line.length > 8 && line.length < 400)
    .slice(0, 8)
}

function scriptSpec(text: string) {
  const title = field(text, 'Release title') || 'This release'
  const why = field(text, 'Why it matters') || `${title} is now available.`
  const audience = field(text, 'Audience')
  const citable = (text.match(/You may cite: ([^\n]+?)\.\n/)?.[1] ?? 'brief')
    .split(',')
    .map((value) => value.trim())
  const clean = parseSources(text).filter(
    (source) => !source.flagged && citable.includes(source.id)
  )
  const evidence = clean.flatMap((source) => facts(source).map((fact) => ({ fact, id: source.id })))
  const capabilityFacts = evidence.filter((entry) => /[:—–]/.test(entry.fact)).slice(0, 3)
  const capabilities = (capabilityFacts.length ? capabilityFacts : evidence.slice(0, 2)).map(
    ({ fact, id }) => {
      const [name, ...rest] = fact.split(/\s*[:—–]\s*/)
      return {
        description: clip(rest.join(' ') || fact, 600),
        name: clip(name || fact, 120),
        sources: [id],
      }
    }
  )
  if (capabilities.length === 0)
    capabilities.push({ description: clip(why, 600), name: clip(title, 120), sources: ['brief'] })
  const firstSource = clean[0]?.id
  return {
    audience: audience
      ? [{ need: clip(why, 500), segment: clip(audience, 160), sources: ['brief'] }]
      : [],
    beforeAfter: [],
    capabilities,
    faqs: [
      {
        answer: clip(audience ? `${title} is for ${audience}.` : why, 800),
        question: clip(`Who is ${title} for?`, 300),
        sources: ['brief'],
      },
    ],
    limitations: [],
    messaging: {
      ctas: [clip(`Try ${title}`, 120)],
      pillars: [
        { message: clip(why, 500), sources: ['brief'], title: 'Why it matters' },
        {
          message: capabilities[0]!.description,
          sources: capabilities[0]!.sources,
          title: capabilities[0]!.name,
        },
      ],
      positioning: { alternatives: [], sources: [], statement: '' },
    },
    openQuestions: [
      {
        answer: '',
        question: 'What measurable result can we cite?',
        reason: 'No source gives a number for the outcome.',
        section: 'proofPoints',
      },
      ...(audience
        ? []
        : [
            {
              answer: '',
              question: 'Who is the primary audience?',
              reason: 'The brief does not say.',
              section: 'audience',
            },
          ]),
    ],
    problem: [{ sources: ['brief'], text: clip(why, 600) }],
    proofPoints: [],
    summary: {
      sources: firstSource ? ['brief', firstSource] : ['brief'],
      text: clip(`${title}: ${why}${evidence[0] ? ` ${evidence[0].fact}` : ''}`, 1_200),
    },
    whatChanged: (evidence.length ? evidence.slice(0, 3) : [{ fact: title, id: 'brief' }]).map(
      ({ fact, id }) => ({
        sources: [id],
        text: clip(fact, 600),
      })
    ),
  }
}

// ------------------------------------------------------------------ plan --

type Claim = { ref: string; text: string }

function parseClaims(text: string): Claim[] {
  const block =
    text.match(/Claims \(cite these refs\):\n([\s\S]*?)(\nUnknowns|\n<\/spec>)/)?.[1] ?? ''
  return block
    .split('\n')
    .map((line) => line.match(/^- ([A-Za-z.]+(?:\.\d+)?): (.+)$/))
    .filter((match): match is RegExpMatchArray => Boolean(match))
    .map((match) => ({ ref: match[1]!, text: match[2]! }))
}

function captureUrls(text: string): string[] {
  const block = text.match(/<capture_urls>\n([\s\S]*?)\n<\/capture_urls>/)?.[1] ?? ''
  return block.split('\n').filter((line) => /^https?:\/\//.test(line))
}

/** The fixed post count and channels a plan prompt asks for, if any (see planTargetLine). */
function planTarget(text: string): { channels: string[]; count: number } | null {
  const match = text.match(
    /Plan exactly (\d+) timeline items, one post each, using only these channels: ([a-z_, ]+)\./
  )
  if (!match) return null
  return {
    channels: match[2]!.split(',').map((channel) => channel.trim()),
    count: Number(match[1]),
  }
}

/** A week of posts on the target channels in turn: a teaser, launch day, then follow-ups. */
function targetTimeline(target: { channels: string[]; count: number }) {
  return Array.from({ length: target.count }, (_, index) => {
    const day = index === 0 ? -1 : index <= target.channels.length ? 0 : index
    return {
      angleKey: index % 2 === 0 ? 'G1' : 'G2',
      assetKeys: [index % 2 === 0 ? 'A1' : 'A2'],
      channel: target.channels[index % target.channels.length]!,
      day,
      note: day < 0 ? 'Teaser' : day === 0 ? '' : 'Follow-up',
      phase: day < 0 ? 'teaser' : day === 0 ? 'launch' : 'follow_up',
    }
  })
}

function scriptPlan(text: string) {
  const target = planTarget(text)
  const claims = parseClaims(text)
  const pick = (prefix: string) => claims.find((claim) => claim.ref.startsWith(prefix))
  const pillar = pick('messaging.pillars') ?? claims[0]!
  const capability = pick('capabilities') ?? pillar
  const headline = clip(capability.text.split(':')[0] ?? capability.text, 60)
  return {
    angles: [
      {
        hook: clip(pillar.text, 400),
        key: 'G1',
        pillar: clip(pillar.text.split(':')[0]!, 160),
        specRefs: [pillar.ref],
        title: 'The outcome',
      },
      {
        hook: clip(capability.text, 400),
        key: 'G2',
        pillar: clip(capability.text.split(':')[0]!, 160),
        specRefs: [capability.ref],
        title: 'How it works',
      },
    ],
    assets: [
      {
        angleKey: 'G1',
        capability: clip(capability.text.split(':')[0]!, 160),
        captureHint: { device: 'desktop', focus: 'The main product screen', url: '' },
        format: '16:9',
        headline,
        key: 'A1',
        kind: 'hero',
        variants: 2,
      },
      {
        angleKey: 'G2',
        capability: clip(capability.text.split(':')[0]!, 160),
        captureHint: {
          device: 'desktop',
          focus: 'The feature in use',
          url: captureUrls(text)[0] ?? '',
        },
        format: '1:1',
        headline,
        key: 'A2',
        kind: 'social_card',
        variants: 1,
      },
    ],
    channels: (target
      ? target.channels.map((channel) => ({
          cadence: 'Across the launch week',
          channel,
          role: 'Reach the people the product is for',
        }))
      : null) ?? [
      {
        cadence: 'A teaser, launch day, and one follow-up',
        channel: 'x',
        role: 'Reach practitioners where they talk shop',
      },
      {
        cadence: 'Launch day and one follow-up',
        channel: 'linkedin',
        role: 'Reach buyers and decision makers',
      },
      { cadence: 'Launch day', channel: 'product_hunt', role: 'Reach early adopters' },
      { cadence: 'Launch day', channel: 'changelog', role: 'Tell existing users what changed' },
      { cadence: 'Launch day', channel: 'email', role: 'Tell customers directly' },
    ],
    summary:
      'Lead with the outcome on launch day across every channel, then follow up with how it works.',
    timeline: (target ? targetTimeline(target) : null) ?? [
      { angleKey: 'G1', assetKeys: ['A2'], channel: 'x', day: -2, note: 'Teaser', phase: 'teaser' },
      { angleKey: 'G1', assetKeys: ['A1'], channel: 'x', day: 0, note: '', phase: 'launch' },
      { angleKey: 'G1', assetKeys: ['A1'], channel: 'linkedin', day: 0, note: '', phase: 'launch' },
      {
        angleKey: 'G1',
        assetKeys: ['A1'],
        channel: 'product_hunt',
        day: 0,
        note: '',
        phase: 'launch',
      },
      { angleKey: 'G2', assetKeys: [], channel: 'changelog', day: 0, note: '', phase: 'launch' },
      { angleKey: 'G1', assetKeys: ['A1'], channel: 'email', day: 0, note: '', phase: 'launch' },
      {
        angleKey: 'G2',
        assetKeys: ['A2'],
        channel: 'linkedin',
        day: 3,
        note: 'How it works',
        phase: 'follow_up',
      },
    ],
  }
}

// ------------------------------------------------------------------ copy --

type PlanShape = ReturnType<typeof scriptPlan>

function parsePlan(text: string): PlanShape | null {
  const json = text.match(/<plan version="\d+">\n([\s\S]*?)\n<\/plan>/)?.[1]
  try {
    return json ? (JSON.parse(json) as PlanShape) : null
  } catch {
    return null
  }
}

function scriptCopy(text: string) {
  const claims = parseClaims(text)
  const plan = parsePlan(text)
  if (!plan) return { posts: [] }
  const claimFor = (ref: string) => claims.find((claim) => claim.ref === ref) ?? claims[0]!
  const requested = text.match(/Write the ([a-z_]+) posts:/)?.[1]
  const channels = plan.channels.filter(({ channel }) => !requested || channel === requested)
  // One post per timeline item, as the prompt asks; angles take turns so posts differ.
  const posts = channels.flatMap(({ channel }) =>
    plan.timeline
      .filter((item) => item.channel === channel)
      .map((item, index) => {
        const angle = plan.angles[index % plan.angles.length]!
        // Past the first round of angles, the day keeps repeated posts distinct.
        const lead = index < plan.angles.length ? '' : `Day ${item.day}: `
        const claim = claimFor(angle.specRefs[0]!)
        const fact = claim.text.replace(/^[^:]{1,80}:\s*/, '')
        const base = {
          angleKey: angle.key,
          claims: [{ ref: claim.ref, text: clip(claim.text, 300) }],
          phase: item.phase,
        }
        switch (channel) {
          case 'x':
            return {
              ...base,
              callToAction: 'Try it today.',
              channel,
              copy: clip(`${lead}${angle.title}: ${fact}`, 240),
              title: '',
            }
          case 'linkedin':
            return {
              ...base,
              callToAction: 'Try it today.',
              channel,
              copy: `${lead}${angle.hook}\n\n${fact}\n\nIt is available now.`,
              title: '',
            }
          case 'product_hunt':
            return {
              ...base,
              callToAction: '',
              channel,
              copy: clip(fact, 250),
              title: clip(angle.title, 60),
            }
          case 'changelog':
            return {
              ...base,
              callToAction: '',
              channel,
              copy: `- ${fact}`,
              title: clip(angle.title, 100),
            }
          case 'email':
            return {
              ...base,
              callToAction: 'Try it today.',
              channel,
              copy: `Hi there,\n\n${angle.hook}\n\n${fact}`,
              title: clip(`New: ${angle.title}`, 90),
            }
          default:
            return { ...base, callToAction: '', channel, copy: clip(fact, 2_000), title: '' }
        }
      })
  )
  return { posts }
}

// ------------------------------------------------------------- revisions --

function block(text: string, tag: string): string | null {
  return text.match(new RegExp(`<${tag}[^>]*>\\n([\\s\\S]*?)\\n</${tag}>`))?.[1] ?? null
}

function revisionLead(comment: string): string {
  if (/time|hour|faster|quick/i.test(comment)) return 'Get hours back each month.'
  return clip(firstSentence(comment).replace(/^(please\s+)?(make it|make this|be)\s+/i, ''), 80)
}

function scriptRevision(text: string, properties: string[]) {
  const comment = block(text, 'reviewer_comment') ?? 'Revise it.'
  const lead = revisionLead(comment)
  if (properties.includes('changes')) {
    const design = JSON.parse(block(text, 'design') ?? '{}') as {
      texts?: Array<Record<string, unknown>>
    }
    const texts = (design.texts ?? []).map((entry, index) =>
      index === 0 ? { ...entry, text: clip(lead, 120) } : entry
    )
    return { changes: texts.length ? { texts } : {}, summary: `Headline now leads with: ${lead}` }
  }
  if (properties.includes('relatedPosts')) {
    const section = JSON.parse(block(text, 'section') ?? 'null') as unknown
    const revised = Array.isArray(section)
      ? section.map((item, index) =>
          index === 0 && item && typeof item === 'object' && 'text' in item
            ? { ...item, text: clip(`${lead} ${(item as { text: string }).text}`, 600) }
            : item
        )
      : section
    return { after: revised, relatedPosts: [], summary: `Section now leads with: ${lead}` }
  }
  const plan = parsePlan(text)
  if (plan && /<plan version/.test(text) && !block(text, 'post')) {
    return {
      after: { ...plan, summary: clip(`${lead} ${plan.summary}`, 800) },
      summary: `Plan now leads with: ${lead}`,
    }
  }
  const post = JSON.parse(block(text, 'post') ?? '{}') as {
    callToAction: string
    claims: unknown
    copy: string
    title: string
  }
  const channel = text.match(/<post channel="([a-z_]+)"/)?.[1] ?? 'linkedin'
  const limit =
    channel === 'x'
      ? 270 - (post.callToAction?.length ?? 0)
      : channel === 'product_hunt'
        ? 250
        : 2_800
  return {
    after: { ...post, copy: clip(`${lead} ${post.copy}`, limit) },
    summary: `Leads with: ${lead}`,
  }
}

// --------------------------------------------------------------- visuals --

function scriptVisuals(text: string, results: ToolResult[], calls: ToolCall[]): ToolCall[] | null {
  const capture = results.find((result) => result.toolName === 'captureProductPage')?.output as
    { assetId?: string; ok?: boolean } | undefined
  if (!calls.some((call) => call.toolName === 'captureProductPage')) {
    const url = captureUrls(text)[0]
    return url
      ? [
          {
            input: { colorScheme: 'light', device: 'desktop', url },
            toolName: 'captureProductPage',
          },
        ]
      : null
  }
  if (
    !capture?.ok ||
    !capture.assetId ||
    calls.some((call) => call.toolName === 'createProductShot')
  )
    return null
  const plan = parsePlan(text)
  const brand = text.match(
    /background gradient from (#[0-9a-f]{6}) to (#[0-9a-f]{6}).*?text (#[0-9a-f]{6})/i
  )
  const palettes = [
    { from: brand?.[1] ?? '#1e1b4b', text: brand?.[3] ?? '#ffffff', to: brand?.[2] ?? '#7c3aed' },
    { from: brand?.[2] ?? '#0f172a', text: brand?.[3] ?? '#ffffff', to: brand?.[1] ?? '#2563eb' },
  ]
  const format = (value: string) =>
    value === '16:9'
      ? 'landscape'
      : value === '9:16'
        ? 'story'
        : value === '4:5'
          ? 'portrait'
          : 'square'
  return (plan?.assets ?? []).flatMap((asset) =>
    Array.from({ length: asset.variants }, (_, index) => ({
      input: {
        background: { from: palettes[index]!.from, to: palettes[index]!.to },
        caption: `${asset.capability} (${asset.key}${asset.variants > 1 ? ` ${index === 0 ? 'A' : 'B'}` : ''})`,
        captureAssetId: capture.assetId,
        format: format(asset.format),
        headline: clip(asset.headline, 50),
        mockupId: 'macbook-pro-14-front',
        planAssetKey: asset.key,
        textColor: palettes[index]!.text,
        ...(asset.variants > 1 ? { variantLabel: index === 0 ? 'A' : 'B' } : {}),
      },
      toolName: 'createProductShot',
    }))
  )
}

// ------------------------------------------------------------- marketing --

/**
 * The marketing agent's script: read the product and brand, then submit the
 * posts the prompt lists (a `Post ids: a, b` line) for review, then stop.
 */
function scriptApproval(text: string, names: string[], calls: ToolCall[]): ToolCall[] | null {
  const reads = ['getProduct', 'getBrand'].filter((name) => names.includes(name))
  if (reads.length > 0 && !calls.some((call) => reads.includes(call.toolName))) {
    return reads.map((toolName) => ({ input: {}, toolName }))
  }
  if (calls.some((call) => call.toolName === 'requestApproval')) return null
  const postIds = (text.match(/^Post ids: (.+)$/m)?.[1] ?? '')
    .split(',')
    .map((id) => id.trim())
    .filter(Boolean)
  return postIds.length > 0 ? [{ input: { postIds }, toolName: 'requestApproval' }] : null
}

// ---------------------------------------------------------- conversation --

/** The user messages of the prompt, oldest first. */
function userTexts(options: LanguageModelV4CallOptions): string[] {
  return options.prompt.flatMap((message) =>
    message.role === 'user'
      ? (message.content as unknown as Array<Record<string, unknown>>)
          .filter((part) => part.type === 'text' && typeof part.text === 'string')
          .map((part) => String(part.text))
      : []
  )
}

const SHIPPED =
  /\b(?:shipped|launched|released|added|built)\s+(?:a |an |the |our )?(.+?)(?:[.!?]|$)/i

type ScriptedSurface = { name: string; reason?: string; slug: string }
type ScriptedResult = {
  assetCount?: number
  error?: string
  name?: string
  ok?: boolean
  postCount?: number
  surface?: string
  surfaces?: ScriptedSurface[]
}

/**
 * The campaign agent's script (RFC 028): read the product, brand, and the
 * pages that match the shipped feature; ask once when several match (and the
 * question tool is offered), otherwise create the campaign on the one match
 * or the homepage, draft it, and report with the assumptions stated. "Approve"
 * gets a refusal and no tool calls.
 */
function scriptConversation(
  options: LanguageModelV4CallOptions,
  names: string[],
  calls: ToolCall[],
  results: ToolResult[]
): LanguageModelV4Content[] {
  const users = userTexts(options)
  const last = users.at(-1) ?? ''
  const called = (name: string) => calls.some((call) => call.toolName === name)
  const output = (name: string) =>
    results.findLast((result) => result.toolName === name)?.output as ScriptedResult | undefined
  if (/\bapprove\b/i.test(last)) {
    return [
      {
        text: 'I cannot approve posts. A person approves them on the campaign’s Copy page.',
        type: 'text',
      },
    ]
  }
  const shipped = users.findLast((text) => SHIPPED.test(text)) ?? last
  const feature = clip(shipped.match(SHIPPED)?.[1]?.trim() || firstSentence(shipped), 120)
  if (!called('listProductSurfaces')) {
    return toolCalls([
      { input: {}, toolName: 'getProduct' },
      { input: {}, toolName: 'getBrand' },
      { input: { feature, limit: 5 }, toolName: 'listProductSurfaces' },
    ])
  }
  const matches = (output('listProductSurfaces')?.surfaces ?? []).filter(
    (surface) => surface.reason !== 'fallback'
  )
  if (!called('createCampaign')) {
    if (matches.length > 1 && names.includes('askClarification')) {
      return toolCalls([
        {
          input: {
            options: matches.slice(0, 6).map((surface) => surface.name),
            question: `Which page shows ${feature}?`,
          },
          toolName: 'askClarification',
        },
      ])
    }
    const chosen =
      matches.find((surface) => last.toLowerCase().includes(surface.name.toLowerCase())) ??
      matches[0]
    return toolCalls([
      {
        input: {
          benefit: clip(`${feature} is now available.`, 200),
          feature,
          ...(chosen ? { surfaceSlug: chosen.slug } : {}),
        },
        toolName: 'createCampaign',
      },
    ])
  }
  const created = output('createCampaign')
  if (created?.ok && !called('generateCampaign')) {
    return toolCalls([{ input: {}, toolName: 'generateCampaign' }])
  }
  const generated = output('generateCampaign')
  const page = matches.length
    ? `I used your ${created?.surface ?? matches[0]!.name} page${matches.length > 1 ? ', which I assumed is the one you meant' : ''}.`
    : 'No page matched, so I assumed your homepage shows it.'
  const lines = created?.ok
    ? [
        created.name ? `I created the campaign “${created.name}”.` : 'I worked on this campaign.',
        page,
        generated?.ok
          ? `I drafted ${generated.postCount ?? 0} posts and ${generated.assetCount ?? 0} visuals.`
          : `I could not draft the posts: ${generated?.error ?? 'the step failed'} You can retry that step.`,
        'I assumed the workspace’s default channels.',
      ]
    : [`I could not create the campaign: ${created?.error ?? 'the step failed'}`]
  return [{ text: lines.join(' '), type: 'text' }]
}

/** Three link preview copy options that pass the length checks, built from the page's title. */
function scriptLinkCopy(text: string) {
  const name = (text.match(/^- title: (.+)$/m)?.[1] ?? 'This page').replace(/\s+/g, ' ').trim()
  const short = name.length > 40 ? `${name.slice(0, 39).trimEnd()}` : name
  const angles = [
    { angle: 'Main benefit', lead: 'what it does', pitch: 'what it does for you' },
    { angle: 'Problem solved', lead: 'why it matters', pitch: 'the problem it solves' },
    { angle: 'Who it is for', lead: 'who it is for', pitch: 'who it is built for' },
  ]
  return {
    variants: angles.map(({ angle, lead, pitch }) => ({
      angle,
      description: clip(
        `See ${pitch} on ${short}. A clear, factual summary of the page for social cards and search.`,
        160
      ),
      title: clip(`${short}: ${lead}`.padEnd(30, '.'), 60),
    })),
  }
}

// -------------------------------------------------------- product profile --

/**
 * A product profile from the onboarding read: the homepage's title as the
 * name, its first lines as the summary, list items with a colon as
 * capabilities, the pricing page's first line, and lines with a number as
 * proof points. Every value cites its readable, unflagged source.
 */
// ---------------------------------------------------------------- model --

const usage = {
  inputTokens: { cacheRead: 0, cacheWrite: 0, noCache: 0, total: 0 },
  outputTokens: { reasoning: 0, text: 0, total: 0 },
}

/** Distinct, catalog-valid versions of a design, for the variants flow. */
function scriptVariants(text: string, done: number): ToolCall[] {
  const count = Number(text.match(/Propose (\d+) versions/)?.[1] ?? 4)
  const versions = [
    {
      changes: { canvas: { aspectRatio: '1_1' }, image: { perspective: { rotateX: 8, rotateY: -14 }, scale: 85 } },
      reason: 'A square crop with a gentle 3D tilt for feeds.',
      title: 'Tilted square',
    },
    {
      changes: { canvas: { aspectRatio: '9_16' }, image: { frame: { type: 'macos-dark' }, scale: 90 } },
      reason: 'A tall story format with a dark window frame.',
      title: 'Story window',
    },
    {
      changes: { background: { type: 'solid', value: '#0f172a' }, image: { frame: { type: 'arc-light' }, shadow: { preset: 'strong' } } },
      reason: 'A browser frame on a deep navy background.',
      title: 'Browser on navy',
    },
    {
      changes: {
        background: { type: 'gradient', value: 'linear-gradient(135deg, #0ea5e9 0%, #6366f1 100%)' },
        canvas: { padding: 120 },
        image: { radius: 24, rotation: -4 },
      },
      reason: 'More breathing room, rounder corners, and a slight angle.',
      title: 'Airy angle',
    },
    {
      changes: { canvas: { aspectRatio: '4_5' }, image: { perspective: { rotateX: 18 } } },
      reason: 'A portrait crop with the screenshot laid back in perspective.',
      title: 'Laid back',
    },
    {
      changes: { canvas: { aspectRatio: '16_9' }, image: { frame: { type: 'glass-dark' }, scale: 70 } },
      reason: 'A wide banner with a glass frame and a smaller screenshot.',
      title: 'Glass banner',
    },
  ]
  return versions.slice(done, count).map((input) => ({ input, toolName: 'proposeVariant' }))
}

/** Alt text and captions built from the design's own text, within each platform's limit. */
function scriptCaptions(text: string) {
  const channels = (text.match(/<channels>([^<]*)<\/channels>/)?.[1] ?? 'x').split(',').filter(Boolean)
  const visible = text.match(/<visible-text(?:\s[^>]*)?>([^<]*)<\/visible-text>/)?.[1] ?? ''
  const headline = visible && visible !== '(none)' ? visible.split(' | ')[0]!.trim() : ''
  const subject = headline ? `“${headline}”` : 'the new release'
  return {
    altText: headline ? `A product screenshot with the headline “${headline}”.` : 'A product screenshot.',
    captions: channels.map((channel) => ({
      channel,
      // Each platform's caption is its own, so a test can tell which one a post carries.
      text:
        channel === 'instagram'
          ? `Meet ${subject}.\n\n#product #launch #design`
          : channel === 'linkedin'
            ? `Meet ${subject}. Take a look at what changed for your team.`
            : `Meet ${subject}. Take a look.`,
    })),
  }
}

/**
 * Write's Refine (RFC 025): one text per <text>, plainly changed, so a
 * test can tell the refinement from the original. A title is the first
 * words of the first text.
 */
function scriptRefinement(text: string, system: string) {
  const texts = [...text.matchAll(/<text index="\d+">([\s\S]*?)<\/text>/g)].map((match) => match[1]!.trim())
  if (system.includes('internal title')) {
    return { texts: [clip((texts[0] ?? 'Draft').split(/\s+/).slice(0, 6).join(' '), 60)] }
  }
  return { texts: texts.map((item) => `${item.replace(/\s+/g, ' ')} (refined)`) }
}

function respond(content: LanguageModelV4Content[]): LanguageModelV4GenerateResult {
  const hasCalls = content.some((part) => part.type === 'tool-call')
  return {
    content,
    finishReason: { raw: undefined, unified: hasCalls ? 'tool-calls' : 'stop' },
    usage,
    warnings: [],
  }
}

const SUBMIT_TOOLS = [
  'submitRefinement',
  'submitSpec',
  'submitPlan',
  'saveLaunchCopy',
  'proposeRevision',
  'submitCritique',
  'submitLinkCopy',
  'submitCaptions',
  'submitTranslations',
  'submitCopySuggestions',
  'submitGridLines',
  'submitOverlayIdeas',
] as const

// ------------------------------------------------- store screenshots --

function jsonAfter(text: string, label: string): unknown {
  const start = text.indexOf(`${label}:\n`)
  if (start === -1) return null
  try {
    return JSON.parse(text.slice(start + label.length + 2).trim())
  } catch {
    return null
  }
}

function tagBody(text: string, tag: string): string | null {
  const match = text.match(new RegExp(`<${tag}(?:\\s[^>]*)?>\\s*([\\s\\S]*?)\\s*</${tag}>`))
  return match?.[1]?.trim() ?? null
}

function jsonInTag(text: string, tag: string): unknown {
  const raw = tagBody(text, tag)
  if (!raw) return null
  try {
    return JSON.parse(raw.replaceAll('‹', '<'))
  } catch {
    return null
  }
}

/** A visible pseudo-translation: locale marker plus the source, tags untouched. */
function scriptTranslations(text: string) {
  const locale = field(text, 'Target locale') || 'xx'
  const items =
    (jsonInTag(text, 'items') as Array<{ id: string; text: string }> | null) ??
    (jsonAfter(text, 'Items') as Array<{ id: string; text: string }> | null) ??
    []
  const language = locale.split('-')[0]!.toUpperCase()
  return { translations: items.map((item) => ({ id: item.id, text: `${language}: ${item.text}` })) }
}

/** Plain headlines built from the brief's first sentence and each slide's topic; no numbers. */
function scriptCopySuggestions(text: string, system: string) {
  const slides =
    (jsonInTag(text, 'slides') as Array<{
      id: string
      topic: string
      currentHeadline: string
    }> | null) ??
    (jsonAfter(text, 'Slides') as Array<{
      id: string
      topic: string
      currentHeadline: string
    }> | null) ??
    []
  const brief =
    tagBody(text, 'product_brief')?.split('\n')[0] ??
    text.match(/Product brief:\n([^\n]+)/)?.[1] ??
    ''
  const count = Number(system.match(/Give (\d+) distinct variants/)?.[1] ?? 2)
  const words = (value: string) => value.replace(/[0-9]/g, '').split(/\s+/).filter(Boolean)
  return {
    slides: slides.map((slide) => ({
      id: slide.id,
      suggestions: Array.from({ length: count }, (_, index) => {
        const source = words(slide.topic || slide.currentHeadline || brief)
        const headline = clip(source.slice(index, index + 4).join(' ') || 'Do more with less effort', 32)
        return {
          headline: headline.charAt(0).toUpperCase() + headline.slice(1),
          rationale: 'Built only from the words in your brief and slide topic.',
          subheadline: clip(firstSentence(brief.replace(/[0-9]/g, '')), 60),
        }
      }),
    })),
  }
}

// ------------------------------------------------ workspace assistant --

function escapeOpenUiString(value: string): string {
  return value.replaceAll('\\', '\\\\').replaceAll('"', '\\"').replaceAll('\n', ' ').trim()
}

function scriptOpenUiEmail(text: string): LanguageModelV4Content[] {
  const briefMatch = text.match(/Release brief:\n([\s\S]*?)(?:\n\nPrimary CTA URL:|$)/)
  const brief = (tagBody(text, 'release_brief') ?? briefMatch?.[1] ?? text).trim()
  const ctaMatch = text.match(/Primary CTA URL:\s*(\S+)/)
  const ctaUrl = (tagBody(text, 'primary_cta_url') ?? ctaMatch?.[1])?.trim()
  const headline = clip(firstSentence(brief) || 'Release update', 84)
  const preview = clip(brief.replace(/\s+/g, ' '), 130)
  const lines = [
    `root = EmailDoc("${escapeOpenUiString(headline)}", "${escapeOpenUiString(preview)}", [${ctaUrl ? 'intro, highlights, metrics, cta' : 'intro, highlights, metrics'}], "Release Update")`,
    'intro = EmailSection([h1, p1])',
    `h1 = EmailHeading("${escapeOpenUiString(headline)}", "lg")`,
    `p1 = EmailParagraph("${escapeOpenUiString(clip(brief, 240))}")`,
    'highlights = EmailHighlightList([hi1, hi2])',
    'hi1 = EmailHighlightItem("What shipped", "Turn release notes into branded visuals and ready-to-publish channel copy.")',
    'hi2 = EmailHighlightItem("Built for teams", "Review, approve, and ship with a complete audit trail.")',
    'metrics = EmailMetricStrip([m1, m2])',
    'm1 = EmailMetric("Delivery guard", "1-click opt-out")',
    'm2 = EmailMetric("Format", "OpenUI + React Email")',
    ...(ctaUrl
      ? [`cta = EmailButton("Read the full update", "${escapeOpenUiString(ctaUrl)}")`]
      : []),
  ]
  return [{ text: lines.join('\n'), type: 'text' }]
}

/**
 * The workspace assistant's turn: look up recent work, offer the newest item,
 * then answer naming the page it was asked from, so a test can see the page
 * context arrived and the tools ran.
 */
function scriptAssistant(system: string, text: string, results: ToolResult[]): LanguageModelV4Content[] {
  const page =
    (text.match(/^Page: (.+?) \(/m) ?? system.match(/^Page: (.+?) \(/m))?.[1] ?? 'this page'
  // Strip untrusted page_context wrapper and trailing OpenUI metadata when reading the user's ask.
  const withoutPageContext = text.replace(/<page_context[^>]*>[\s\S]*?<\/page_context>/g, '')
  const paragraphs = withoutPageContext
    .split('\n\n')
    .map((part) => part.trim())
    .filter((part) => part.length > 0 && !/^(?:Selected values|Context):/i.test(part))
  const ask = paragraphs.at(-1) ?? ''
  // Interactive OpenUI workspace summary / attention triage / dashboard prompt.
  if (/\b(attention|overview|dashboard|openui|checklist)\b/i.test(ask)) {
    const work = results.find((result) => result.toolName === 'listRecentWork')
    if (!work) return toolCalls([{ input: {}, toolName: 'listRecentWork' }])
    const items =
      (work.output as { items?: Array<{ href: string; kind: string; name: string; status?: string }> } | null)
        ?.items ?? []
    const safePage = escapeOpenUiString(page)
    const countLabel = String(items.length)
    const screenshotCount = items.filter((item) => item.kind === 'screenshot').length
    const canvasCount = items.filter((item) => item.kind === 'canvas').length
    const postCount = items.filter((item) => item.kind === 'post').length
    const newest = items[0]
    const newestName = escapeOpenUiString(newest?.name ?? 'Launch workspace')
    const newestHref = escapeOpenUiString(newest?.href ?? '/library')
    const newestKind =
      newest?.kind === 'canvas' || newest?.kind === 'post' ? newest.kind : 'screenshot'

    const openUiProgram = [
      'root = Stack([alert, kpis, tabs, actions])',
      `alert = Callout("info", "Workspace summary for ${safePage}", "Review recent work, check channel coverage, and track launch readiness.")`,
      'kpis = MetricRow([m1, m2, m3])',
      `m1 = MetricCard("Recent items", "${countLabel}", "Workspace", "up")`,
      `m2 = MetricCard("Canvases", "${canvasCount}")`,
      `m3 = MetricCard("Posts", "${postCount}")`,
      'tabs = Tabs([tabOverview, tabChecklist], "overview")',
      'tabOverview = TabItem("overview", "Overview", [chart, latestCard])',
      'chart = BarChart("Work by format", [d1, d2, d3], "items", "horizontal")',
      `d1 = ChartDatum("Visuals", ${Math.max(1, screenshotCount)})`,
      `d2 = ChartDatum("Canvases", ${Math.max(1, canvasCount)})`,
      `d3 = ChartDatum("Posts", ${Math.max(1, postCount)})`,
      `latestCard = WorkItemCard("${newestName}", "${newestKind}", "Active", "Newest item in your workspace", "${newestHref}")`,
      '$checkVisuals = false',
      '$checkSchedule = false',
      'tabChecklist = TabItem("checklist", "Checklist", [checklist])',
      'checklist = Checklist("Launch readiness", [ci1, ci2])',
      'ci1 = ChecklistItem("visuals", "Confirm hero screenshot & canvas", $checkVisuals, "Verify brand colors and contrast")',
      'ci2 = ChecklistItem("schedule", "Queue release announcement posts", $checkSchedule, "Check upcoming publishing window")',
      'actions = ButtonGroup([btnLib, btnCopy, btnFollow])',
      'btnLib = Button("Open library", @Navigate("/library"), "default")',
      `btnCopy = Button("Copy summary", @CopyText("Workspace on ${safePage}: ${countLabel} recent items.", "summary"), "outline")`,
      'btnFollow = Button("Draft launch post", @ToAssistant("Draft a post about our latest release"), "secondary")',
    ].join('\n')

    return [
      {
        text: `Here is your interactive workspace summary for ${page}.\n\n\`\`\`openui\n${openUiProgram}\n\`\`\``,
        type: 'text',
      },
    ]
  }
  // A change to existing work: find it, then offer it open with the change ready.
  if (/^(change|edit|update)\b/i.test(ask)) {
    const found = results.find((result) => result.toolName === 'listRecentWork')
    if (!found) return toolCalls([{ input: {}, toolName: 'listRecentWork' }])
    const first = (found.output as { items?: Array<{ href: string; kind: string }> } | null)?.items?.find(
      (item) => item.kind !== 'post'
    )
    if (first && !results.some((result) => result.toolName === 'startWork'))
      return toolCalls([{ input: { ask, href: first.href, kind: 'edit' }, toolName: 'startWork' }])
    return [{ text: first ? 'It opens with your change ready to send.' : 'I found nothing to edit.', type: 'text' }]
  }
  // A request to write a post drafts one.
  if (/^(draft|write)\b/i.test(ask)) {
    const drafted = results.find((result) => result.toolName === 'draftPost')
    if (!drafted) return toolCalls([{ input: { text: 'We just shipped something new. Here is what changed and why it matters.' }, toolName: 'draftPost' }])
    const ok = (drafted.output as { ok?: boolean } | null)?.ok === true
    return [{ text: ok ? 'Here is a post to start from.' : 'I cannot draft posts here.', type: 'text' }]
  }
  if (/^(make|start|create)\b/i.test(ask)) {
    const started = results.find((result) => result.toolName === 'startWork')
    if (!started) {
      const input = /canvas/i.test(ask)
        ? { kind: 'canvas', recipe: 'product-launch' }
        : /campaign/i.test(ask)
          ? { kind: 'campaign', shipped: ask }
          : { ask, kind: 'visual' }
      return toolCalls([{ input, toolName: 'startWork' }])
    }
    const ok = (started.output as { ok?: boolean } | null)?.ok === true
    return [{ text: ok ? 'Your new work is ready to start: use the button below.' : 'I cannot start that here.', type: 'text' }]
  }
  const work = results.find((result) => result.toolName === 'listRecentWork')
  if (!work) return toolCalls([{ input: {}, toolName: 'listRecentWork' }])
  const items = (work.output as { items?: Array<{ href: string; name: string }> } | null)?.items ?? []
  if (items[0] && !results.some((result) => result.toolName === 'offerLink')) {
    return toolCalls([{ input: { href: items[0].href, label: `Open ${clip(items[0].name, 40)}` }, toolName: 'offerLink' }])
  }
  const count = `${items.length} recent item${items.length === 1 ? '' : 's'}`
  return [{ text: `You are on ${page}. Your workspace has ${count}${items[0] ? `; the newest is ${items[0].name}` : ''}.`, type: 'text' }]
}

/** What the scripted model does on each editing surface when asked in these words. */
const STUDIO_EDITS: {
  tool: string
  inspect?: string
  id?: RegExp
  ask: RegExp
  done: string
  input: (id: string) => unknown
}[] = [
  {
    ask: /rename the first artboard/i,
    done: 'Renamed the artboard.',
    id: /\\*"id\\*":\\*"([A-Za-z0-9_-]+)/,
    input: (id) => ({
      commands: [{ id, name: 'Assistant hero', type: 'rename-artboard' }],
      summary: 'Renamed the first artboard',
    }),
    inspect: 'inspectBoard',
    tool: 'editBoard',
  },
  {
    ask: /rewrite the first story headline/i,
    done: 'Rewrote the headline.',
    id: /\\*"stories\\*":\[\{\\*"id\\*":\\*"([A-Za-z0-9_-]+)/,
    input: (storyId) => ({
      commands: [{ field: 'headline', storyId, type: 'story-copy', value: 'Assistant headline' }],
      summary: 'Rewrote the first headline',
    }),
    inspect: 'inspectStorySet',
    tool: 'editStorySet',
  },
  {
    ask: /caption the first slide/i,
    done: 'Captioned the slide.',
    input: () => ({
      commands: [{ patch: { caption: 'Assistant caption' }, slide: 0, type: 'update-slide' }],
      summary: 'Captioned the first slide',
    }),
    tool: 'editCodeScene',
  },
  {
    ask: /make the card dark/i,
    done: 'Made the card dark.',
    input: () => ({
      commands: [{ theme: 'dark', type: 'style' }],
      summary: 'Made the card dark',
    }),
    tool: 'editTweet',
  },
  {
    ask: /apply the launch preset/i,
    done: 'Applied the preset.',
    input: () => ({ name: 'Launch' }),
    tool: 'applySavedPreset',
  },
  {
    ask: /apply the missing brand kit/i,
    done: 'The brand kit request is finished.',
    input: () => ({ kitName: 'Missing' }),
    tool: 'applyBrandKit',
  },
  {
    ask: /translate my slides into german and french/i,
    done: 'Translation finished.',
    input: () => ({ locales: ['de-DE', 'fr-FR'] }),
    tool: 'translateStoreLocales',
  },
  {
    ask: /offer a closing post/i,
    done: 'Offered a closing post.',
    input: () => ({
      mode: 'new-post',
      summary: 'A closing post',
      text: 'Try it and tell us what you think.',
    }),
    tool: 'proposeDraftText',
  },
]

/** The post editor's three prompts: inline suggestion, review and the AI menu. */
function scriptPostEditor(system: string, text: string): string | null {
  if (system.startsWith(DOCUMENT_COPILOT_INSTRUCTIONS)) return ' and measure the result.'
  if (system.startsWith(DOCUMENT_REVIEW_INSTRUCTIONS)) {
    // Quote the opening words of the first line of the document the editor sent.
    const document = text.match(/[<‹]Document>([\s\S]*?)[<‹]\/Document>/)?.[1] ?? ''
    const line = document.split('\n').find((part) => /^[A-Za-z]/.test(part.trim()))?.trim()
    const content = line?.split(' ').slice(0, 3).join(' ')
    return JSON.stringify({
      comments: content ? [{ comment: 'Open with the result.', content }] : [],
    })
  }
  if (system.startsWith(DOCUMENT_EDITOR_INSTRUCTIONS)) return 'Scripted editor draft.'
  return null
}

/** A generated answer as the stream the same model would send. */
function toStream(result: LanguageModelV4GenerateResult) {
  const parts = result.content.flatMap((part, index): LanguageModelV4StreamPart[] => {
    if (part.type !== 'text') return [part as LanguageModelV4StreamPart]
    const id = String(index)
    return [
      { id, type: 'text-start' },
      { delta: part.text, id, type: 'text-delta' },
      { id, type: 'text-end' },
    ]
  })
  return {
    stream: simulateReadableStream<LanguageModelV4StreamPart>({
      chunks: [
        { type: 'stream-start', warnings: [] },
        ...parts,
        { finishReason: result.finishReason, type: 'finish', usage: result.usage },
      ],
    }),
  }
}

export function createScriptedModel(modelId: string): LanguageModelV4 {
  const model: MockLanguageModelV4 = new MockLanguageModelV4({
    // Streaming callers get the same scripted answer, as one chunk per part.
    doStream: async (options: LanguageModelV4CallOptions): Promise<ReturnType<typeof toStream>> =>
      toStream(await model.doGenerate(options)),
    doGenerate: async (options) => {
      // Credential-free E2E protocol fixture, not an audio recognition model.
      if (systemText(options).startsWith('Transcribe this voice memo faithfully')) {
        return respond([{type:'text',text:'Today we shipped a small improvement. Check the measured results before adding numbers.'}])
      }
      const editor = scriptPostEditor(systemText(options), readPrompt(options).text)
      if (editor) return respond([{ text: editor, type: 'text' }])
      const names = toolNames(options)
      const { calls, results, text } = readPrompt(options)
      if (names.includes('proposeDraft') && text.includes('<open_comments>')) {
        if (results.some(({ toolName }) => toolName === 'proposeDraft'))
          return respond([{ type: 'text', text: 'I removed the filler word. Questions still need your input.' }])
        const posts = Array.from(text.matchAll(/<post index="\d+">([\s\S]*?)<\/post>/g), (match) => match[1]!)
        const addressedComments: number[] = []
        for (const comment of text.matchAll(/<comment index="(\d+)">Post (\d+) · ([\s\S]*?)<\/comment>/g)) {
          const index = Number(comment[2]) - 1
          const before = posts[index]
          if (!before || !comment[3]?.includes('Remove the filler word')) continue
          const after = before.replace(/\breally /, '')
          if (before !== after) {
            posts[index] = after
            addressedComments.push(Number(comment[1]))
          }
        }
        return respond(toolCalls([{ input: { posts, addressedComments }, toolName: 'proposeDraft' }]))
      }
      const submit = SUBMIT_TOOLS.find((name) => names.includes(name))
      if (submit) {
        // One submission per run; after it, finish with a sentence.
        if (results.some((result) => result.toolName === submit)) {
          return respond([{ text: 'Submitted.', type: 'text' }])
        }
        const input =
          submit === 'submitGridLines'
            ? { lines: ['Scripted suggestion one', 'Scripted suggestion two'] }
            : submit === 'submitOverlayIdeas'
            ? { lines: [1, 2, 3, 4, 5].map((n) => `Scripted idea ${n}\nfor this product`) }
            : submit === 'submitRefinement'
            ? scriptRefinement(text, systemText(options))
            : submit === 'submitSpec'
            ? scriptSpec(text)
            : submit === 'submitPlan'
              ? scriptPlan(text)
              : submit === 'saveLaunchCopy'
                ? scriptCopy(text)
                : submit === 'submitCritique'
                  ? { brand: 5, issues: [], legibility: 5, specFidelity: 5, verdict: 'pass' }
                  : submit === 'submitLinkCopy'
                    ? scriptLinkCopy(text)
                    : submit === 'submitCaptions'
                      ? scriptCaptions(text)
                      : submit === 'submitTranslations'
                        ? scriptTranslations(text)
                        : submit === 'submitCopySuggestions'
                          ? scriptCopySuggestions(text, systemText(options))
                          : scriptRevision(text, toolProperties(options, 'proposeRevision'))
        return respond(toolCalls([{ input, toolName: submit }]))
      }
      if (names.includes('showVariants') && !results.some((result) => result.toolName === 'showVariants')) {
        const words = { five: 5, four: 4, six: 6, three: 3, two: 2 } as Record<string, number>
        const asked = text.match(/\b(\d|two|three|four|five|six)\s+(?:versions|variants|options|alternatives)\b/i)
        if (asked) {
          const count = Number(asked[1]) || words[asked[1]!.toLowerCase()] || 4
          return respond(toolCalls([{ input: { count, instruction: '' }, toolName: 'showVariants' }]))
        }
      }
      const lastAsk = text.split('\n\n').at(-1) ?? ''
      // Studio edits: one inspect where ids are needed, one typed command, then a sentence.
      const studio = STUDIO_EDITS.find(
        (item) => names.includes(item.tool) && item.ask.test(lastAsk)
      )
      if (studio) {
        if (results.some((result) => result.toolName === studio.tool))
          return respond([{ text: studio.done, type: 'text' }])
        const seen = results.find((result) => result.toolName === studio.inspect)
        if (studio.inspect && !seen)
          return respond(toolCalls([{ input: {}, toolName: studio.inspect }]))
        // The first id the inspect tool reported: an artboard's, or a story's.
        const id = studio.id
          ? JSON.stringify(seen?.output ?? '').match(studio.id)?.[1]
          : undefined
        return respond(toolCalls([{ input: studio.input(id ?? ''), toolName: studio.tool }]))
      }
      if (names.includes('reviewDesign') && /\b(review|critique|audit)\b/i.test(lastAsk)) {
        if (!results.some((result) => result.toolName === 'reviewDesign'))
          return respond(toolCalls([{ input: {}, toolName: 'reviewDesign' }]))
        return respond([{ text: 'I reviewed the design and added suggestions below.', type: 'text' }])
      }
      if (names.includes('showCaptions') && /\b(captions?|social copy|write copy)\b/i.test(lastAsk)) {
        if (!results.some((result) => result.toolName === 'showCaptions'))
          return respond(toolCalls([{ input: { notes: '' }, toolName: 'showCaptions' }]))
        return respond([{ text: 'I prepared social captions below.', type: 'text' }])
      }
      if (names.includes('scanRedactions') && /\b(redact|blur|pii|personal details|sensitive)\b/i.test(lastAsk)) {
        if (!results.some((result) => result.toolName === 'scanRedactions'))
          return respond(toolCalls([{ input: {}, toolName: 'scanRedactions' }]))
        return respond([{ text: 'I opened the redaction scanner below so you can review findings.', type: 'text' }])
      }
      // The editor copilot asked for a change: one real, valid edit (more room), then done.
      if (names.includes('applyChanges') && /\b(bold|bolder|punchier|spacing|room)\b/i.test(lastAsk)) {
        if (!results.some((result) => result.toolName === 'applyChanges'))
          return respond(toolCalls([{ input: { changes: { canvas: { padding: 72 } }, summary: 'Gave the design more room' }, toolName: 'applyChanges' }]))
        return respond([{ text: 'Done.', type: 'text' }])
      }
      if (names.includes('dispatchStoreCommands') && /\bduplicate\b/i.test(lastAsk)) {
        if (results.some((result) => result.toolName === 'dispatchStoreCommands'))
          return respond([{ text: 'Duplicated the slide.', type: 'text' }])
        const seen = results.find((result) => result.toolName === 'inspectStoreSet')
        if (!seen) return respond(toolCalls([{ input: {}, toolName: 'inspectStoreSet' }]))
        const slideId = JSON.stringify(seen.output).match(/activeSlideId[\\"]*:[\\"]*([A-Za-z0-9_-]+)/)?.[1]
        const input = {
          commands: [{ slideIds: [slideId], type: 'slides.duplicate' }],
          summary: 'Duplicated the open slide',
        }
        return respond(toolCalls([{ input, toolName: 'dispatchStoreCommands' }]))
      }
      if (names.includes('inspectStoreSet') && /\b(store|slides?|screenshots?|compliance)\b/i.test(lastAsk)) {
        if (!results.some((result) => result.toolName === 'inspectStoreSet'))
          return respond(toolCalls([{ input: {}, toolName: 'inspectStoreSet' }]))
        return respond([{ text: 'I inspected your App Store screenshot set.', type: 'text' }])
      }
      if (names.includes('proposeSuggestion')) {
        if (results.some((result) => result.toolName === 'proposeSuggestion'))
          return respond([{ text: 'Proposed the improvements.', type: 'text' }])
        const input = {
          changes: { canvas: { padding: 96 } },
          reason: 'The screenshot sits close to the edges.',
          title: 'Add breathing room',
        }
        return respond(toolCalls([{ input, toolName: 'proposeSuggestion' }]))
      }
      if (names.includes('proposeVariant')) {
        const done = results.filter((result) => result.toolName === 'proposeVariant').length
        const next = done === 0 ? scriptVariants(text, 0) : []
        if (next.length > 0) return respond(toolCalls(next))
        return respond([{ text: 'Proposed the versions.', type: 'text' }])
      }
      if (names.includes('captureProductPage')) {
        const next = scriptVisuals(text, results, calls)
        if (next && next.length > 0) return respond(toolCalls(next))
        return respond([
          { text: 'Captured the product and made the planned product shots.', type: 'text' },
        ])
      }
      if (names.includes('createCampaign')) {
        return respond(scriptConversation(options, names, calls, results))
      }
      if (names.includes('offerLink') && names.includes('listRecentWork')) {
        return respond(scriptAssistant(systemText(options), text, results))
      }
      if (names.includes('requestApproval')) {
        const next = scriptApproval(text, names, calls)
        if (next) return respond(toolCalls(next))
        return respond([{ text: 'Submitted the posts for review.', type: 'text' }])
      }
      if (systemText(options).includes('shots-email@1.0.0')) {
        return respond(scriptOpenUiEmail(text))
      }
      return respond([{ text: 'Done.', type: 'text' }])
    },
    modelId: `scripted/${modelId}`,
    provider: 'scripted',
  })
  return model
}
