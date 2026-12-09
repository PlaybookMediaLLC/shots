'use client'

import { useId, useState } from 'react'
import {
  createLibrary,
  defineComponent,
  isReactiveAssign,
  useIsStreaming,
  useStateField,
  useTriggerAction,
  type ComponentRenderProps,
} from '@openuidev/react-lang'
import { ArrowDownRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowDownRight'
import { ArrowRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowRight'
import { ArrowUpRightIcon } from '@phosphor-icons/react/dist/ssr/ArrowUpRight'
import { CheckCircleIcon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import { ClockIcon } from '@phosphor-icons/react/dist/ssr/Clock'
import { CopyIcon } from '@phosphor-icons/react/dist/ssr/Copy'
import { InfoIcon } from '@phosphor-icons/react/dist/ssr/Info'
import { WarningCircleIcon } from '@phosphor-icons/react/dist/ssr/WarningCircle'
import { WarningIcon } from '@phosphor-icons/react/dist/ssr/Warning'
import { toast } from 'sonner'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { internalHref } from '@/lib/assistant/page-context'
import {
  accordionItemSpec,
  accordionSpec,
  badgeSpec,
  barChartSpec,
  brandSwatchRowSpec,
  brandSwatchSpec,
  buttonGroupSpec,
  buttonSpec,
  calloutSpec,
  cardSpec,
  chartDatumSpec,
  checklistItemSpec,
  checklistSpec,
  dataTableSpec,
  gridSpec,
  headingSpec,
  keyValueItemSpec,
  keyValueListSpec,
  lineChartSpec,
  metricCardSpec,
  metricRowSpec,
  progressBarSpec,
  selectInputSpec,
  selectOptionSpec,
  separatorSpec,
  SHOTS_OPENUI_LIBRARY_ID,
  shotsOpenUiActions,
  shotsOpenUiComponentGroups,
  shotsOpenUiFunctions,
  stackSpec,
  statusToneFunction,
  switchInputSpec,
  tabItemSpec,
  tabsSpec,
  tagListSpec,
  textAreaInputSpec,
  textBlockSpec,
  textInputSpec,
  timelineItemSpec,
  timelineSpec,
  workItemCardSpec,
} from '@/lib/openui/spec'
import { cn } from '@/lib/utils'
import { OpenUiBarChart, OpenUiLineChart, type OpenUiChartPoint } from './charts'

/**
 * Lazy-loaded Shots OpenUI React component library.
 *
 * Every component binds the exact Zod v4 schema from `lib/openui/spec.ts` to
 * Shots' canonical `components/ui/*` primitives, enforcing Shots' design
 * tokens, accessibility, and ESLint UI-primitive boundaries.
 */

const BADGE_TONE_CLASSES: Record<string, string> = {
  blue: 'border-sky-500/20 bg-sky-500/10 text-sky-700 dark:text-sky-300',
  green: 'border-emerald-500/20 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
  neutral: 'border-foreground/10 bg-foreground/[0.06] text-foreground/80',
  red: 'border-destructive/25 bg-destructive/10 text-destructive',
  yellow: 'border-amber-500/25 bg-amber-500/10 text-amber-700 dark:text-amber-300',
}

const CARD_TONE_CLASSES: Record<string, string> = {
  accent: 'border-primary/25 bg-primary/[0.03]',
  danger: 'border-destructive/30 bg-destructive/[0.04]',
  default: 'border-foreground/10 bg-background',
  success: 'border-emerald-500/25 bg-emerald-500/[0.04]',
  warning: 'border-amber-500/25 bg-amber-500/[0.04]',
}

const PROGRESS_TONE_CLASSES: Record<string, string> = {
  accent: 'bg-primary',
  danger: 'bg-destructive',
  default: 'bg-foreground/80',
  success: 'bg-emerald-500',
  warning: 'bg-amber-500',
}

const HEX_COLOR_RE = /^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/

function readSubProps(node: unknown): Record<string, unknown> | null {
  if (!node || typeof node !== 'object') return null
  const record = node as { props?: unknown }
  if (!record.props || typeof record.props !== 'object') return null
  return record.props as Record<string, unknown>
}

function extractChartPoints(items: readonly unknown[] | undefined): OpenUiChartPoint[] {
  if (!Array.isArray(items)) return []
  const out: OpenUiChartPoint[] = []
  for (const item of items) {
    const props = readSubProps(item)
    if (!props) continue
    const label = typeof props.label === 'string' ? props.label : ''
    const value = typeof props.value === 'number' ? props.value : Number(props.value)
    const note = typeof props.note === 'string' ? props.note : undefined
    if (label && Number.isFinite(value)) out.push({ label, note, value })
  }
  return out
}

// --------------------------------------------------------- Typography & Status

const Heading = defineComponent({
  component: ({ props }) => {
    const level = props.level ?? 'h3'
    if (level === 'h2') {
      return <h2 className="text-sm font-semibold tracking-tight text-foreground">{props.text}</h2>
    }
    if (level === 'h4') {
      return <h4 className="text-xs font-semibold text-foreground">{props.text}</h4>
    }
    return <h3 className="text-[0.84375rem] font-semibold tracking-tight text-foreground">{props.text}</h3>
  },
  description: headingSpec.description,
  name: headingSpec.name,
  props: headingSpec.props,
})

const TextBlock = defineComponent({
  component: ({ props }) => (
    <p
      className={cn(
        'leading-relaxed',
        props.size === 'sm' ? 'text-xs' : 'text-[0.8125rem]',
        props.tone === 'muted'
          ? 'text-muted-foreground'
          : props.tone === 'strong'
            ? 'font-medium text-foreground'
            : 'text-foreground/90'
      )}
    >
      {props.text}
    </p>
  ),
  description: textBlockSpec.description,
  name: textBlockSpec.name,
  props: textBlockSpec.props,
})

const BadgeComp = defineComponent({
  component: ({ props }) => (
    <Badge
      className={cn(
        'border text-[0.6875rem] font-medium',
        BADGE_TONE_CLASSES[props.tone ?? 'neutral'] ?? BADGE_TONE_CLASSES.neutral
      )}
      variant="outline"
    >
      {props.label}
    </Badge>
  ),
  description: badgeSpec.description,
  name: badgeSpec.name,
  props: badgeSpec.props,
})

const TagList = defineComponent({
  component: ({ props }) => {
    const tags = Array.isArray(props.tags) ? props.tags : []
    return (
      <div className="flex flex-wrap gap-1.5">
        {tags.map((tag, index) => (
          <Badge
            className="border border-foreground/10 bg-foreground/[0.04] text-[0.6875rem] font-normal text-foreground/80"
            key={`${tag}-${index}`}
            variant="outline"
          >
            {tag}
          </Badge>
        ))}
      </div>
    )
  },
  description: tagListSpec.description,
  name: tagListSpec.name,
  props: tagListSpec.props,
})

const Callout = defineComponent({
  component: ({ props }) => {
    const variant = props.variant
    const Icon =
      variant === 'danger'
        ? WarningCircleIcon
        : variant === 'warning'
          ? WarningIcon
          : variant === 'success'
            ? CheckCircleIcon
            : InfoIcon
    const toneClass =
      variant === 'danger'
        ? 'border-destructive/30 bg-destructive/[0.07] text-destructive'
        : variant === 'warning'
          ? 'border-amber-500/30 bg-amber-500/[0.08] text-amber-800 dark:text-amber-300'
          : variant === 'success'
            ? 'border-emerald-500/30 bg-emerald-500/[0.08] text-emerald-800 dark:text-emerald-300'
            : 'border-sky-500/25 bg-sky-500/[0.07] text-sky-800 dark:text-sky-300'
    return (
      <Alert className={cn('px-3 py-2.5 text-xs', toneClass)}>
        <Icon aria-hidden="true" className="size-4" />
        <AlertTitle className="text-xs font-semibold">{props.title}</AlertTitle>
        {props.description ? (
          <AlertDescription className="text-xs text-current/85">{props.description}</AlertDescription>
        ) : null}
      </Alert>
    )
  },
  description: calloutSpec.description,
  name: calloutSpec.name,
  props: calloutSpec.props,
})

const SeparatorComp = defineComponent({
  component: () => <Separator className="my-0.5 bg-foreground/10" />,
  description: separatorSpec.description,
  name: separatorSpec.name,
  props: separatorSpec.props,
})

// ------------------------------------------------------ Metrics & Data Visuals

const MetricCard = defineComponent({
  component: ({ props }) => (
    <div className="flex min-w-0 flex-col justify-between gap-1 rounded-lg border border-foreground/10 bg-background px-2.5 py-2">
      <span className="truncate text-[0.6875rem] font-medium text-muted-foreground">
        {props.label}
      </span>
      <div className="flex items-baseline justify-between gap-1.5">
        <span className="text-base font-semibold tracking-tight text-foreground tabular-nums">
          {props.value}
        </span>
        {props.delta ? (
          <span
            className={cn(
              'inline-flex items-center gap-0.5 text-[0.6875rem] font-medium tabular-nums',
              props.trend === 'up'
                ? 'text-emerald-600 dark:text-emerald-400'
                : props.trend === 'down'
                  ? 'text-destructive'
                  : 'text-muted-foreground'
            )}
          >
            {props.trend === 'up' ? (
              <ArrowUpRightIcon aria-hidden="true" className="size-3" />
            ) : props.trend === 'down' ? (
              <ArrowDownRightIcon aria-hidden="true" className="size-3" />
            ) : null}
            {props.delta}
          </span>
        ) : null}
      </div>
      {props.hint ? (
        <span className="truncate text-[0.65625rem] text-muted-foreground">{props.hint}</span>
      ) : null}
    </div>
  ),
  description: metricCardSpec.description,
  name: metricCardSpec.name,
  props: metricCardSpec.props,
})

const MetricRow = defineComponent({
  component: ({ props, renderNode }) => {
    const metrics = Array.isArray(props.metrics) ? props.metrics : []
    return (
      <div
        className={cn(
          'grid gap-2',
          metrics.length <= 2 ? 'grid-cols-2' : 'grid-cols-2 sm:grid-cols-3'
        )}
      >
        {renderNode(metrics)}
      </div>
    )
  },
  description: metricRowSpec.description,
  name: metricRowSpec.name,
  props: metricRowSpec.props,
})

const ChartDatum = defineComponent({
  component: () => null,
  description: chartDatumSpec.description,
  name: chartDatumSpec.name,
  props: chartDatumSpec.props,
})

const BarChart = defineComponent({
  component: ({ props }) => (
    <OpenUiBarChart
      items={extractChartPoints(props.items)}
      orientation={props.orientation}
      title={props.title}
      unit={props.unit}
    />
  ),
  description: barChartSpec.description,
  name: barChartSpec.name,
  props: barChartSpec.props,
})

const LineChart = defineComponent({
  component: ({ props }) => (
    <OpenUiLineChart
      points={extractChartPoints(props.points)}
      title={props.title}
      unit={props.unit}
    />
  ),
  description: lineChartSpec.description,
  name: lineChartSpec.name,
  props: lineChartSpec.props,
})

const ProgressBar = defineComponent({
  component: ({ props }) => {
    const max =
      typeof props.max === 'number' && Number.isFinite(props.max) && props.max > 0 ? props.max : 100
    const rawValue =
      typeof props.value === 'number' && Number.isFinite(props.value) ? props.value : 0
    const pct = Math.max(0, Math.min(100, Math.round((rawValue / max) * 100)))
    return (
      <div className="space-y-1.5 rounded-lg border border-foreground/10 bg-background px-3 py-2">
        <div className="flex items-baseline justify-between gap-2 text-xs">
          <span className="font-medium text-foreground">{props.label}</span>
          <span className="text-[0.6875rem] font-medium text-muted-foreground tabular-nums">
            {pct}%
          </span>
        </div>
        <div
          aria-valuemax={max}
          aria-valuemin={0}
          aria-valuenow={rawValue}
          className="h-2 w-full overflow-hidden rounded-full bg-foreground/[0.08]"
          role="progressbar"
        >
          <div
            className={cn(
              'h-full rounded-full transition-[width] duration-300',
              PROGRESS_TONE_CLASSES[props.tone ?? 'default'] ?? PROGRESS_TONE_CLASSES.default
            )}
            style={{ width: `${pct}%` }}
          />
        </div>
        {props.caption ? (
          <p className="text-[0.6875rem] text-muted-foreground">{props.caption}</p>
        ) : null}
      </div>
    )
  },
  description: progressBarSpec.description,
  name: progressBarSpec.name,
  props: progressBarSpec.props,
})

const DataTable = defineComponent({
  component: ({ props }) => {
    const columns = Array.isArray(props.columns) ? props.columns : []
    const rows = Array.isArray(props.rows) ? props.rows : []
    return (
      <div className="overflow-x-auto rounded-lg border border-foreground/10 bg-background">
        <Table className="text-xs">
          {props.caption ? (
            <TableCaption className="pb-2 text-[0.6875rem]">{props.caption}</TableCaption>
          ) : null}
          <TableHeader>
            <TableRow className="border-foreground/[0.08]">
              {columns.map((column, idx) => (
                <TableHead
                  className="h-8 px-2.5 text-[0.6875rem] font-medium"
                  key={`${column}-${idx}`}
                >
                  {column}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.length === 0 ? (
              <TableRow>
                <TableCell
                  className="py-4 text-center text-xs text-muted-foreground"
                  colSpan={Math.max(1, columns.length)}
                >
                  {props.emptyText ?? 'No rows to display.'}
                </TableCell>
              </TableRow>
            ) : (
              rows.map((row, rowIdx) => {
                const cells = Array.isArray(row) ? row : []
                return (
                  <TableRow className="border-foreground/[0.06]" key={rowIdx}>
                    {columns.map((_, colIdx) => (
                      <TableCell className="px-2.5 py-2 text-xs" key={colIdx}>
                        {cells[colIdx] ?? ''}
                      </TableCell>
                    ))}
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>
    )
  },
  description: dataTableSpec.description,
  name: dataTableSpec.name,
  props: dataTableSpec.props,
})

const KeyValueItem = defineComponent({
  component: ({ props }) => (
    <div className="flex items-center justify-between gap-3 py-1.5 text-xs">
      <span className="text-muted-foreground">{props.label}</span>
      {props.tone ? (
        <Badge
          className={cn(
            'border text-[0.6875rem]',
            BADGE_TONE_CLASSES[props.tone] ?? BADGE_TONE_CLASSES.neutral
          )}
          variant="outline"
        >
          {props.value}
        </Badge>
      ) : (
        <span className="text-right font-medium text-foreground">{props.value}</span>
      )}
    </div>
  ),
  description: keyValueItemSpec.description,
  name: keyValueItemSpec.name,
  props: keyValueItemSpec.props,
})

const KeyValueList = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="divide-y divide-foreground/[0.06] rounded-lg border border-foreground/10 bg-background px-3 py-1">
      {Array.isArray(props.items) ? renderNode(props.items) : null}
    </div>
  ),
  description: keyValueListSpec.description,
  name: keyValueListSpec.name,
  props: keyValueListSpec.props,
})

// -------------------------------------------------------- Shots Domain Cards

const WORK_KIND_LABELS: Record<string, string> = {
  campaign: 'Campaign',
  canvas: 'Canvas',
  post: 'Post',
  release: 'Release',
  screenshot: 'Visual',
}

function WorkItemCardRenderer({
  props,
}: ComponentRenderProps<{
  action?: Parameters<ReturnType<typeof useTriggerAction>>[2]
  href?: string
  kind: 'screenshot' | 'canvas' | 'post' | 'campaign' | 'release'
  meta?: string
  status?: string
  title: string
}>) {
  const triggerAction = useTriggerAction()
  const streaming = useIsStreaming()
  const safeHref = typeof props.href === 'string' && props.href ? internalHref(props.href) : null

  return (
    <div className="flex items-center justify-between gap-2.5 rounded-lg border border-foreground/10 bg-background px-3 py-2">
      <div className="min-w-0 space-y-0.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="truncate text-xs font-medium text-foreground">{props.title}</span>
          <Badge
            className="border border-foreground/10 bg-foreground/[0.04] px-1.5 py-0 text-[0.625rem] font-normal text-muted-foreground"
            variant="outline"
          >
            {WORK_KIND_LABELS[props.kind] ?? props.kind}
          </Badge>
          {typeof props.status === 'string' && props.status ? (
            <Badge
              className={cn(
                'border px-1.5 py-0 text-[0.625rem]',
                BADGE_TONE_CLASSES[statusToneFunction.fn({ status: props.status }) as string] ??
                  BADGE_TONE_CLASSES.neutral
              )}
              variant="outline"
            >
              {props.status}
            </Badge>
          ) : null}
        </div>
        {props.meta ? (
          <p className="truncate text-[0.6875rem] text-muted-foreground">{props.meta}</p>
        ) : null}
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {props.action ? (
          <Button
            className="h-7 px-2 text-xs"
            disabled={streaming}
            onClick={() => void triggerAction(props.title, undefined, props.action)}
            size="sm"
            type="button"
            variant="outline"
          >
            Run
          </Button>
        ) : null}
        {safeHref ? (
          <SidebarLink
            className="inline-flex h-7 items-center gap-1 rounded-md border border-foreground/10 px-2 text-xs font-medium text-foreground transition-colors hover:bg-foreground/[0.05]"
            href={safeHref}
          >
            Open
            <ArrowRightIcon aria-hidden="true" className="size-3" />
          </SidebarLink>
        ) : null}
      </div>
    </div>
  )
}

const WorkItemCard = defineComponent({
  component: WorkItemCardRenderer,
  description: workItemCardSpec.description,
  name: workItemCardSpec.name,
  props: workItemCardSpec.props,
})

function ChecklistItemRow({
  props,
}: ComponentRenderProps<{
  checked?: unknown
  id: string
  label: string
  note?: string
}>) {
  const streaming = useIsStreaming()
  const reactId = useId()
  const field = useStateField<boolean>(`checklist:${props.id}`, props.checked as boolean | undefined)
  const checked = Boolean(field.value)
  const checkboxId = `openui-check-${reactId}`

  return (
    <div className="flex items-start gap-2.5 py-1.5">
      <Checkbox
        checked={checked}
        className="mt-0.5"
        disabled={streaming}
        id={checkboxId}
        onCheckedChange={(next) => field.setValue(next === true)}
      />
      <div className="min-w-0 space-y-0.5">
        <Label
          className={cn(
            'cursor-pointer text-xs leading-snug font-medium',
            checked ? 'text-muted-foreground line-through' : 'text-foreground'
          )}
          htmlFor={checkboxId}
        >
          {props.label}
        </Label>
        {props.note ? (
          <p className="text-[0.6875rem] text-muted-foreground">{props.note}</p>
        ) : null}
      </div>
    </div>
  )
}

const ChecklistItem = defineComponent({
  component: ChecklistItemRow,
  description: checklistItemSpec.description,
  name: checklistItemSpec.name,
  props: checklistItemSpec.props,
})

const Checklist = defineComponent({
  component: ({ props, renderNode }) => {
    const items = Array.isArray(props.items) ? props.items : []
    return (
      <div className="rounded-lg border border-foreground/10 bg-background px-3 py-2">
        {props.title ? (
          <div className="mb-1.5 flex items-center justify-between border-b border-foreground/[0.06] pb-1.5">
            <span className="text-xs font-semibold text-foreground">{props.title}</span>
            <span className="text-[0.6875rem] text-muted-foreground">
              {items.length} {items.length === 1 ? 'step' : 'steps'}
            </span>
          </div>
        ) : null}
        <div className="divide-y divide-foreground/[0.05]">{renderNode(items)}</div>
      </div>
    )
  },
  description: checklistSpec.description,
  name: checklistSpec.name,
  props: checklistSpec.props,
})

const BrandSwatch = defineComponent({
  component: ({ props }) => {
    const rawHex = typeof props.hex === 'string' ? props.hex.trim() : ''
    const validHex = HEX_COLOR_RE.test(rawHex) ? rawHex : '#64748b'
    const copyHex = () => {
      if (!navigator.clipboard?.writeText) return
      void navigator.clipboard.writeText(validHex).then(
        () => toast.success(`Copied ${validHex}`),
        () => toast.error('Could not copy color.')
      )
    }
    return (
      <Button
        className="h-auto flex-col items-start gap-1.5 rounded-lg border border-foreground/10 bg-background p-2 text-left hover:bg-foreground/[0.03]"
        onClick={copyHex}
        size={null}
        title={`Copy ${validHex}`}
        type="button"
        variant="custom"
      >
        <span
          aria-hidden="true"
          className="h-7 w-full rounded-md border border-foreground/10"
          style={{ backgroundColor: validHex }}
        />
        <span className="w-full truncate text-[0.71875rem] font-medium text-foreground">
          {props.name}
        </span>
        <span className="inline-flex items-center gap-1 font-mono text-[0.65625rem] text-muted-foreground">
          {validHex}
          <CopyIcon aria-hidden="true" className="size-2.5 opacity-60" />
        </span>
      </Button>
    )
  },
  description: brandSwatchSpec.description,
  name: brandSwatchSpec.name,
  props: brandSwatchSpec.props,
})

const BrandSwatchRow = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      {Array.isArray(props.swatches) ? renderNode(props.swatches) : null}
    </div>
  ),
  description: brandSwatchRowSpec.description,
  name: brandSwatchRowSpec.name,
  props: brandSwatchRowSpec.props,
})

const TIMELINE_DOT_CLASSES: Record<string, string> = {
  done: 'bg-emerald-500',
  draft: 'bg-muted-foreground/50',
  failed: 'bg-destructive',
  scheduled: 'bg-sky-500',
  warning: 'bg-amber-500',
}

const TimelineItem = defineComponent({
  component: ({ props }) => {
    const safeHref = typeof props.href === 'string' && props.href ? internalHref(props.href) : null
    const dotClass = TIMELINE_DOT_CLASSES[props.status ?? 'scheduled'] ?? TIMELINE_DOT_CLASSES.scheduled
    return (
      <div className="flex items-start justify-between gap-2.5 py-2">
        <div className="flex min-w-0 items-start gap-2">
          <span aria-hidden="true" className={cn('mt-1.5 size-2 shrink-0 rounded-full', dotClass)} />
          <div className="min-w-0 space-y-0.5">
            <p className="truncate text-xs font-medium text-foreground">{props.title}</p>
            <p className="flex items-center gap-1 text-[0.6875rem] text-muted-foreground">
              <ClockIcon aria-hidden="true" className="size-3 shrink-0" />
              <span>{props.time}</span>
              {props.detail ? <span>· {props.detail}</span> : null}
            </p>
          </div>
        </div>
        {safeHref ? (
          <SidebarLink
            className="shrink-0 text-[0.6875rem] font-medium text-foreground/80 underline decoration-foreground/25 underline-offset-2 hover:text-foreground"
            href={safeHref}
          >
            Open
          </SidebarLink>
        ) : null}
      </div>
    )
  },
  description: timelineItemSpec.description,
  name: timelineItemSpec.name,
  props: timelineItemSpec.props,
})

const Timeline = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="divide-y divide-foreground/[0.06] rounded-lg border border-foreground/10 bg-background px-3 py-0.5">
      {Array.isArray(props.items) ? renderNode(props.items) : null}
    </div>
  ),
  description: timelineSpec.description,
  name: timelineSpec.name,
  props: timelineSpec.props,
})

// ------------------------------------------------------- Interactive Controls

function ButtonRenderer({
  props,
}: ComponentRenderProps<{
  action?: Parameters<ReturnType<typeof useTriggerAction>>[2]
  label: string
  variant?: 'default' | 'secondary' | 'outline' | 'ghost' | 'destructive'
}>) {
  const triggerAction = useTriggerAction()
  const streaming = useIsStreaming()
  return (
    <Button
      className="h-7 px-2.5 text-xs"
      disabled={streaming}
      onClick={() => void triggerAction(props.label, undefined, props.action)}
      size="sm"
      type="button"
      variant={props.variant ?? 'outline'}
    >
      {props.label}
    </Button>
  )
}

const ButtonComp = defineComponent({
  component: ButtonRenderer,
  description: buttonSpec.description,
  name: buttonSpec.name,
  props: buttonSpec.props,
})

const ButtonGroup = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="flex flex-wrap items-center gap-1.5">
      {Array.isArray(props.buttons) ? renderNode(props.buttons) : null}
    </div>
  ),
  description: buttonGroupSpec.description,
  name: buttonGroupSpec.name,
  props: buttonGroupSpec.props,
})

function TextInputRenderer({
  props,
}: ComponentRenderProps<{
  label?: string
  name: string
  placeholder?: string
  value?: unknown
}>) {
  const streaming = useIsStreaming()
  const reactId = useId()
  const field = useStateField<string>(props.name, props.value as string | undefined)
  const id = `openui-input-${reactId}`
  return (
    <div className="space-y-1">
      {props.label ? (
        <Label className="text-[0.71875rem] text-muted-foreground" htmlFor={id}>
          {props.label}
        </Label>
      ) : null}
      <Input
        className="h-8 text-xs"
        disabled={streaming}
        id={id}
        onChange={(event) => field.setValue(event.target.value)}
        placeholder={props.placeholder}
        value={typeof field.value === 'string' ? field.value : ''}
      />
    </div>
  )
}

const TextInput = defineComponent({
  component: TextInputRenderer,
  description: textInputSpec.description,
  name: textInputSpec.name,
  props: textInputSpec.props,
})

function TextAreaInputRenderer({
  props,
}: ComponentRenderProps<{
  label?: string
  name: string
  placeholder?: string
  value?: unknown
}>) {
  const streaming = useIsStreaming()
  const reactId = useId()
  const field = useStateField<string>(props.name, props.value as string | undefined)
  const id = `openui-textarea-${reactId}`
  return (
    <div className="space-y-1">
      {props.label ? (
        <Label className="text-[0.71875rem] text-muted-foreground" htmlFor={id}>
          {props.label}
        </Label>
      ) : null}
      <Textarea
        className="min-h-16 text-xs"
        disabled={streaming}
        id={id}
        onChange={(event) => field.setValue(event.target.value)}
        placeholder={props.placeholder}
        rows={3}
        value={typeof field.value === 'string' ? field.value : ''}
      />
    </div>
  )
}

const TextAreaInput = defineComponent({
  component: TextAreaInputRenderer,
  description: textAreaInputSpec.description,
  name: textAreaInputSpec.name,
  props: textAreaInputSpec.props,
})

const SelectOption = defineComponent({
  component: () => null,
  description: selectOptionSpec.description,
  name: selectOptionSpec.name,
  props: selectOptionSpec.props,
})

function SelectInputRenderer({
  props,
}: ComponentRenderProps<{
  label?: string
  name: string
  options: readonly unknown[]
  placeholder?: string
  value?: unknown
}>) {
  const streaming = useIsStreaming()
  const reactId = useId()
  const id = `openui-select-${reactId}`
  const field = useStateField<string>(props.name, props.value as string | undefined)
  const rawOptions = Array.isArray(props.options) ? props.options : []
  const options = rawOptions.flatMap((option) => {
    const op = readSubProps(option)
    if (!op || typeof op.value !== 'string' || !op.value || typeof op.label !== 'string') {
      return []
    }
    return [{ label: op.label, value: op.value }]
  })
  const currentValue = typeof field.value === 'string' && field.value ? field.value : undefined
  return (
    <div className="space-y-1">
      {props.label ? (
        <Label className="text-[0.71875rem] text-muted-foreground" htmlFor={id}>
          {props.label}
        </Label>
      ) : null}
      <Select disabled={streaming} onValueChange={(next) => field.setValue(next)} value={currentValue}>
        <SelectTrigger className="h-8 w-full text-xs" id={id} size="sm">
          <SelectValue placeholder={props.placeholder ?? 'Select…'} />
        </SelectTrigger>
        <SelectContent>
          {options.map((opt) => (
            <SelectItem key={opt.value} value={opt.value}>
              {opt.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

const SelectInput = defineComponent({
  component: SelectInputRenderer,
  description: selectInputSpec.description,
  name: selectInputSpec.name,
  props: selectInputSpec.props,
})

function SwitchInputRenderer({
  props,
}: ComponentRenderProps<{
  checked?: unknown
  label: string
  name: string
}>) {
  const streaming = useIsStreaming()
  const reactId = useId()
  const field = useStateField<boolean>(props.name, props.checked as boolean | undefined)
  const id = `openui-switch-${reactId}`
  return (
    <div className="flex items-center justify-between gap-3 rounded-lg border border-foreground/10 bg-background px-3 py-2">
      <Label className="cursor-pointer text-xs font-medium text-foreground" htmlFor={id}>
        {props.label}
      </Label>
      <Switch
        checked={Boolean(field.value)}
        disabled={streaming}
        id={id}
        onCheckedChange={(next) => field.setValue(next)}
      />
    </div>
  )
}

const SwitchInput = defineComponent({
  component: SwitchInputRenderer,
  description: switchInputSpec.description,
  name: switchInputSpec.name,
  props: switchInputSpec.props,
})

// ------------------------------------------------------------------ Containers

const TabItem = defineComponent({
  component: () => null,
  description: tabItemSpec.description,
  name: tabItemSpec.name,
  props: tabItemSpec.props,
})

interface ParsedTabItem {
  children: unknown
  label: string
  value: string
}

function TabsView({
  activeValue,
  items,
  onValueChange,
  renderNode,
}: {
  activeValue: string
  items: readonly ParsedTabItem[]
  onValueChange: (value: string) => void
  renderNode: ComponentRenderProps<unknown>['renderNode']
}) {
  return (
    <Tabs className="w-full gap-2" onValueChange={onValueChange} value={activeValue}>
      <TabsList className="h-8 w-full justify-start overflow-x-auto bg-foreground/[0.05] p-0.5">
        {items.map((item) => (
          <TabsTrigger
            className="h-7 flex-none border-transparent px-2.5 text-xs data-[state=active]:border-foreground/15"
            key={item.value}
            value={item.value}
          >
            {item.label}
          </TabsTrigger>
        ))}
      </TabsList>
      {items.map((item) => (
        <TabsContent className="space-y-2" key={item.value} value={item.value}>
          {item.value === activeValue ? renderNode(item.children) : null}
        </TabsContent>
      ))}
    </Tabs>
  )
}

function ReactiveTabsRenderer({
  defaultValue,
  items,
  renderNode,
  value,
}: {
  defaultValue?: string
  items: readonly ParsedTabItem[]
  renderNode: ComponentRenderProps<unknown>['renderNode']
  value: unknown
}) {
  const firstValue = items[0]?.value ?? ''
  const field = useStateField<string>(`tabs:${firstValue || 'default'}`, value as string | undefined)
  const activeValue =
    typeof field.value === 'string' && items.some((item) => item.value === field.value)
      ? field.value
      : defaultValue && items.some((item) => item.value === defaultValue)
        ? defaultValue
        : firstValue

  return (
    <TabsView
      activeValue={activeValue}
      items={items}
      onValueChange={(next) => field.setValue(next)}
      renderNode={renderNode}
    />
  )
}

function LocalTabsRenderer({
  defaultValue,
  items,
  renderNode,
  value,
}: {
  defaultValue?: string
  items: readonly ParsedTabItem[]
  renderNode: ComponentRenderProps<unknown>['renderNode']
  value?: unknown
}) {
  const firstValue = items[0]?.value ?? ''
  const preferred =
    typeof value === 'string' && items.some((item) => item.value === value)
      ? value
      : defaultValue && items.some((item) => item.value === defaultValue)
        ? defaultValue
        : firstValue
  const [selected, setSelected] = useState<string>(preferred)
  const activeValue = items.some((item) => item.value === selected) ? selected : preferred

  return (
    <TabsView
      activeValue={activeValue}
      items={items}
      onValueChange={setSelected}
      renderNode={renderNode}
    />
  )
}

function TabsRenderer({
  props,
  renderNode,
}: ComponentRenderProps<{
  defaultValue?: string
  items: readonly unknown[]
  value?: unknown
}>) {
  const rawItems = Array.isArray(props.items) ? props.items : []
  const parsedItems = rawItems.flatMap((item) => {
    const tp = readSubProps(item)
    if (!tp || typeof tp.value !== 'string' || typeof tp.label !== 'string') return []
    return [{ children: tp.children, label: tp.label, value: tp.value }]
  })

  if (parsedItems.length === 0) return null

  if (isReactiveAssign(props.value)) {
    return (
      <ReactiveTabsRenderer
        defaultValue={props.defaultValue}
        items={parsedItems}
        renderNode={renderNode}
        value={props.value}
      />
    )
  }

  return (
    <LocalTabsRenderer
      defaultValue={props.defaultValue}
      items={parsedItems}
      renderNode={renderNode}
      value={props.value}
    />
  )
}

const TabsComp = defineComponent({
  component: TabsRenderer,
  description: tabsSpec.description,
  name: tabsSpec.name,
  props: tabsSpec.props,
})

const AccordionItemComp = defineComponent({
  component: () => null,
  description: accordionItemSpec.description,
  name: accordionItemSpec.name,
  props: accordionItemSpec.props,
})

const AccordionComp = defineComponent({
  component: ({ props, renderNode }) => {
    const rawItems = Array.isArray(props.items) ? props.items : []
    const items = rawItems.flatMap((item) => {
      const ap = readSubProps(item)
      if (!ap || typeof ap.value !== 'string' || typeof ap.title !== 'string') return []
      return [{ children: ap.children, title: ap.title, value: ap.value }]
    })
    if (items.length === 0) return null
    return (
      <Accordion
        className="rounded-lg border border-foreground/10 bg-background px-3"
        collapsible
        type="single"
      >
        {items.map((item) => (
          <AccordionItem className="border-foreground/[0.07]" key={item.value} value={item.value}>
            <AccordionTrigger className="py-2.5 text-xs font-medium">{item.title}</AccordionTrigger>
            <AccordionContent className="space-y-2 pb-2.5 text-xs">
              {renderNode(item.children)}
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
    )
  },
  description: accordionSpec.description,
  name: accordionSpec.name,
  props: accordionSpec.props,
})

const Grid = defineComponent({
  component: ({ props, renderNode }) => (
    <div
      className={cn(
        'grid gap-2',
        props.columns === '3' ? 'grid-cols-1 sm:grid-cols-3' : 'grid-cols-1 sm:grid-cols-2'
      )}
    >
      {renderNode(props.children)}
    </div>
  ),
  description: gridSpec.description,
  name: gridSpec.name,
  props: gridSpec.props,
})

const CardComp = defineComponent({
  component: ({ props, renderNode }) => (
    <Card
      className={cn(
        'gap-2.5 rounded-xl py-3 shadow-none',
        CARD_TONE_CLASSES[props.tone ?? 'default'] ?? CARD_TONE_CLASSES.default
      )}
    >
      {props.title || props.subtitle || props.badge ? (
        <CardHeader className="gap-1 px-3 pb-0">
          <div className="flex items-center justify-between gap-2">
            {props.title ? (
              <CardTitle className="text-xs font-semibold text-foreground">{props.title}</CardTitle>
            ) : null}
            {props.badge ? (
              <Badge
                className="border border-foreground/10 bg-foreground/[0.05] text-[0.65625rem]"
                variant="outline"
              >
                {props.badge}
              </Badge>
            ) : null}
          </div>
          {props.subtitle ? (
            <CardDescription className="text-[0.71875rem]">{props.subtitle}</CardDescription>
          ) : null}
        </CardHeader>
      ) : null}
      <CardContent className="space-y-2 px-3">{renderNode(props.children)}</CardContent>
    </Card>
  ),
  description: cardSpec.description,
  name: cardSpec.name,
  props: cardSpec.props,
})

const Stack = defineComponent({
  component: ({ props, renderNode }) => (
    <div
      className={cn(
        'flex w-full min-w-0',
        props.direction === 'row' ? 'flex-row items-start' : 'flex-col',
        props.wrap && 'flex-wrap',
        props.gap === 'lg' ? 'gap-3.5' : props.gap === 'sm' ? 'gap-1.5' : 'gap-2.5'
      )}
    >
      {renderNode(props.children)}
    </div>
  ),
  description: stackSpec.description,
  name: stackSpec.name,
  props: stackSpec.props,
})

/** Module-scoped Shots OpenUI library passed to `<Renderer library={shotsOpenUiLibrary} />`. */
export const shotsOpenUiLibrary = createLibrary({
  actions: [...shotsOpenUiActions],
  componentGroups: shotsOpenUiComponentGroups,
  components: [
    Stack,
    CardComp,
    Grid,
    TabsComp,
    TabItem,
    AccordionComp,
    AccordionItemComp,
    SeparatorComp,
    Heading,
    TextBlock,
    Callout,
    BadgeComp,
    TagList,
    MetricRow,
    MetricCard,
    BarChart,
    LineChart,
    ChartDatum,
    ProgressBar,
    DataTable,
    KeyValueList,
    KeyValueItem,
    WorkItemCard,
    Timeline,
    TimelineItem,
    Checklist,
    ChecklistItem,
    BrandSwatchRow,
    BrandSwatch,
    ButtonGroup,
    ButtonComp,
    TextInput,
    TextAreaInput,
    SelectInput,
    SelectOption,
    SwitchInput,
  ],
  functions: [...shotsOpenUiFunctions],
  id: SHOTS_OPENUI_LIBRARY_ID,
  root: 'Stack',
})
