import { ChevronRightIcon } from '@/components/platform-shell/icons'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { cn } from '@/lib/utils'

export type BreadcrumbItem = {
  /** Internal href for ancestor steps; omit on the current page. */
  href?: string
  label: string
}

/**
 * Reusable breadcrumb trail for nested workspace routes (depth >= 2).
 * Ancestor links use `SidebarLink` so locale prefixes and unsaved-editor guards
 * stay consistent across the shell.
 */
export function ShellBreadcrumb({
  className,
  items,
}: {
  className?: string
  items: readonly BreadcrumbItem[]
}) {
  if (items.length === 0) return null
  return (
    <nav aria-label="Breadcrumb" className={cn('min-w-0', className)} data-shell-breadcrumb>
      <ol className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted-foreground">
        {items.map((item, index) => {
          const isLast = index === items.length - 1
          return (
            <li
              aria-current={isLast ? 'page' : undefined}
              className={cn(
                'flex min-w-0 items-center gap-1.5',
                isLast && 'font-medium text-foreground'
              )}
              key={`${item.href ?? ''}:${item.label}:${index}`}
            >
              {index > 0 ? (
                <ChevronRightIcon
                  aria-hidden="true"
                  className="size-3 shrink-0 text-muted-foreground/60"
                />
              ) : null}
              {item.href && !isLast ? (
                <SidebarLink
                  className="inline-flex max-w-[14rem] items-center truncate transition-colors hover:text-foreground hover:underline sm:max-w-[20rem]"
                  href={item.href}
                >
                  {item.label}
                </SidebarLink>
              ) : (
                <span className="max-w-[16rem] truncate sm:max-w-[24rem]" title={item.label}>
                  {item.label}
                </span>
              )}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}
