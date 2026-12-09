'use client'

import { Suspense } from 'react'
import { usePathname, useSearchParams } from 'next/navigation'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { activeLink, type AreaLink } from '@/lib/platform/navigation'
import { withoutLocale } from '@/lib/settings/appearance'
import { cn } from '@/lib/utils'

function AreaNavigationLinks({
  active,
  alwaysShow,
  items,
  label,
}: {
  active: string | undefined
  alwaysShow: boolean
  items: AreaLink[]
  label: string
}) {
  return (
    <nav aria-label={label} className="platform-tabs" data-area-tabs={alwaysShow ? undefined : ''}>
      {items.map((item) => {
        const isActive = item.href === active
        return (
          <SidebarLink
            data-platform-tab
            aria-current={isActive ? 'page' : undefined}
            className={cn(
              'platform-tab',
              isActive
                ? 'font-medium text-foreground'
                : 'text-muted-foreground hover:text-foreground'
            )}
            key={item.href}
            href={item.href}
          >
            {item.label}
          </SidebarLink>
        )
      })}
    </nav>
  )
}

function AreaNavigationWithParams({
  alwaysShow,
  items,
  label,
}: {
  alwaysShow: boolean
  items: AreaLink[]
  label: string
}) {
  const active = useActiveAreaLink(items)
  return <AreaNavigationLinks active={active} alwaysShow={alwaysShow} items={items} label={label} />
}

function AreaNavigationFallback({
  alwaysShow,
  items,
  label,
}: {
  alwaysShow: boolean
  items: AreaLink[]
  label: string
}) {
  const pathname = withoutLocale(usePathname() ?? '/')
  const active = activeLink(items, pathname, new URLSearchParams())?.href
  return <AreaNavigationLinks active={active} alwaysShow={alwaysShow} items={items} label={label} />
}

/**
 * Route tabs preserve browser navigation and distinguish links from in-page tabs.
 * The expanded sidebar lists the same pages, so the shell hides these tabs there
 * unless `alwaysShow` is set. Wraps its `useSearchParams()` reader in Suspense so
 * pages never bail out their outer boundary during hydration.
 */
export function AreaNavigation({
  alwaysShow = false,
  label,
  items,
}: {
  /** Keep the pill bar visible even when the desktop sidebar is expanded. */
  alwaysShow?: boolean
  label: string
  items: AreaLink[]
}) {
  return (
    <Suspense
      fallback={<AreaNavigationFallback alwaysShow={alwaysShow} items={items} label={label} />}
    >
      <AreaNavigationWithParams alwaysShow={alwaysShow} items={items} label={label} />
    </Suspense>
  )
}

/** Polar's sub-pages: the active area's pages under its sidebar row, on a hairline. */
export function AreaSubNav({
  items,
  label,
  onNavigate,
}: {
  items: AreaLink[]
  label: string
  onNavigate?: () => void
}) {
  const active = useActiveAreaLink(items)
  return (
    <nav aria-label={label} className="my-2 ms-4 grid gap-2 border-s border-border ps-4">
      {items.map((item) => (
        <SidebarLink
          aria-current={item.href === active ? 'page' : undefined}
          className={cn(
            'text-ui-lg font-medium transition-colors',
            item.href === active ? 'text-foreground' : 'text-muted-foreground hover:text-foreground'
          )}
          href={item.href}
          key={item.href}
          onClick={onNavigate}
        >
          {item.label}
        </SidebarLink>
      ))}
    </nav>
  )
}

/** The href of the area link this page is on; see {@link activeLink}. */
export function useActiveAreaLink(items: { href: string }[]): string | undefined {
  const pathname = withoutLocale(usePathname() ?? '/')
  return activeLink(items, pathname, new URLSearchParams(useSearchParams().toString()))?.href
}
