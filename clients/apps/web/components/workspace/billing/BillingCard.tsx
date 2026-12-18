import type { ComponentType, ReactNode } from 'react'

/**
 * Shared anatomy for every billing card: one padding, a header row of icon +
 * title with the status on the right, a body, and an optional hairline footer
 * for actions. Keeps Current Plan, API Access, and add-on cards identical.
 */
export function BillingCard({
  children,
  footer,
  icon: Icon,
  id,
  status,
  title,
}: {
  children?: ReactNode
  footer?: ReactNode
  icon: ComponentType<{ className?: string; size?: number }>
  id?: string
  status?: ReactNode
  title: string
}) {
  return (
    <section
      className="flex flex-col gap-4 rounded-card border border-border bg-[var(--platform-group,var(--card))] p-5"
      id={id}
    >
      <div className="flex items-center justify-between gap-4">
        <div className="flex min-w-0 items-center gap-2">
          <Icon className="shrink-0 text-muted-foreground" size={16} />
          <h2 className="text-ui-lg font-medium text-foreground">{title}</h2>
        </div>
        {status ? <div className="shrink-0">{status}</div> : null}
      </div>
      {children ? <div className="flex min-w-0 flex-col gap-4">{children}</div> : null}
      {footer ? (
        <div className="flex flex-wrap items-center gap-2 border-t border-divider pt-4">
          {footer}
        </div>
      ) : null}
    </section>
  )
}
