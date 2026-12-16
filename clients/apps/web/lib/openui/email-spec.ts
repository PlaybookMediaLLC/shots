import {
  createLibrary,
  defineComponent,
  generateSystemPrompt,
  type ComponentGroup,
  type ElementNode,
  type LibraryJSONSchema,
  type LibrarySpec,
} from '@openuidev/lang-core'
import { z } from 'zod/v4'
import { safeExternalHttpUrl } from './detect'
import { validateOpenUiProgram } from './protocol'

/**
 * Framework-agnostic OpenUI component specification for Shots Release Broadcast
 * Emails (`/publish/email`).
 *
 * Models generate compact OpenUI Lang using these email-safe primitives; Shots
 * renders them live in the Email Designer AND compiles them via
 * `lib/openui/email-render.ts` into strictly HTML-escaped table-based email
 * HTML + plaintext with a mandatory CAN-SPAM 1-click unsubscribe footer.
 */

export const SHOTS_EMAIL_OPENUI_LIBRARY_ID = 'shots-email@1.0.0'

const noop = null

export const emailHeadingSpec = defineComponent({
  component: noop,
  description: 'Section heading inside the release email.',
  name: 'EmailHeading',
  props: z.object({
    text: z.string(),
    size: z.enum(['lg', 'md', 'sm']).optional(),
  }),
})

export const emailParagraphSpec = defineComponent({
  component: noop,
  description: 'Readable body paragraph inside the release email.',
  name: 'EmailParagraph',
  props: z.object({
    text: z.string(),
    tone: z.enum(['default', 'muted']).optional(),
  }),
})

export const emailHighlightItemSpec = defineComponent({
  component: noop,
  description: 'Single bullet highlight with bold title and concise description.',
  name: 'EmailHighlightItem',
  props: z.object({
    title: z.string(),
    detail: z.string(),
  }),
})

export const emailHighlightListSpec = defineComponent({
  component: noop,
  description: 'Structured list of 2–5 concrete release highlights.',
  name: 'EmailHighlightList',
  props: z.object({
    items: z.array(emailHighlightItemSpec.ref),
  }),
})

export const emailMetricSpec = defineComponent({
  component: noop,
  description: 'Single benchmark or outcome stat for an EmailMetricStrip.',
  name: 'EmailMetric',
  props: z.object({
    label: z.string(),
    value: z.string(),
  }),
})

export const emailMetricStripSpec = defineComponent({
  component: noop,
  description: 'Compact 2–3 stat row highlighting concrete release numbers.',
  name: 'EmailMetricStrip',
  props: z.object({
    metrics: z.array(emailMetricSpec.ref),
  }),
})

export const emailCalloutSpec = defineComponent({
  component: noop,
  description: 'Highlighted callout box for breaking changes, migration notes, or tips.',
  name: 'EmailCallout',
  props: z.object({
    title: z.string(),
    body: z.string(),
    tone: z.enum(['info', 'success', 'warning']).optional(),
  }),
})

export const emailButtonSpec = defineComponent({
  component: noop,
  description: 'Primary email CTA button with HTTPS destination URL.',
  name: 'EmailButton',
  props: z.object({
    label: z.string(),
    href: z.string(),
  }),
})

export const emailDividerSpec = defineComponent({
  component: noop,
  description: 'Horizontal divider line between email sections.',
  name: 'EmailDivider',
  props: z.object({}),
})

const emailBlockUnion = z.union([
  emailHeadingSpec.ref,
  emailParagraphSpec.ref,
  emailHighlightListSpec.ref,
  emailMetricStripSpec.ref,
  emailCalloutSpec.ref,
  emailButtonSpec.ref,
  emailDividerSpec.ref,
])

export const emailSectionSpec = defineComponent({
  component: noop,
  description: 'Grouped content section inside an EmailDoc.',
  name: 'EmailSection',
  props: z.object({
    children: z.array(emailBlockUnion),
  }),
})

export const emailDocSpec = defineComponent({
  component: noop,
  description:
    'Root release email document containing subject, preheader preview, optional eyebrow badge, and ordered sections.',
  name: 'EmailDoc',
  props: z.object({
    subject: z.string(),
    preview: z.string(),
    children: z.array(z.union([emailSectionSpec.ref, emailBlockUnion])),
    eyebrow: z.string().optional(),
  }),
})

export const shotsEmailOpenUiGroups: ComponentGroup[] = [
  {
    components: ['EmailDoc', 'EmailSection', 'EmailDivider'],
    name: 'Email Structure',
    notes: [
      '- Always start line 1 with `root = EmailDoc(subject, preview, [...], eyebrow)`.',
      '- Unsubscribe and postal address footers are added automatically by Shots — never add fake unsubscribe links.',
    ],
  },
  {
    components: [
      'EmailHeading',
      'EmailParagraph',
      'EmailHighlightList',
      'EmailHighlightItem',
      'EmailMetricStrip',
      'EmailMetric',
      'EmailCallout',
      'EmailButton',
    ],
    name: 'Email Content Blocks',
    notes: [
      '- Keep copy crisp, grounded in the user brief, and scannable on mobile.',
      '- Only include EmailButton when a real https:// CTA URL was provided or requested.',
    ],
  },
]

const shotsEmailCoreLibrary = createLibrary({
  componentGroups: shotsEmailOpenUiGroups,
  components: [
    emailDocSpec,
    emailSectionSpec,
    emailDividerSpec,
    emailHeadingSpec,
    emailParagraphSpec,
    emailHighlightListSpec,
    emailHighlightItemSpec,
    emailMetricStripSpec,
    emailMetricSpec,
    emailCalloutSpec,
    emailButtonSpec,
  ],
  id: SHOTS_EMAIL_OPENUI_LIBRARY_ID,
  root: 'EmailDoc',
})

const rawEmailSpec = shotsEmailCoreLibrary.toSpec()

/** JSON Schema for the Shots Email OpenUI library. */
export const shotsEmailOpenUiJsonSchema: LibraryJSONSchema =
  (rawEmailSpec as LibrarySpec).schema ?? shotsEmailCoreLibrary.toJSONSchema()

/** Complete `LibrarySpec` for the Shots Email OpenUI library. */
export const shotsEmailOpenUiLibrarySpec: LibrarySpec = {
  ...rawEmailSpec,
  schema: shotsEmailOpenUiJsonSchema,
}

export const EMAIL_OPENUI_EXAMPLES = [
  `root = EmailDoc("Introducing faster release workflows in v2.4", "Cut launch prep time with automated screenshot packs and one-click approvals.", [intro, highlights, cta], "Release Update")
intro = EmailSection([h1, p1])
h1 = EmailHeading("Ship launch updates in minutes", "lg")
p1 = EmailParagraph("This release streamlines how your team turns shipped features into branded visuals, changelog updates, and scheduled social posts.")
highlights = EmailHighlightList([hi1, hi2])
hi1 = EmailHighlightItem("Instant release packs", "Generate matched screenshots and channel copy from a single release note.")
hi2 = EmailHighlightItem("One-click approval trails", "Review and approve every channel draft with full audit history.")
cta = EmailButton("Read the full changelog", "https://example.com/changelog")`,
]

let cachedEmailPrompt: string | null = null

/** Build the system prompt for generating release broadcast emails in OpenUI Lang. */
export function buildShotsEmailOpenUiSystemPrompt(): string {
  if (cachedEmailPrompt) return cachedEmailPrompt
  cachedEmailPrompt = generateSystemPrompt({
    library: shotsEmailOpenUiLibrarySpec,
    promptOptions: {
      additionalRules: [
        'Output ONLY valid OpenUI Lang with `root = EmailDoc(...)` on line 1. Do not wrap in markdown fences or add conversational prose.',
        'Ground every claim and metric strictly in the user brief and workspace product context.',
        'Never invent URLs; if no URL is provided in the brief, omit EmailButton.',
      ],
      bindings: false,
      builtinFunctions: false,
      examples: EMAIL_OPENUI_EXAMPLES,
      inlineMode: false,
      preamble:
        'You design crisp, email-client-safe product release announcements for Shots using OpenUI Lang (library shots-email@1.0.0).',
      toolCalls: false,
    },
  })
  return cachedEmailPrompt
}

/** Structured fields extracted from a valid `EmailDoc` OpenUI program for BroadcastComposer. */
export type ExtractedBroadcastDraft = {
  bodyMarkdown: string
  ctaLabel?: string
  ctaUrl?: string
  eyebrow?: string
  preview: string
  subject: string
}

function collectNodeBlocks(
  node: ElementNode,
  markdownParts: string[],
  cta: { label?: string; url?: string }
): void {
  const props = node.props ?? {}
  switch (node.typeName) {
    case 'EmailDoc':
    case 'EmailSection': {
      const children = Array.isArray(props.children) ? props.children : []
      for (const child of children) {
        if (child && typeof child === 'object' && 'typeName' in child) {
          collectNodeBlocks(child as ElementNode, markdownParts, cta)
        }
      }
      break
    }
    case 'EmailHeading': {
      const text = typeof props.text === 'string' ? props.text.trim() : ''
      if (text) markdownParts.push(`## ${text}`)
      break
    }
    case 'EmailParagraph': {
      const text = typeof props.text === 'string' ? props.text.trim() : ''
      if (text) markdownParts.push(text)
      break
    }
    case 'EmailHighlightList': {
      const items = Array.isArray(props.items) ? props.items : []
      const bullets: string[] = []
      for (const item of items) {
        if (item && typeof item === 'object' && 'props' in item) {
          const ip = (item as ElementNode).props ?? {}
          const title = typeof ip.title === 'string' ? ip.title.trim() : ''
          const detail = typeof ip.detail === 'string' ? ip.detail.trim() : ''
          if (title && detail) bullets.push(`- ${title}: ${detail}`)
          else if (title || detail) bullets.push(`- ${title || detail}`)
        }
      }
      if (bullets.length > 0) markdownParts.push(bullets.join('\n'))
      break
    }
    case 'EmailMetricStrip': {
      const metrics = Array.isArray(props.metrics) ? props.metrics : []
      const pairs: string[] = []
      for (const metric of metrics) {
        if (metric && typeof metric === 'object' && 'props' in metric) {
          const mp = (metric as ElementNode).props ?? {}
          const label = typeof mp.label === 'string' ? mp.label.trim() : ''
          const value = typeof mp.value === 'string' ? mp.value.trim() : ''
          if (label && value) pairs.push(`${label}: ${value}`)
        }
      }
      if (pairs.length > 0) markdownParts.push(pairs.join(' · '))
      break
    }
    case 'EmailCallout': {
      const title = typeof props.title === 'string' ? props.title.trim() : ''
      const body = typeof props.body === 'string' ? props.body.trim() : ''
      if (title && body) markdownParts.push(`${title} — ${body}`)
      else if (title || body) markdownParts.push(title || body)
      break
    }
    case 'EmailButton': {
      const safeHref = safeExternalHttpUrl(props.href, { requireHttps: true })
      const label = typeof props.label === 'string' ? props.label.trim() : ''
      if (!cta.url && safeHref) {
        cta.url = safeHref
        if (label) cta.label = label
      }
      break
    }
    default:
      break
  }
}

/**
 * Extracts `BroadcastComposer` fields (subject, preview, markdown body, CTA)
 * from a parsed Shots Email OpenUI program. Returns null if no `EmailDoc` root exists.
 */
export function extractBroadcastDraftFromEmailOpenUi(
  programOrRoot: string | ElementNode
): ExtractedBroadcastDraft | null {
  const root =
    typeof programOrRoot === 'string'
      ? validateOpenUiProgram(programOrRoot, shotsEmailOpenUiJsonSchema, 'EmailDoc').result.root
      : programOrRoot
  if (!root || root.typeName !== 'EmailDoc') return null
  const props = root.props ?? {}
  const subject = typeof props.subject === 'string' ? props.subject.trim() : ''
  const preview = typeof props.preview === 'string' ? props.preview.trim() : ''
  const eyebrow = typeof props.eyebrow === 'string' ? props.eyebrow.trim() : undefined
  if (!subject) return null
  const markdownParts: string[] = []
  const cta: { label?: string; url?: string } = {}
  collectNodeBlocks(root, markdownParts, cta)
  const bodyMarkdown = markdownParts.join('\n\n').trim() || preview
  return {
    bodyMarkdown: bodyMarkdown.slice(0, 4_000),
    ...(cta.label ? { ctaLabel: cta.label.slice(0, 80) } : {}),
    ...(cta.url ? { ctaUrl: cta.url } : {}),
    ...(eyebrow ? { eyebrow } : {}),
    preview,
    subject: subject.slice(0, 140),
  }
}
