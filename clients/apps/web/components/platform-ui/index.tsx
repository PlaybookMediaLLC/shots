import type { ComponentType, ReactNode } from 'react'
import { ButtonLink } from '@/components/platform-shell/ButtonLink'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

/**
 * Page building blocks for the signed-in platform, after Polar's dashboard:
 * a page frame with a title and actions, titled sections, grouped rows with a
 * label on the left and a control on the right, status pills, and a roomy
 * empty state. Fork-owned so upstream editor files stay untouched.
 */

// full spans the entire content panel width inside the 40px gutters; wide
// suits dashboards and tables; md reading-width forms; sm narrow forms.
const PAGE_WIDTH = { full: '', wide: 'max-w-6xl', md: 'max-w-3xl', sm: 'max-w-2xl' } as const

/**
 * A page with Polar's dashboard header: the title in medium 22px type on one
 * line, then any description at reading size. Pages span the full panel width.
 */
export function Page({
  actions,
  breadcrumb,
  children,
  description,
  eyebrow,
  title,
  width = 'full',
}: {
  actions?: ReactNode
  breadcrumb?: ReactNode
  children: ReactNode
  description?: ReactNode
  eyebrow?: ReactNode
  title: string
  width?: keyof typeof PAGE_WIDTH
}) {
  return (
    <main
      className={cn(
        'mx-auto flex w-full min-w-0 flex-col gap-6 px-4 pt-8 pb-[max(4rem,env(safe-area-inset-bottom))] md:px-10',
        PAGE_WIDTH[width]
      )}
    >
      <header className="flex min-w-0 flex-wrap items-end justify-between gap-x-8 gap-y-6">
        <div className="min-w-0">
          {breadcrumb ? <div className="mb-2">{breadcrumb}</div> : null}
          {eyebrow ? (
            <p className="mb-1.5 text-caption font-medium text-muted-foreground">{eyebrow}</p>
          ) : null}
          <h1 className="text-heading text-foreground [overflow-wrap:anywhere]">{title}</h1>
          {description ? (
            <p className="mt-2 max-w-2xl text-ui-lg font-normal text-pretty text-muted-foreground">
              {description}
            </p>
          ) : null}
        </div>
        {actions ? (
          <div className="flex max-w-full flex-wrap items-center gap-2">{actions}</div>
        ) : null}
      </header>
      {children}
    </main>
  )
}

export function Section({
  actions,
  children,
  description,
  id,
  title,
}: {
  actions?: ReactNode
  children: ReactNode
  description?: ReactNode
  id?: string
  title: string
}) {
  return (
    <section className="flex min-w-0 scroll-mt-8 flex-col gap-4" id={id}>
      <div className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:items-center sm:gap-6">
        <div className="min-w-0">
          <h2 className="text-body text-foreground [overflow-wrap:anywhere]">{title}</h2>
          {description ? (
            <p className="mt-1 max-w-2xl text-caption leading-relaxed text-pretty text-muted-foreground">
              {description}
            </p>
          ) : null}
        </div>
        {actions ? (
          <div className="flex max-w-full flex-wrap items-center gap-2 sm:shrink-0">{actions}</div>
        ) : null}
      </div>
      {children}
    </section>
  )
}

/** Polar's settings group: a rounded card of rows separated by hairlines. */
export function Group({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div
      className={cn(
        '@container/platform-group flex w-full min-w-0 flex-col divide-y divide-divider overflow-hidden rounded-card border border-border bg-[var(--platform-group,var(--card))]',
        className
      )}
    >
      {children}
    </div>
  )
}

/**
 * One row in a Group. `split` puts the control beside the label in roomy groups,
 * `inline` always does (for switches and buttons), `stacked` puts it below.
 */
export function Row({
  children,
  description,
  label,
  layout = 'split',
}: {
  children?: ReactNode
  description?: ReactNode
  label?: ReactNode
  layout?: 'inline' | 'split' | 'stacked'
}) {
  if (!label) return <div className="flex min-w-0 flex-col gap-3 px-4 py-3">{children}</div>
  return (
    <div
      className={cn(
        'flex min-w-0 gap-x-8 gap-y-3 px-4 py-3',
        layout === 'inline' && 'flex-row items-center justify-between',
        layout === 'split' &&
          'flex-col @min-[36rem]/platform-group:flex-row @min-[36rem]/platform-group:items-start @min-[36rem]/platform-group:justify-between',
        layout === 'stacked' && 'flex-col'
      )}
    >
      <div
        className={cn('min-w-0', layout === 'split' && '@min-[36rem]/platform-group:max-w-[50%]')}
      >
        <h3 className="text-ui-lg text-foreground [overflow-wrap:anywhere]">{label}</h3>
        {description ? (
          <p className="mt-1 text-ui leading-normal text-pretty text-muted-foreground">
            {description}
          </p>
        ) : null}
      </div>
      {children ? (
        <div
          className={cn(
            'flex min-w-0 max-w-full flex-wrap items-center gap-2 [&>*]:min-w-0 [&>*]:max-w-full',
            layout === 'split' &&
              '@min-[36rem]/platform-group:w-1/2 @min-[36rem]/platform-group:shrink-0 @min-[36rem]/platform-group:justify-end',
            layout === 'inline' && 'shrink-0'
          )}
        >
          {children}
        </div>
      ) : null}
    </div>
  )
}

// Soft tints with the status colour as text, from the console status tokens
// (app/globals.css), so every tone reads in light and dark.
const PILL_TONES = {
  blue: 'bg-info-subtle text-info',
  gray: 'bg-surface-active text-muted-foreground',
  green: 'bg-success-subtle text-success',
  purple: 'bg-violet-500/10 text-violet-700 dark:text-violet-300',
  red: 'bg-danger-subtle text-danger',
  yellow: 'bg-warning-subtle text-warning',
} as const

export type PillTone = keyof typeof PILL_TONES

/** A status badge: 11/12px medium type on a soft tint, after a small dot. */
export function Pill({ children, tone = 'gray' }: { children: ReactNode; tone?: PillTone }) {
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-label whitespace-nowrap',
        PILL_TONES[tone]
      )}
    >
      <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-current" />
      {children}
    </span>
  )
}

export function EmptyState({
  action,
  description,
  icon: Icon,
  size = 'page',
  title,
}: {
  action?: ReactNode
  description: ReactNode
  icon: ComponentType<{ className?: string; size?: number }>
  /** `page` fills an empty page; `inline` sits inside a section or panel. */
  size?: 'inline' | 'page'
  title: string
}) {
  // Polar's empty state: a quiet panel one step below the page.
  return (
    <div
      className={cn(
        'flex w-full flex-col items-center justify-center text-center',
        size === 'page'
          ? 'min-h-[20rem] gap-5 rounded-card border border-dashed border-border px-5 py-12 md:p-10'
          : 'gap-3 rounded-card border border-dashed border-border px-5 py-8'
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          'grid place-items-center rounded-full bg-surface-active text-muted-foreground',
          size === 'page' ? 'size-11' : 'size-9'
        )}
      >
        <Icon className={size === 'page' ? 'size-5' : 'size-4'} size={size === 'page' ? 20 : 16} />
      </span>
      <div className="flex max-w-md min-w-0 flex-col items-center gap-1.5">
        <h3 className="text-ui-lg font-medium text-foreground">{title}</h3>
        <p className="text-ui leading-relaxed text-pretty text-muted-foreground">{description}</p>
      </div>
      {action ? (
        <div className="mt-1 flex max-w-full flex-wrap justify-center gap-2">{action}</div>
      ) : null}
    </div>
  )
}

/**
 * A filter bar above a list: search on the left, filters beside it, and the
 * list's actions at the far end. Wraps on narrow screens.
 */
export function Toolbar({
  actions,
  children,
  className,
}: {
  actions?: ReactNode
  children?: ReactNode
  className?: string
}) {
  return (
    <div
      className={cn('flex min-w-0 flex-wrap items-center justify-between gap-2', className)}
      role="toolbar"
    >
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">{children}</div>
      {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  )
}

/**
 * Placeholder rows while a list or Group loads, sized like Row so nothing
 * jumps when the content arrives.
 */
export function RowsSkeleton({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div aria-busy="true" aria-live="polite" role="status">
      <span className="sr-only">{label}</span>
      <Group>
        {Array.from({ length: rows }, (_, index) => (
          <div className="flex items-center gap-4 px-4 py-3.5" key={index}>
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <Skeleton className="h-3.5 w-1/3" />
              <Skeleton className="h-3 w-1/2" />
            </div>
            <Skeleton className="h-7 w-20" />
          </div>
        ))}
      </Group>
    </div>
  )
}

/** A short inline loading line for a Row's control while its value loads. */
export function LoadingValue({ label }: { label: string }) {
  return (
    <span aria-live="polite" className="inline-flex items-center" role="status">
      <span className="sr-only">{label}</span>
      <Skeleton aria-hidden="true" className="h-4 w-24" />
    </span>
  )
}

/**
 * A failure inside a section, in the danger tone, with an optional retry.
 * Says what failed; never hides the error behind a default.
 */
export function InlineError({
  action,
  children,
  title,
}: {
  action?: ReactNode
  children: ReactNode
  title?: string
}) {
  return (
    <div
      className="flex flex-wrap items-start justify-between gap-3 rounded-card border border-danger/25 bg-danger-subtle px-4 py-3"
      role="alert"
    >
      <div className="min-w-0">
        {title ? <p className="text-ui font-medium text-danger">{title}</p> : null}
        <div className={cn('text-ui text-pretty text-danger', title && 'mt-0.5 opacity-90')}>
          {children}
        </div>
      </div>
      {action ? <div className="flex shrink-0 items-center gap-2">{action}</div> : null}
    </div>
  )
}

/**
 * What the workspace's plan does not include, and the way to one that does,
 * in place of a control or list that cannot load. `from` is the page to
 * return to; the plan page names it.
 */
export function PlanRequired({ children, from }: { children: ReactNode; from: string }) {
  return (
    <Alert>
      <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
        <span>{children}</span>
        <ButtonLink href={`/upgrade?from=${encodeURIComponent(from)}`} size="sm">
          See plans
        </ButtonLink>
      </AlertDescription>
    </Alert>
  )
}
