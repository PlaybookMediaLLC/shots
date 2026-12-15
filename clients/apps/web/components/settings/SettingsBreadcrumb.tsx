import Link from 'next/link'

export type SettingsBreadcrumbItem = {
  href?: string
  label: string
}

/**
 * Compact breadcrumb trail for deep Settings views (`/settings/<section>`,
 * `/settings/publishing-brands/<id>/<page>`, and `/settings/founder-hub/<page>`).
 */
export function SettingsBreadcrumb({ items }: { items: readonly SettingsBreadcrumbItem[] }) {
  if (items.length <= 1) return null

  return (
    <nav
      aria-label="Settings breadcrumb"
      className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted-foreground"
    >
      <ol className="flex min-w-0 flex-wrap items-center gap-1.5">
        {items.map((item, index) => {
          const isLast = index === items.length - 1
          return (
            <li className="inline-flex min-w-0 items-center gap-1.5" key={`${item.label}-${index}`}>
              {index > 0 ? (
                <span aria-hidden="true" className="text-muted-foreground/50">
                  /
                </span>
              ) : null}
              {isLast || !item.href ? (
                <span
                  aria-current={isLast ? 'page' : undefined}
                  className={isLast ? 'truncate font-medium text-foreground' : 'truncate'}
                >
                  {item.label}
                </span>
              ) : (
                <Link
                  className="shrink-0 whitespace-nowrap font-medium text-muted-foreground transition-colors hover:text-foreground"
                  href={item.href}
                >
                  {item.label}
                </Link>
              )}
            </li>
          )
        })}
      </ol>
    </nav>
  )
}
