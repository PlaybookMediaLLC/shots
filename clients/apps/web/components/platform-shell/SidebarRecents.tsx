'use client'

import { useQuery } from '@tanstack/react-query'
import { recentWorkSummaryQuery } from '@/components/platform-hub/work'
import { useHydratedSession } from '@/lib/auth/client'
import { useTRPCClient } from '@/lib/trpc/react'
import { CanvasIcon, ImageIcon } from './icons'
import { SidebarLink } from './SidebarLink'

/**
 * The sidebar's Recents, as a document hub keeps them: the workspace's last
 * few screenshots and canvases, a click from any page. Uses the lightweight
 * metadata summary endpoint so the sidebar never fetches document blobs or
 * drafts/campaigns/releases. Shown only when expanded and when there is
 * something to show.
 */
export function SidebarRecents({
  initialWorkspaceId,
  onNavigate,
  paidPlan,
}: {
  initialWorkspaceId?: string
  onNavigate?: () => void
  paidPlan: boolean
}) {
  const client = useTRPCClient()
  const session = useHydratedSession()
  const workspaceId = initialWorkspaceId ?? session.data?.session.activeOrganizationId ?? ''
  const query = useQuery({
    ...recentWorkSummaryQuery(client, workspaceId, 5),
    enabled: Boolean(workspaceId) && paidPlan,
  })
  const items = query.data ?? []
  if (!items.length) return null
  return (
    <section aria-labelledby="sidebar-recents" className="grid gap-0.5">
      <h2
        id="sidebar-recents"
        className="platform-eyebrow px-2.5 pt-3 pb-1.5"
      >
        Recents
      </h2>
      <ul className="grid gap-0.5">
        {items.map((item) => {
          const Icon = item.type === 'Canvas' ? CanvasIcon : ImageIcon
          return (
            <li key={`${item.type}-${item.id}`}>
              <SidebarLink
                href={item.href}
                onClick={onNavigate}
                title={`${item.title} · ${item.type}`}
                className="flex h-8 items-center gap-2.5 rounded-[var(--radius-row)] px-2.5 text-ui text-muted-foreground transition-colors hover:bg-surface-hover hover:text-foreground"
              >
                <Icon aria-hidden="true" className="size-4 shrink-0 text-tertiary" />
                <span className="truncate">{item.title}</span>
              </SidebarLink>
            </li>
          )
        })}
      </ul>
      <SidebarLink
        href="/library"
        onClick={onNavigate}
        className="px-2.5 pt-1.5 text-caption text-tertiary transition-colors hover:text-foreground"
      >
        Show more
      </SidebarLink>
    </section>
  )
}
