'use client'

import { useEffect, useState, type ReactNode } from 'react'
import { ArrowForwardIcon as ArrowRight } from '@/components/platform-shell/icons'
import { EmptyState } from '@/components/platform-ui'
import { RecentIcon as Clock3 } from '@/components/platform-shell/icons'
import { GridIcon, MenuIcon as ListIcon } from '@/components/platform-shell/icons'
import { useQuery } from '@tanstack/react-query'
import { useTRPCClient } from '@/lib/trpc/react'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { ProjectPreview } from '@/components/projects/ProjectPreview'
import { cn } from '@/lib/utils'
import { CREATE_TOOLS, publishLinks, STORE_SCREENSHOTS } from '@/lib/platform/navigation'
import { relativeTime } from '@/components/workflows/workflow-ui'
import { recentWorkQuery, type WorkItem } from './work'

const FILTERS = [
  { label: 'All', type: null },
  {
    label: 'Screenshots',
    type: 'Screenshot',
    href: CREATE_TOOLS.find((tool) => tool.label === 'Screenshot')!.library.href,
  },
  {
    label: 'Canvases',
    type: 'Canvas',
    href: CREATE_TOOLS.find((tool) => tool.label === 'Canvas')!.library.href,
  },
  { label: 'Posts', type: 'Post', href: publishLinks()[0].href },
  { label: 'Campaigns', type: 'Campaign', href: '/campaigns' },
  { label: 'Releases', type: 'Release', href: '/campaigns/releases' },
] as const
type View = 'list' | 'grid'
const VIEW_KEY = 'shots:home-view'
/** The work's kind, with a post's state in the words the drafts list uses. */
const kindLabel = (item: WorkItem) =>
  item.type === 'Post' ? `Post · ${item.status ?? 'Draft'}` : item.type

/** A small picture of the work: its design, or a page with a post's opening words. */
function Thumb({ item, size }: { item: WorkItem; size: 'row' | 'card' }) {
  if (item.type !== 'Screenshot' && item.type !== 'Canvas')
    return (
      <span aria-hidden="true" className={cn('home-page-thumb', size === 'card' && 'is-card')}>
        {size === 'card' && item.excerpt ? (
          <span className="line-clamp-[9] block">{item.excerpt}</span>
        ) : (
          <>
            <span className="w-[80%]" />
            <span className="w-[65%]" />
            <span className="w-[72%]" />
            <span className="w-[45%]" />
          </>
        )}
      </span>
    )
  return (
    <span className={cn('home-design-thumb', size === 'card' && 'is-card')}>
      <ProjectPreview alt="" className="studio-cover" document={item.document ?? null} />
    </span>
  )
}

/** Bounded reads from existing tenant-authorized collections; failures stay visible. */
export function RecentWork({
  campaignsEnabled = false,
  canEdit = true,
  draftsEnabled,
  intro,
  organizationId,
  paidPlan = true,
}: {
  campaignsEnabled?: boolean
  canEdit?: boolean
  draftsEnabled: boolean
  /** Shown above the Recent header and filter bar. */
  intro?: ReactNode
  organizationId: string
  /** Without it, screenshots and canvases are a paid feature, so only posts are listed. */
  paidPlan?: boolean
}) {
  const client = useTRPCClient()
  const query = useQuery({
    ...recentWorkQuery(client, organizationId, draftsEnabled, paidPlan, campaignsEnabled),
    // Coming back from an editor or Publish shows the last list at once, then adds what was just saved.
    refetchOnMount: 'always',
  })
  const [filter, setFilter] = useState<(typeof FILTERS)[number]['type']>(null)
  const [view, setView] = useState<View>('grid')
  // Read after hydration: the server cannot know this browser's choice.
  useEffect(() => {
    try {
      const saved = window.localStorage.getItem(VIEW_KEY)
      if (saved === 'list' || saved === 'grid') setView(saved)
    } catch {
      // Storage blocked: visual card grid stands.
    }
  }, [])
  const choose = (next: View) => {
    setView(next)
    try {
      window.localStorage.setItem(VIEW_KEY, next)
    } catch {
      // Storage blocked: the choice lasts for this visit only.
    }
  }
  // Only the kinds this workspace can have are offered as filters.
  const filters = FILTERS.filter(
    (item) =>
      item.type === null ||
      (item.type === 'Post'
        ? draftsEnabled
        : item.type === 'Release' || item.type === 'Campaign'
          ? paidPlan && campaignsEnabled
          : paidPlan) ||
      query.data?.items.some((work) => work.type === item.type)
  )
  // A filter whose kind is no longer offered falls back to All.
  const active = filters.some((item) => item.type === filter) ? filter : null
  const activeFilter = filters.find((item) => item.type === active)
  const items = (query.data?.items ?? [])
    .filter((item) => !active || item.type === active)
    .slice(0, view === 'grid' ? 5 : 8)

  return (
    <div className="flex w-full min-w-0 flex-col gap-10">
      {intro ? intro : null}

      <section aria-label="Continue working" className="home-recent w-full">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 max-w-full flex-wrap items-center gap-3">
            <h2 className="text-sm font-medium text-foreground">Recent</h2>
            <div className="platform-tabs" role="group" aria-label="Show">
              {filters.map((item) => (
                <Button
                  key={item.label}
                  type="button"
                  variant="custom"
                  size={null}
                  aria-pressed={active === item.type}
                  className="platform-tab"
                  onClick={() => setFilter(item.type)}
                >
                  {item.label}
                </Button>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-3">
            {activeFilter && 'href' in activeFilter ? (
              <>
                <SidebarLink
                  href={activeFilter.href}
                  className="inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
                >
                  View all {activeFilter.label.toLowerCase()}{' '}
                  <ArrowRight size={12} aria-hidden="true" />
                </SidebarLink>
                {activeFilter.type === 'Screenshot' ? (
                  <SidebarLink
                    href={STORE_SCREENSHOTS.href}
                    className="text-xs text-muted-foreground transition-colors hover:text-foreground"
                  >
                    {STORE_SCREENSHOTS.label}
                  </SidebarLink>
                ) : null}
              </>
            ) : paidPlan ? (
              <SidebarLink
                href="/library"
                className="inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
              >
                Open Library <ArrowRight size={12} aria-hidden="true" />
              </SidebarLink>
            ) : null}
            <div className="home-view-toggle" role="group" aria-label="Layout">
              <Button
                type="button"
                variant="custom"
                size={null}
                aria-label="Grid view"
                aria-pressed={view === 'grid'}
                onClick={() => choose('grid')}
              >
                <GridIcon size={16} aria-hidden="true" />
              </Button>
              <Button
                type="button"
                variant="custom"
                size={null}
                aria-label="List view"
                aria-pressed={view === 'list'}
                onClick={() => choose('list')}
              >
                <ListIcon size={16} aria-hidden="true" />
              </Button>
            </div>
          </div>
        </div>

        {query.isPending ? (
          <div aria-busy="true" role="status">
            <span className="sr-only">Loading recent work…</span>
            {view === 'grid' ? (
              <div className="home-cards">
                {[0, 1, 2, 3, 4].map((index) => (
                  <div className="flex flex-col gap-2" key={index}>
                    <Skeleton className="aspect-[7/5] w-full rounded-2xl" />
                    <Skeleton className="mx-auto h-3.5 w-2/3" />
                    <Skeleton className="mx-auto h-3 w-1/2" />
                  </div>
                ))}
              </div>
            ) : (
              <div className="grid gap-2 py-2">
                {[0, 1, 2, 3, 4].map((index) => (
                  <Skeleton className="h-14 w-full rounded-xl" key={index} />
                ))}
              </div>
            )}
          </div>
        ) : null}
        {query.isError || query.data?.partial ? (
          <div
            role="status"
            className="my-3 flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm"
          >
            <p>Some recent work could not load.</p>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>
              Retry
            </Button>
          </div>
        ) : null}
        {items.length ? (
          // One list for both layouts, so switching keeps each preview mounted and loaded.
          <ul className={view === 'list' ? 'home-rows' : 'home-cards'}>
            {items.map((item) => (
              <li key={`${item.type}-${item.id}`}>
                <SidebarLink
                  className={view === 'list' ? 'home-row' : 'home-card'}
                  href={item.href}
                >
                  <span className={view === 'grid' ? 'home-card-media' : 'contents'}>
                    <Thumb item={item} size={view === 'list' ? 'row' : 'card'} />
                  </span>
                  <span className="home-item-text">
                    <span className="block truncate text-[0.875rem] text-foreground">
                      {item.title}
                    </span>
                    <span className="block truncate text-[0.75rem] text-muted-foreground">
                      <span className={view === 'list' ? 'sm:hidden' : undefined}>
                        {kindLabel(item)} ·{' '}
                      </span>
                      <time dateTime={item.updatedAt.toISOString()}>
                        {relativeTime(item.updatedAt.toISOString())}
                      </time>
                    </span>
                  </span>
                  {view === 'list' ? (
                    <span className="home-row-kind">{kindLabel(item)}</span>
                  ) : null}
                </SidebarLink>
              </li>
            ))}
          </ul>
        ) : null}
        {query.data?.items.length && !items.length ? (
          <p className="py-8 text-center text-sm text-muted-foreground">
            No {activeFilter?.label.toLowerCase()} in this recent list. Open the full collection to
            find older work.
          </p>
        ) : null}
        {query.data && !query.data.items.length && !query.data.partial ? (
          <EmptyState
            icon={Clock3}
            title="Your work will appear here"
            description={
              paidPlan && campaignsEnabled
                ? 'Saved screenshots, canvases, posts, releases, and campaigns appear here.'
                : paidPlan
                  ? 'Save a screenshot, canvas, or post to keep everything close at hand.'
                  : draftsEnabled
                    ? 'Drafts you write in Publish appear here.'
                    : 'Saved workspace items will appear here.'
            }
            action={
              canEdit && (paidPlan || draftsEnabled) ? (
                <Button asChild size="sm">
                  <SidebarLink href={paidPlan ? '/create' : '/publish'}>
                    {paidPlan ? 'Create your first visual' : 'Write your first post'}
                  </SidebarLink>
                </Button>
              ) : undefined
            }
          />
        ) : null}
      </section>
    </div>
  )
}
