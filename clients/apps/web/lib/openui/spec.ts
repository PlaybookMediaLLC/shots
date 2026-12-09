import {
  action,
  createLibrary,
  defineAction,
  defineComponent,
  defineFunction,
  tagSchemaId,
  type ComponentGroup,
  type LibraryJSONSchema,
  type LibrarySpec,
  type ToolSpec,
} from '@openuidev/lang-core'
import { reactive } from '@openuidev/lang-core/runtime'
import { z } from 'zod/v4'

/**
 * Canonical framework-agnostic Shots OpenUI component library specification.
 *
 * Kept free of React component imports so server routes, prompt builders,
 * parsers, and Autofix validators share the exact same Zod v4 schemas,
 * positional argument order, actions, and custom functions as the lazy-loaded
 * React renderer (`components/openui/library.tsx`).
 */

/** Public identifier attached to stored OpenUI messages for schema evolution. */
export const SHOTS_OPENUI_LIBRARY_ID = 'shots@1.0.0'

// --------------------------------------------------------------- Shared enums

export const openUiToneSchema = z.enum(['default', 'accent', 'success', 'warning', 'danger'])
tagSchemaId(openUiToneSchema, 'Tone')

export const openUiBadgeToneSchema = z.enum(['neutral', 'blue', 'green', 'yellow', 'red'])
tagSchemaId(openUiBadgeToneSchema, 'BadgeTone')

export const openUiWorkKindSchema = z.enum([
  'screenshot',
  'canvas',
  'post',
  'campaign',
  'release',
])
tagSchemaId(openUiWorkKindSchema, 'WorkKind')

export const openUiTimelineStatusSchema = z.enum([
  'done',
  'scheduled',
  'warning',
  'failed',
  'draft',
])
tagSchemaId(openUiTimelineStatusSchema, 'TimelineStatus')

// ------------------------------------------------------------- Custom actions

export const navigateAction = defineAction({
  description: 'Navigate to an internal Shots app route (must start with "/", e.g. "/campaigns").',
  name: 'Navigate',
  params: z.object({
    href: z.string(),
  }),
})

export const copyTextAction = defineAction({
  description: 'Copy plain text (such as post copy, release notes, or a hex code) to the clipboard.',
  name: 'CopyText',
  params: z.object({
    text: z.string(),
    label: z.string().optional(),
  }),
})

export const prefillAssistantAction = defineAction({
  description: 'Prefill the Shots assistant composer with a follow-up prompt ready to review.',
  name: 'PrefillAssistant',
  params: z.object({
    prompt: z.string(),
  }),
})

export const shotsOpenUiActions = [
  navigateAction,
  copyTextAction,
  prefillAssistantAction,
] as const

// ----------------------------------------------------------- Custom functions

export const formatPercentFunction = defineFunction({
  description: 'Format a ratio part / total as a rounded percentage string like "75%".',
  fn: ({ part, total }) => {
    if (!Number.isFinite(part) || !Number.isFinite(total) || total <= 0) return '0%'
    return `${Math.round((part / total) * 100)}%`
  },
  name: 'FormatPercent',
  params: z.object({
    part: z.number(),
    total: z.number(),
  }),
  returns: z.string(),
})

export const statusToneFunction = defineFunction({
  description:
    'Map a Shots status label (Published, Scheduled, Failed, Overdue, Draft, Approved) to a BadgeTone.',
  fn: ({ status }) => {
    const normalized = status.trim().toLowerCase()
    if (
      normalized === 'published' ||
      normalized === 'delivered' ||
      normalized === 'approved' ||
      normalized === 'sent' ||
      normalized === 'done' ||
      normalized === 'active'
    ) {
      return 'green'
    }
    if (normalized === 'scheduled' || normalized === 'queued' || normalized === 'in_review') {
      return 'blue'
    }
    if (normalized === 'overdue' || normalized === 'needs check' || normalized === 'warning') {
      return 'yellow'
    }
    if (normalized === 'failed' || normalized === 'rejected' || normalized === 'error') {
      return 'red'
    }
    return 'neutral'
  },
  name: 'StatusTone',
  params: z.object({
    status: z.string(),
  }),
  returns: openUiBadgeToneSchema,
})

export const shotsOpenUiFunctions = [formatPercentFunction, statusToneFunction] as const

// --------------------------------------------------------- Leaf spec schemas

const noop = null

export const headingSpec = defineComponent({
  component: noop,
  description: 'Section heading inside a generated view.',
  name: 'Heading',
  props: z.object({
    text: z.string(),
    level: z.enum(['h2', 'h3', 'h4']).optional(),
  }),
})

export const textBlockSpec = defineComponent({
  component: noop,
  description: 'Short readable paragraph or supporting note.',
  name: 'TextBlock',
  props: z.object({
    text: z.string(),
    tone: z.enum(['default', 'muted', 'strong']).optional(),
    size: z.enum(['sm', 'md']).optional(),
  }),
})

export const badgeSpec = defineComponent({
  component: noop,
  description: 'Compact status or category pill.',
  name: 'Badge',
  props: z.object({
    label: z.string(),
    tone: openUiBadgeToneSchema.optional(),
  }),
})

export const tagListSpec = defineComponent({
  component: noop,
  description: 'Horizontal wrapping list of compact labels or keywords.',
  name: 'TagList',
  props: z.object({
    tags: z.array(z.string()),
  }),
})

export const calloutSpec = defineComponent({
  component: noop,
  description: 'Highlighted notice for blockers, launch readiness warnings, or confirmations.',
  name: 'Callout',
  props: z.object({
    variant: z.enum(['info', 'success', 'warning', 'danger']),
    title: z.string(),
    description: z.string().optional(),
  }),
})

export const separatorSpec = defineComponent({
  component: noop,
  description: 'Subtle horizontal hairline divider between sections.',
  name: 'Separator',
  props: z.object({}),
})

export const metricCardSpec = defineComponent({
  component: noop,
  description: 'Single KPI metric tile with value and optional trend delta.',
  name: 'MetricCard',
  props: z.object({
    label: z.string(),
    value: z.string(),
    delta: z.string().optional(),
    trend: z.enum(['up', 'down', 'flat']).optional(),
    hint: z.string().optional(),
  }),
})

export const metricRowSpec = defineComponent({
  component: noop,
  description: 'Responsive row of 2 to 4 MetricCard items.',
  name: 'MetricRow',
  props: z.object({
    metrics: z.array(metricCardSpec.ref),
  }),
})

export const chartDatumSpec = defineComponent({
  component: noop,
  description: 'Single labeled numeric datum for BarChart or LineChart.',
  name: 'ChartDatum',
  props: z.object({
    label: z.string(),
    value: z.number(),
    note: z.string().optional(),
  }),
})

export const barChartSpec = defineComponent({
  component: noop,
  description: 'Compare numeric quantities across channels, campaigns, or categories.',
  name: 'BarChart',
  props: z.object({
    title: z.string(),
    items: z.array(chartDatumSpec.ref),
    unit: z.string().optional(),
    orientation: z.enum(['horizontal', 'vertical']).optional(),
  }),
})

export const lineChartSpec = defineComponent({
  component: noop,
  description: 'Display an ordered metric trend over time.',
  name: 'LineChart',
  props: z.object({
    title: z.string(),
    points: z.array(chartDatumSpec.ref),
    unit: z.string().optional(),
  }),
})

export const progressBarSpec = defineComponent({
  component: noop,
  description: 'Visual progress bar for completion, quota usage, or launch readiness.',
  name: 'ProgressBar',
  props: z.object({
    label: z.string(),
    value: z.number(),
    max: z.number().optional(),
    tone: openUiToneSchema.optional(),
    caption: z.string().optional(),
  }),
})

export const dataTableSpec = defineComponent({
  component: noop,
  description: 'Structured table for comparing campaigns, posts, channels, or release items.',
  name: 'DataTable',
  props: z.object({
    columns: z.array(z.string()),
    rows: z.array(z.array(z.string())),
    caption: z.string().optional(),
    emptyText: z.string().optional(),
  }),
})

export const keyValueItemSpec = defineComponent({
  component: noop,
  description: 'Single label/value detail pair inside KeyValueList.',
  name: 'KeyValueItem',
  props: z.object({
    label: z.string(),
    value: z.string(),
    tone: openUiBadgeToneSchema.optional(),
  }),
})

export const keyValueListSpec = defineComponent({
  component: noop,
  description: 'Compact key-value summary list for brand, product, or release metadata.',
  name: 'KeyValueList',
  props: z.object({
    items: z.array(keyValueItemSpec.ref),
  }),
})

export const workItemCardSpec = defineComponent({
  component: noop,
  description:
    'Interactive Shots artifact card (screenshot, canvas, post, campaign, release) with status badge and optional link or action.',
  name: 'WorkItemCard',
  props: z.object({
    title: z.string(),
    kind: openUiWorkKindSchema,
    status: z.string().optional(),
    meta: z.string().optional(),
    href: z.string().optional(),
    action: action().optional(),
  }),
})

export const checklistItemSpec = defineComponent({
  component: noop,
  description: 'Interactive checkable item inside a Checklist; binds optionally to a $boolean.',
  name: 'ChecklistItem',
  props: z.object({
    id: z.string(),
    label: z.string(),
    checked: reactive(z.boolean().optional()),
    note: z.string().optional(),
  }),
})

export const checklistSpec = defineComponent({
  component: noop,
  description: 'Interactive launch-readiness or review checklist with checkable steps.',
  name: 'Checklist',
  props: z.object({
    title: z.string().optional(),
    items: z.array(checklistItemSpec.ref),
  }),
})

export const brandSwatchSpec = defineComponent({
  component: noop,
  description: 'Single color swatch with hex value and click-to-copy.',
  name: 'BrandSwatch',
  props: z.object({
    name: z.string(),
    hex: z.string(),
    role: z.string().optional(),
  }),
})

export const brandSwatchRowSpec = defineComponent({
  component: noop,
  description: 'Horizontal palette strip of BrandSwatch tiles from a workspace brand kit.',
  name: 'BrandSwatchRow',
  props: z.object({
    swatches: z.array(brandSwatchSpec.ref),
  }),
})

export const timelineItemSpec = defineComponent({
  component: noop,
  description: 'Single chronological event inside a Timeline.',
  name: 'TimelineItem',
  props: z.object({
    title: z.string(),
    time: z.string(),
    status: openUiTimelineStatusSchema.optional(),
    detail: z.string().optional(),
    href: z.string().optional(),
  }),
})

export const timelineSpec = defineComponent({
  component: noop,
  description: 'Chronological schedule or activity list for posts, deliveries, and releases.',
  name: 'Timeline',
  props: z.object({
    items: z.array(timelineItemSpec.ref),
  }),
})

export const buttonSpec = defineComponent({
  component: noop,
  description: 'Clickable action button wired to @ToAssistant, @Navigate, @CopyText, @Set, or @Run.',
  name: 'Button',
  props: z.object({
    label: z.string(),
    action: action().optional(),
    variant: z.enum(['default', 'secondary', 'outline', 'ghost', 'destructive']).optional(),
  }),
})

export const buttonGroupSpec = defineComponent({
  component: noop,
  description: 'Compact horizontal row of related Button actions.',
  name: 'ButtonGroup',
  props: z.object({
    buttons: z.array(buttonSpec.ref),
  }),
})

export const textInputSpec = defineComponent({
  component: noop,
  description: 'Single-line text input with reactive $variable support.',
  name: 'TextInput',
  props: z.object({
    name: z.string(),
    label: z.string().optional(),
    placeholder: z.string().optional(),
    value: reactive(z.string().optional()),
  }),
})

export const textAreaInputSpec = defineComponent({
  component: noop,
  description: 'Multi-line text area with reactive $variable support.',
  name: 'TextAreaInput',
  props: z.object({
    name: z.string(),
    label: z.string().optional(),
    placeholder: z.string().optional(),
    value: reactive(z.string().optional()),
  }),
})

export const selectOptionSpec = defineComponent({
  component: noop,
  description: 'Option inside a SelectInput dropdown.',
  name: 'SelectOption',
  props: z.object({
    value: z.string(),
    label: z.string(),
  }),
})

export const selectInputSpec = defineComponent({
  component: noop,
  description: 'Dropdown selector bound to a reactive $variable for client-side filtering or forms.',
  name: 'SelectInput',
  props: z.object({
    name: z.string(),
    options: z.array(selectOptionSpec.ref),
    label: z.string().optional(),
    placeholder: z.string().optional(),
    value: reactive(z.string().optional()),
  }),
})

export const switchInputSpec = defineComponent({
  component: noop,
  description: 'Boolean toggle switch bound to a reactive $variable.',
  name: 'SwitchInput',
  props: z.object({
    name: z.string(),
    label: z.string(),
    checked: reactive(z.boolean().optional()),
  }),
})

// ------------------------------------------------------ Container spec schemas

const leafContentUnion = z.union([
  headingSpec.ref,
  textBlockSpec.ref,
  badgeSpec.ref,
  tagListSpec.ref,
  calloutSpec.ref,
  separatorSpec.ref,
  metricCardSpec.ref,
  metricRowSpec.ref,
  barChartSpec.ref,
  lineChartSpec.ref,
  progressBarSpec.ref,
  dataTableSpec.ref,
  keyValueListSpec.ref,
  workItemCardSpec.ref,
  checklistSpec.ref,
  brandSwatchRowSpec.ref,
  timelineSpec.ref,
  buttonSpec.ref,
  buttonGroupSpec.ref,
  textInputSpec.ref,
  textAreaInputSpec.ref,
  selectInputSpec.ref,
  switchInputSpec.ref,
])

export const tabItemSpec = defineComponent({
  component: noop,
  description: 'One tab pane inside Tabs.',
  name: 'TabItem',
  props: z.object({
    value: z.string(),
    label: z.string(),
    children: z.array(leafContentUnion),
  }),
})

export const tabsSpec = defineComponent({
  component: noop,
  description: 'Tabbed container for organizing views (e.g. Overview, Schedule, Checklist).',
  name: 'Tabs',
  props: z.object({
    items: z.array(tabItemSpec.ref),
    defaultValue: z.string().optional(),
    value: reactive(z.string().optional()),
  }),
})

export const accordionItemSpec = defineComponent({
  component: noop,
  description: 'One collapsible section inside an Accordion.',
  name: 'AccordionItem',
  props: z.object({
    value: z.string(),
    title: z.string(),
    children: z.array(leafContentUnion),
  }),
})

export const accordionSpec = defineComponent({
  component: noop,
  description: 'Collapsible list of detailed sections.',
  name: 'Accordion',
  props: z.object({
    items: z.array(accordionItemSpec.ref),
  }),
})

export const gridSpec = defineComponent({
  component: noop,
  description: 'Responsive 2- or 3-column grid layout.',
  name: 'Grid',
  props: z.object({
    children: z.array(leafContentUnion),
    columns: z.enum(['2', '3', 'auto']).optional(),
  }),
})

const cardChildUnion = z.union([
  leafContentUnion,
  gridSpec.ref,
  tabsSpec.ref,
  accordionSpec.ref,
])

export const cardSpec = defineComponent({
  component: noop,
  description: 'Framed Shots card container with optional title, subtitle, badge, and accent tone.',
  name: 'Card',
  props: z.object({
    children: z.array(cardChildUnion),
    title: z.string().optional(),
    subtitle: z.string().optional(),
    badge: z.string().optional(),
    tone: openUiToneSchema.optional(),
  }),
})

const stackChildUnion = z.union([
  cardSpec.ref,
  gridSpec.ref,
  tabsSpec.ref,
  accordionSpec.ref,
  leafContentUnion,
])

export const stackSpec = defineComponent({
  component: noop,
  description: 'Root flex layout container for every Shots OpenUI interface.',
  name: 'Stack',
  props: z.object({
    children: z.array(stackChildUnion),
    direction: z.enum(['column', 'row']).optional(),
    gap: z.enum(['sm', 'md', 'lg']).optional(),
    wrap: z.boolean().optional(),
  }),
})

export const shotsOpenUiComponentGroups: ComponentGroup[] = [
  {
    components: ['Stack', 'Card', 'Grid', 'Tabs', 'TabItem', 'Accordion', 'AccordionItem', 'Separator'],
    name: 'Layout',
    notes: [
      '- Always define `root = Stack([...])` on line 1 so the shell streams immediately.',
      '- Define each child component on its own top-level line for progressive streaming.',
      '- Keep layouts crisp and scannable for a 360px–560px assistant panel.',
    ],
  },
  {
    components: ['Heading', 'TextBlock', 'Callout', 'Badge', 'TagList'],
    name: 'Typography & Feedback',
    notes: [
      '- Use Callout("warning" | "danger", title, description) to lead with broken, failed, or blocked items.',
    ],
  },
  {
    components: [
      'MetricRow',
      'MetricCard',
      'BarChart',
      'LineChart',
      'ChartDatum',
      'ProgressBar',
      'DataTable',
      'KeyValueList',
      'KeyValueItem',
    ],
    name: 'Metrics & Visualization',
    notes: [
      '- Use MetricRow([MetricCard(...)]) for top-line KPIs (2–4 tiles).',
      '- Use BarChart for comparisons across channels/campaigns and LineChart for trends over time.',
      '- Use DataTable when comparing 3+ rows across shared columns.',
    ],
  },
  {
    components: [
      'WorkItemCard',
      'Timeline',
      'TimelineItem',
      'Checklist',
      'ChecklistItem',
      'BrandSwatchRow',
      'BrandSwatch',
    ],
    name: 'Shots Workspace',
    notes: [
      '- Only pass internal app paths returned by tools into WorkItemCard href, TimelineItem href, or @Navigate(href).',
      '- Use Checklist with $boolean variables when offering actionable launch-readiness steps.',
    ],
  },
  {
    components: [
      'ButtonGroup',
      'Button',
      'TextInput',
      'TextAreaInput',
      'SelectInput',
      'SelectOption',
      'SwitchInput',
    ],
    name: 'Interactive Controls',
    notes: [
      '- Use @ToAssistant("...") for follow-up asks, @Navigate("/path") for internal routes, and @CopyText("...") to copy copy/codes.',
      '- Bind SelectInput, SwitchInput, or TextInput to $variables for instant client-side filtering without another model call.',
    ],
  },
]

const shotsOpenUiCoreLibrary = createLibrary({
  actions: [...shotsOpenUiActions],
  componentGroups: shotsOpenUiComponentGroups,
  components: [
    stackSpec,
    cardSpec,
    gridSpec,
    tabsSpec,
    tabItemSpec,
    accordionSpec,
    accordionItemSpec,
    separatorSpec,
    headingSpec,
    textBlockSpec,
    calloutSpec,
    badgeSpec,
    tagListSpec,
    metricRowSpec,
    metricCardSpec,
    barChartSpec,
    lineChartSpec,
    chartDatumSpec,
    progressBarSpec,
    dataTableSpec,
    keyValueListSpec,
    keyValueItemSpec,
    workItemCardSpec,
    timelineSpec,
    timelineItemSpec,
    checklistSpec,
    checklistItemSpec,
    brandSwatchRowSpec,
    brandSwatchSpec,
    buttonGroupSpec,
    buttonSpec,
    textInputSpec,
    textAreaInputSpec,
    selectInputSpec,
    selectOptionSpec,
    switchInputSpec,
  ],
  functions: [...shotsOpenUiFunctions],
  id: SHOTS_OPENUI_LIBRARY_ID,
  root: 'Stack',
})

/** Complete serialized `LibrarySpec` consumed by `generateSystemPrompt(...)` and OpenUI Gateway/Autofix. */
const rawSpec = shotsOpenUiCoreLibrary.toSpec()

/** JSON Schema for the Shots OpenUI library (feeds `createParser` / validation). */
export const shotsOpenUiJsonSchema: LibraryJSONSchema =
  (rawSpec as LibrarySpec).schema ?? shotsOpenUiCoreLibrary.toJSONSchema()

/** Complete serialized `LibrarySpec` consumed by `generateSystemPrompt(...)` and OpenUI Gateway/Autofix. */
export const shotsOpenUiLibrarySpec: LibrarySpec = {
  ...rawSpec,
  schema: shotsOpenUiJsonSchema,
}

/**
 * Read-only workspace tools exposed to OpenUI `Query(...)` statements via
 * `useShotsOpenUiToolProvider()` (backed by authenticated tRPC queries).
 */
export const shotsOpenUiToolSpecs: ToolSpec[] = [
  {
    annotations: { destructiveHint: false, readOnlyHint: true },
    description: 'Fetch live workspace readiness summary, brand kits, surfaces, and campaigns.',
    inputSchema: { properties: {}, type: 'object' },
    name: 'workspace_readiness',
    outputSchema: {
      properties: {
        brandKits: { type: 'array' },
        campaigns: { type: 'array' },
        hasAiProviderKey: { type: 'boolean' },
        surfaces: { type: 'array' },
      },
      type: 'object',
    },
  },
  {
    annotations: { destructiveHint: false, readOnlyHint: true },
    description: 'Fetch live workspace campaigns with id, name, and internal href.',
    inputSchema: { properties: {}, type: 'object' },
    name: 'list_campaigns',
    outputSchema: {
      properties: {
        campaigns: { type: 'array' },
      },
      type: 'object',
    },
  },
  {
    annotations: { destructiveHint: false, readOnlyHint: true },
    description: 'Fetch current workspace billing plan and monthly AI credit balance.',
    inputSchema: { properties: {}, type: 'object' },
    name: 'billing_summary',
    outputSchema: {
      properties: {
        creditsLeft: { type: 'number' },
        creditsTotal: { type: 'number' },
        paid: { type: 'boolean' },
        plan: { type: 'string' },
      },
      type: 'object',
    },
  },
]
