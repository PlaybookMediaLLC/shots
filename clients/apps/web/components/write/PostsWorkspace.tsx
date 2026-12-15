'use client'

import * as React from 'react'
import { toast } from 'sonner'
import { CalendarIcon } from '@phosphor-icons/react/dist/ssr/Calendar'
import { ImageIcon } from '@phosphor-icons/react/dist/ssr/Image'
import { ListBulletsIcon } from '@phosphor-icons/react/dist/ssr/ListBullets'
import { PlugsConnectedIcon } from '@phosphor-icons/react/dist/ssr/PlugsConnected'
import { PushPinIcon } from '@phosphor-icons/react/dist/ssr/PushPin'
import { SquaresFourIcon } from '@phosphor-icons/react/dist/ssr/SquaresFour'
import { VideoCameraIcon } from '@phosphor-icons/react/dist/ssr/VideoCamera'
import { XIcon } from '@phosphor-icons/react/dist/ssr/X'
import { CHANNEL_META, ChannelIcon } from '@/components/drafts/channel-meta'
import { openBrandSettings } from '@/components/drafts/DraftSettingsDrawer'
import { useHydrated } from '@/components/drafts/local-time'
import { ProductTourButton } from '@/components/platform-shell/ProductTour'
import { SidebarLink as Link } from '@/components/platform-shell/SidebarLink'
import { ConnectionLauncher } from '@/components/social-connections/ConnectionLauncher'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { draftsApi } from '@/lib/content-drafts/client'
import { cn } from '@/lib/utils'
import { carriedChannels } from '@/lib/write/composing-session'
import { draftName } from '@/lib/write/library'
import {
  BulkBar,
  DraftRowMenu,
  EMPTY_TAB_MESSAGES,
  KIND_LABELS,
  LibraryFilters,
  NewDraftMenu,
  NO_FILTERS,
  QueueList,
  RowStatus,
  tabBadgeCount,
  useLibraryView,
} from './library'
import { createWritingDraft } from './pending-draft'
import { DraftPostLinks, RetryAllFailed } from './queue-tools'
import { SocialSetSwitcher } from './sets'
import { TagChip, TagManager } from './tags'
import {
  draftHref,
  type LibraryDraft,
  since,
  useNewDraft,
  useWrite,
  useWriteRouter,
  type WriteLibrary,
} from './write-context'

type PostsLayout = 'cards' | 'list'
type SetAccount = NonNullable<WriteLibrary['activeSet']>['accounts'][number]

const LAYOUT_STORAGE_KEY = 'shots:posts-layout'
const layoutListeners = new Set<() => void>()
let memoryLayout: PostsLayout | null = null

function readSavedLayout(): PostsLayout {
  if (memoryLayout !== null) return memoryLayout
  if (typeof window === 'undefined') return 'list'
  try {
    return window.localStorage.getItem(LAYOUT_STORAGE_KEY) === 'cards' ? 'cards' : 'list'
  } catch {
    return 'list'
  }
}

function subscribeLayout(listener: () => void): () => void {
  layoutListeners.add(listener)
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === LAYOUT_STORAGE_KEY) {
      memoryLayout = null
      listener()
    }
  }
  window.addEventListener('storage', onStorage)
  return () => {
    layoutListeners.delete(listener)
    window.removeEventListener('storage', onStorage)
  }
}

function writeSavedLayout(next: PostsLayout) {
  memoryLayout = next
  try {
    window.localStorage.setItem(LAYOUT_STORAGE_KEY, next)
  } catch {
    /* Preference persists in memory for this session. */
  }
  layoutListeners.forEach((listener) => listener())
}

function DestinationIcons({
  destinations,
  emptyLabel,
}: {
  destinations: readonly SetAccount[]
  emptyLabel: string
}) {
  if (destinations.length === 0) {
    return <span className="text-caption text-muted-foreground">{emptyLabel}</span>
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {destinations.map((connection) => {
        const label = `${CHANNEL_META[connection.channel].label}: ${connection.displayName ?? connection.handle ?? 'account'}`
        return (
          <span
            aria-label={label}
            className="inline-flex items-center"
            key={connection.id}
            role="img"
            title={label}
          >
            <ChannelIcon channel={connection.channel} />
          </span>
        )
      })}
    </div>
  )
}

function PostMetaBadges({ draft }: { draft: LibraryDraft }) {
  if (draft.kind === 'standard' && !draft.media) return null
  return (
    <>
      {draft.kind !== 'standard' ? (
        <Badge variant="secondary">{KIND_LABELS[draft.kind]}</Badge>
      ) : null}
      {draft.media ? (
        <Badge className="gap-1" variant="secondary">
          {draft.media === 'video' ? (
            <VideoCameraIcon aria-hidden="true" className="size-3" />
          ) : (
            <ImageIcon aria-hidden="true" className="size-3" />
          )}
          {draft.media === 'video' ? 'Video' : 'Image'}
        </Badge>
      ) : null}
    </>
  )
}

const QUICK_CONNECT_PROVIDERS = [
  { channel: 'x', label: 'Connect X', provider: 'x' },
  { channel: 'linkedin', label: 'Connect LinkedIn', provider: 'linkedin' },
  { channel: 'bluesky', label: 'Connect Bluesky', provider: 'bluesky' },
] as const

/**
 * Prominent 1-click social connect card shown on `/publish?onboarding=audience`.
 * Renders direct X, LinkedIn, and Bluesky connection launchers when 0 channels
 * are connected, and respects workspace permissions for non-admin members.
 */
export function AudienceOnboardingCard({
  activeSet,
  canEdit,
  canManageSets,
  connectedAccountCount,
  onDismiss,
  onStartDraft,
}: {
  activeSet: WriteLibrary['activeSet']
  canEdit: boolean
  canManageSets: boolean
  connectedAccountCount: number
  onDismiss: () => void
  onStartDraft: () => void
}) {
  const connectIntent = activeSet
    ? ({ operation: 'ADD_ACCOUNT', socialSetId: activeSet.id } as const)
    : ({ creationVisibility: 'WORKSPACE', operation: 'CREATE_SET' } as const)

  return (
    <section
      aria-label="Get started publishing"
      className="mt-4 flex flex-col gap-4 rounded-xl border border-border bg-card p-4 sm:p-5"
      data-testid="audience-onboarding-banner"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span
            aria-hidden="true"
            className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-foreground/[0.04] text-foreground"
          >
            <PlugsConnectedIcon className="size-4" />
          </span>
          <div className="min-w-0">
            <p className="text-sm font-medium text-foreground">
              {connectedAccountCount === 0
                ? 'Connect X, LinkedIn, or Bluesky to start publishing'
                : 'You’re ready to publish'}
            </p>
            <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
              {connectedAccountCount === 0
                ? canManageSets
                  ? 'Pick a channel below to connect in one click, or start writing your first draft right now.'
                  : 'Ask a workspace owner or admin to connect a social account, or write your first draft right now.'
                : `${connectedAccountCount} ${connectedAccountCount === 1 ? 'account is' : 'accounts are'} connected. Write your first post or craft a visual in Studio.`}
            </p>
          </div>
        </div>
        <Button
          aria-label="Dismiss welcome banner"
          className="touch-hitbox grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground"
          onClick={onDismiss}
          size={null}
          type="button"
          variant="custom"
        >
          <XIcon aria-hidden="true" className="size-3.5" />
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {connectedAccountCount === 0 ? (
          <>
            {canManageSets ? (
              <>
                {QUICK_CONNECT_PROVIDERS.map((item) => (
                  <ConnectionLauncher
                    initialProvider={item.provider}
                    intent={connectIntent}
                    key={item.provider}
                    target={activeSet ?? undefined}
                  >
                    <Button
                      size="sm"
                      type="button"
                      variant={item.provider === 'x' ? 'default' : 'outline'}
                    >
                      <ChannelIcon channel={item.channel} className="size-3.5" />
                      {item.label}
                    </Button>
                  </ConnectionLauncher>
                ))}
                <ConnectionLauncher intent={connectIntent} target={activeSet ?? undefined}>
                  <Button size="sm" type="button" variant="ghost">
                    More channels
                  </Button>
                </ConnectionLauncher>
              </>
            ) : null}
            {canEdit ? (
              <Button onClick={onStartDraft} size="sm" type="button" variant="ghost">
                Write your first draft
              </Button>
            ) : null}
          </>
        ) : canEdit ? (
          <>
            <Button onClick={onStartDraft} size="sm" type="button">
              Write your first post
            </Button>
            <Button asChild size="sm" variant="outline">
              <Link href="/home">Open Studio</Link>
            </Button>
          </>
        ) : null}
      </div>
    </section>
  )
}

/**
 * Full-width Posts management interface rendered on `/publish` (Publish → Posts).
 * Organizes All, Drafts, Scheduled, Queue, In review, Posted, Failed, and Archived
 * posts with live counts, search & filters, list/card layouts, bulk actions, and
 * cursor pagination. Opening a post transitions into the composer at `/publish/[draftId]`.
 */
export function PostsWorkspace() {
  const router = useWriteRouter()
  const startDraft = useNewDraft()
  const {
    beforeLeaveRef,
    canEdit,
    canManageSets,
    canPublish,
    data,
    libraryError,
    libraryPending,
    loadMore,
    loadingMore,
    retryLibrary,
    saved,
    setQuery,
  } = useWrite()
  const {
    clearSelection,
    filtered,
    hideQueued,
    managingTags,
    now,
    onTabKeyDown,
    queuedInList,
    scheduling,
    select,
    selectTab,
    selected,
    selectedSet,
    setHideQueued,
    setManagingTags,
    setScheduling,
    setSelected,
    shownLibrary,
    tab,
    tabRefs,
    tabsId,
    visibleTabs,
  } = useLibraryView()
  const hydrated = useHydrated()
  const layout = React.useSyncExternalStore(subscribeLayout, readSavedLayout, () => 'list')
  const [expandedLinks, setExpandedLinks] = React.useState<Record<string, boolean>>({})
  const [busyRow, setBusyRow] = React.useState<string | null>(null)
  const [dismissedOnboarding, setDismissedOnboarding] = React.useState(false)
  const busyRowRef = React.useRef<string | null>(null)
  const canSelect = canEdit || canPublish
  const connectedAccountCount = data.activeSet?.accounts.length ?? 0
  const showAudienceOnboarding =
    data.query.onboarding === 'audience' && !dismissedOnboarding && (canEdit || canManageSets)

  const accountById = React.useMemo(() => {
    const map = new Map<string, SetAccount>()
    for (const connection of data.activeSet?.accounts ?? []) map.set(connection.id, connection)
    return map
  }, [data.activeSet?.accounts])

  const tagById = React.useMemo(() => {
    const map = new Map<string, WriteLibrary['tags'][number]>()
    for (const tag of data.tags) map.set(tag.id, tag)
    return map
  }, [data.tags])

  const resolveDestinations = (ids: readonly string[]) => {
    const matched: SetAccount[] = []
    for (const id of ids) {
      const connection = accountById.get(id)
      if (connection) matched.push(connection)
    }
    return matched
  }

  const resolveTags = (ids: readonly string[]) => {
    const matched: WriteLibrary['tags'][number][] = []
    for (const id of ids) {
      const tag = tagById.get(id)
      if (tag) matched.push(tag)
    }
    return matched
  }

  const allShownSelected =
    shownLibrary.length > 0 && shownLibrary.every((draft) => selectedSet.has(draft.id))
  const someShownSelected =
    !allShownSelected && shownLibrary.some((draft) => selectedSet.has(draft.id))
  const toggleSelectAll = () => {
    if (allShownSelected) {
      clearSelection()
    } else {
      setSelected(shownLibrary.map((draft) => draft.id))
    }
  }

  const restoreArchived = async (draft: LibraryDraft) => {
    if (busyRowRef.current) return
    busyRowRef.current = draft.id
    setBusyRow(draft.id)
    try {
      const fresh = await draftsApi.get(draft.id)
      await draftsApi.save(draft.id, { baseVersion: fresh.version, status: 'draft' })
      toast.success('Restored from archive.')
      router.refresh()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : 'Could not restore draft.')
    } finally {
      busyRowRef.current = null
      setBusyRow(null)
    }
  }

  const repurposePublished = async (draft: LibraryDraft) => {
    if (busyRowRef.current) return
    busyRowRef.current = draft.id
    setBusyRow(draft.id)
    try {
      await createWritingDraft(
        {
          channelConnectionIds: carriedChannels(data.activeSet),
          kind: 'repurpose',
          socialSetId: data.activeSet?.id,
          target: { sourceDraftId: draft.id },
        },
        (id) => router.push(draftHref(id, data.activeSet?.id)),
        beforeLeaveRef.current ?? undefined
      )
    } finally {
      busyRowRef.current = null
      setBusyRow(null)
    }
  }

  const setScope = data.activeSet ? `?set=${encodeURIComponent(data.activeSet.id)}` : ''
  const activeAccount = data.query.account ? accountById.get(data.query.account) : undefined
  const activeFilterChips = (
    [
      {
        key: 'account',
        label: data.query.account
          ? (activeAccount?.displayName ?? activeAccount?.handle ?? 'Account')
          : undefined,
      },
      { key: 'kind', label: data.query.kind ? KIND_LABELS[data.query.kind] : undefined },
      {
        key: 'tag',
        label: data.query.tag ? (tagById.get(data.query.tag)?.name ?? 'Tag') : undefined,
      },
    ] as const
  ).filter((filter) => filter.label && (tab !== 'queue' || filter.key === 'account'))
  const hasDateFilter = Boolean(data.query.from || data.query.to)
  const failedTotal = data.failedCount || data.library.length

  return (
    <div
      className="flex w-full min-w-0 flex-col px-4 pt-5 pb-20 md:px-8 md:py-6"
      data-posts-workspace="true"
      data-testid="write-rail"
    >
      {/* Header: title, profile switcher, and primary actions */}
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <h1 className="text-heading font-medium text-foreground">Posts</h1>
          <div className="min-w-0 max-w-full" data-tour-id="write-brand">
            <SocialSetSwitcher className="w-auto max-w-[min(100%,20rem)] overflow-hidden sm:max-w-sm" />
          </div>
          {data.activeSet ? (
            <Button
              onClick={() => openBrandSettings('scheduling')}
              size="sm"
              type="button"
              variant="ghost"
            >
              Profile settings
            </Button>
          ) : null}
          <ProductTourButton label="Take the Publish tour" tourId="publish" />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button asChild size="sm" variant="outline">
            <Link href={`/publish/calendar${setScope}`}>
              <CalendarIcon aria-hidden="true" className="size-3.5" />
              Calendar
            </Link>
          </Button>
          {canEdit ? (
            <Button asChild size="sm" variant="outline">
              <Link data-tour-id="write-bulk" href={`/publish/batches${setScope}`}>
                Bulk tools
              </Link>
            </Button>
          ) : null}
          {canEdit ? <NewDraftMenu compact /> : null}
        </div>
      </header>

      {/* Studio onboarding welcome card (?onboarding=audience) */}
      {showAudienceOnboarding ? (
        <AudienceOnboardingCard
          activeSet={data.activeSet}
          canEdit={canEdit}
          canManageSets={canManageSets}
          connectedAccountCount={connectedAccountCount}
          onDismiss={() => {
            setDismissedOnboarding(true)
            setQuery({ onboarding: undefined })
          }}
          onStartDraft={startDraft}
        />
      ) : null}

      {/* Single-row lifecycle tabs with live server counts */}
      <div className="mt-4 border-b border-border" data-tour-id="write-tabs">
        <div
          aria-label="Library"
          className="-my-1 flex items-center gap-1 overflow-x-auto py-1 [scrollbar-width:none]"
          role="tablist"
        >
          {visibleTabs.map((item, index) => {
            const count = tabBadgeCount(item.tab, data)
            const active = tab === item.tab
            return (
              <Button
                aria-controls={`${tabsId}-panel`}
                aria-selected={active}
                className={cn(
                  'flex h-10 shrink-0 items-center gap-1.5 px-3 py-2.5 text-ui transition-colors focus-visible:outline-offset-[-2px]',
                  active
                    ? 'font-medium text-foreground shadow-[inset_0_-2px_0_var(--foreground)]'
                    : 'text-muted-foreground hover:text-foreground'
                )}
                data-testid={`library-tab-${item.tab}`}
                id={`${tabsId}-tab-${item.tab}`}
                key={item.tab}
                onClick={() => selectTab(item.tab)}
                onKeyDown={(event) => onTabKeyDown(event, index)}
                ref={(node) => {
                  tabRefs.current[item.tab] = node
                }}
                role="tab"
                size={null}
                tabIndex={active ? 0 : -1}
                type="button"
                variant="custom"
              >
                <span>{item.label}</span>
                {item.tab === 'failed' && data.failedCount > 0 ? (
                  <span
                    aria-hidden="true"
                    className="rounded-full bg-red-500/12 px-1.5 py-0.5 text-[0.6875rem] leading-none font-semibold text-red-700 tabular-nums dark:text-red-300"
                    data-testid="failed-count"
                  >
                    {data.failedCount}
                  </span>
                ) : count !== null && count > 0 ? (
                  <span
                    aria-hidden="true"
                    className={cn(
                      'rounded-full px-1.5 py-0.5 text-[0.6875rem] leading-none font-medium tabular-nums',
                      active
                        ? 'bg-foreground/[0.08] text-foreground'
                        : 'bg-foreground/[0.05] text-muted-foreground'
                    )}
                  >
                    {count}
                  </span>
                ) : null}
              </Button>
            )
          })}
        </div>
      </div>

      {/* Filter toolbar + contextual toggles + list/cards layout switcher */}
      <div className="mt-4 flex flex-wrap items-start gap-2">
        <div className="w-full min-w-0 sm:w-auto sm:min-w-64 sm:flex-1">
          <LibraryFilters
            className="px-0 pt-0"
            dateRangeClassName="px-0"
            onManageTags={() => setManagingTags(true)}
            showTagClear={false}
          />
        </div>
        {tab === 'drafts' && queuedInList > 0 ? (
          <Button
            aria-pressed={hideQueued}
            className={cn(hideQueued && 'border-sky-400/50 text-sky-700 dark:text-sky-200')}
            onClick={() => setHideQueued((current) => !current)}
            size="sm"
            type="button"
            variant="outline"
          >
            {hideQueued
              ? `Showing unscheduled (${shownLibrary.length})`
              : `Hide scheduled (${queuedInList})`}
          </Button>
        ) : null}
        {tab !== 'queue' ? (
          <div
            aria-label="Layout"
            className="flex shrink-0 items-center rounded-md border border-border bg-card p-0.5"
            role="group"
          >
            <Button
              aria-label="List view"
              aria-pressed={layout === 'list'}
              className={cn(
                'grid size-7 place-items-center rounded-[5px] transition-colors',
                layout === 'list'
                  ? 'bg-foreground/[0.08] text-foreground'
                  : 'text-muted-foreground hover:text-foreground'
              )}
              data-testid="posts-layout-list"
              onClick={() => writeSavedLayout('list')}
              size={null}
              type="button"
              variant="custom"
            >
              <ListBulletsIcon aria-hidden="true" className="size-4" />
            </Button>
            <Button
              aria-label="Card view"
              aria-pressed={layout === 'cards'}
              className={cn(
                'grid size-7 place-items-center rounded-[5px] transition-colors',
                layout === 'cards'
                  ? 'bg-foreground/[0.08] text-foreground'
                  : 'text-muted-foreground hover:text-foreground'
              )}
              data-testid="posts-layout-cards"
              onClick={() => writeSavedLayout('cards')}
              size={null}
              type="button"
              variant="custom"
            >
              <SquaresFourIcon aria-hidden="true" className="size-4" />
            </Button>
          </div>
        ) : null}
      </div>

      {/* Active filter chips */}
      {activeFilterChips.length > 0 || hasDateFilter ? (
        <div aria-label="Active filters" className="mt-2.5 flex flex-wrap items-center gap-1.5">
          {activeFilterChips.map((filter) => (
            <Button
              aria-label={`Remove ${filter.label} filter`}
              key={filter.key}
              onClick={() => setQuery({ [filter.key]: undefined })}
              size="sm"
              type="button"
              variant="outline"
            >
              {filter.label}
              <XIcon aria-hidden="true" className="size-3.5" />
            </Button>
          ))}
          {hasDateFilter ? (
            <Button
              aria-label="Remove date filter"
              onClick={() => setQuery({ from: undefined, to: undefined })}
              size="sm"
              type="button"
              variant="outline"
            >
              {data.query.from && data.query.to
                ? `${data.query.from} – ${data.query.to}`
                : (data.query.from ?? data.query.to)}
              <XIcon aria-hidden="true" className="size-3.5" />
            </Button>
          ) : null}
          <Button onClick={() => setQuery(NO_FILTERS)} size="sm" type="button" variant="ghost">
            Clear filters
          </Button>
        </div>
      ) : null}

      {/* Bulk actions bar */}
      {canSelect && selected.length > 0 ? (
        <BulkBar
          className="mx-0 mt-3"
          key={scheduling ? 'series' : 'selection'}
          onDone={clearSelection}
          onSchedulerClosed={() => setScheduling(false)}
          openScheduler={scheduling}
          selected={selected}
        />
      ) : null}

      {/* Contextual banners for Failed and Scheduled tabs */}
      {tab === 'failed' && canPublish && data.library.length > 0 ? (
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-red-500/25 bg-red-500/[0.05] px-4 py-2.5 text-caption">
          <span className="text-red-700 dark:text-red-300">
            {failedTotal} {failedTotal === 1 ? 'post needs' : 'posts need'} attention before going
            live.
          </span>
          <RetryAllFailed draftIds={data.library.map((draft) => draft.id)} />
        </div>
      ) : null}

      {tab === 'scheduled' ? (
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-4 py-2 text-caption text-muted-foreground">
          <span>
            Showing upcoming scheduled and publishing posts in{' '}
            <span className="text-foreground">
              {(data.activeSet?.timeZone ?? 'UTC').replaceAll('_', ' ')}
            </span>
            {!data.query.sort || data.query.sort === 'scheduled_asc' ? ' · soonest first' : ''}.
          </span>
          <div className="flex items-center gap-3">
            <Link
              className="text-foreground underline-offset-4 hover:underline"
              href="/settings/queue-schedule"
            >
              Queue schedule
            </Link>
            <Link
              className="text-foreground underline-offset-4 hover:underline"
              href={`/publish/calendar${setScope}`}
            >
              Open calendar
            </Link>
          </div>
        </div>
      ) : null}

      {/* Main list / cards / queue content */}
      <section
        aria-labelledby={`${tabsId}-tab-${tab}`}
        className="mt-4"
        id={`${tabsId}-panel`}
        role="tabpanel"
      >
        {tab === 'queue' ? (
          <div className="rounded-xl border border-border bg-card pb-2">
            <QueueList />
          </div>
        ) : libraryPending ? (
          <div
            aria-busy="true"
            className="grid gap-2.5 rounded-xl border border-border bg-card p-4"
            role="status"
          >
            <span className="sr-only">Loading posts</span>
            {[0, 1, 2, 3, 4].map((row) => (
              <Skeleton className="h-14 w-full" key={row} />
            ))}
          </div>
        ) : libraryError ? (
          <div
            className="flex flex-col items-center justify-center rounded-xl border border-border bg-card px-6 py-12 text-center"
            role="alert"
          >
            <p className="max-w-md text-ui text-red-700 dark:text-red-300">{libraryError}</p>
            <Button
              className="mt-4"
              onClick={retryLibrary}
              size="sm"
              type="button"
              variant="outline"
            >
              Try again
            </Button>
          </div>
        ) : shownLibrary.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-xl border border-border bg-card px-6 py-12 text-center">
            <p className="max-w-md text-ui text-muted-foreground">
              {filtered
                ? 'Nothing matches these filters.'
                : tab === 'drafts' && hideQueued && queuedInList > 0
                  ? 'Every draft here is already scheduled. Show scheduled drafts or start a new one.'
                  : EMPTY_TAB_MESSAGES[tab]}
            </p>
            <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
              {filtered ? (
                <Button
                  onClick={() => setQuery(NO_FILTERS)}
                  size="sm"
                  type="button"
                  variant="outline"
                >
                  Clear filters
                </Button>
              ) : tab === 'drafts' && hideQueued && queuedInList > 0 ? (
                <Button
                  onClick={() => setHideQueued(false)}
                  size="sm"
                  type="button"
                  variant="outline"
                >
                  Show scheduled drafts
                </Button>
              ) : canEdit && tab !== 'archived' && tab !== 'failed' ? (
                <Button onClick={startDraft} size="sm" type="button" variant="outline">
                  Start a new post
                </Button>
              ) : null}
            </div>
          </div>
        ) : layout === 'cards' ? (
          <div className="space-y-3">
            {canSelect ? (
              <div className="flex items-center justify-between gap-2 px-1 text-caption text-muted-foreground">
                <div className="flex items-center gap-2">
                  <Checkbox
                    aria-label="Select all posts on page"
                    checked={allShownSelected ? true : someShownSelected ? 'indeterminate' : false}
                    onCheckedChange={toggleSelectAll}
                  />
                  <span>
                    {selected.length > 0
                      ? `${selected.length} selected`
                      : `${shownLibrary.length} ${shownLibrary.length === 1 ? 'post' : 'posts'}`}
                  </span>
                </div>
              </div>
            ) : null}
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {shownLibrary.map((draft) => {
                const shown = { ...draft, ...saved[draft.id] }
                const destinations = resolveDestinations(shown.channelConnectionIds)
                const tags = resolveTags(draft.tagIds)
                const isSelected = selectedSet.has(draft.id)
                const showingLinks = Boolean(expandedLinks[draft.id])
                return (
                  <article
                    className={cn(
                      'group/row flex flex-col rounded-xl border border-border bg-card p-4 transition-colors hover:border-foreground/20',
                      isSelected && 'border-sky-400/60 bg-sky-400/[0.04]'
                    )}
                    data-selecting={selected.length > 0 || undefined}
                    data-testid="draft-row"
                    key={draft.id}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        {canSelect ? (
                          <Checkbox
                            aria-label={`Select ${draftName(shown)}`}
                            checked={isSelected}
                            onCheckedChange={() => select(draft.id, false)}
                          />
                        ) : null}
                        {shown.pinned ? (
                          <PushPinIcon
                            aria-label="Pinned"
                            className="size-3.5 shrink-0 text-sky-700 dark:text-sky-300"
                            role="img"
                          />
                        ) : null}
                        <PostMetaBadges draft={draft} />
                      </div>
                      <DraftRowMenu
                        draft={shown}
                        onSelect={canSelect ? () => select(draft.id, false) : undefined}
                      />
                    </div>

                    <Link
                      className="mt-2.5 flex-1"
                      href={draftHref(draft.id, data.activeSet?.id, undefined, tab)}
                      onClick={(event) => {
                        if (canSelect && (event.shiftKey || selected.length > 0)) {
                          event.preventDefault()
                          select(draft.id, event.shiftKey)
                        }
                      }}
                    >
                      {shown.title && shown.title !== 'Untitled draft' ? (
                        <p className="truncate text-ui font-medium text-foreground">
                          {shown.title}
                        </p>
                      ) : null}
                      <p className="mt-0.5 line-clamp-3 text-ui leading-snug text-foreground/90">
                        {shown.excerpt || (
                          <span className="text-muted-foreground">{draftName(shown)}</span>
                        )}
                      </p>
                    </Link>

                    <div className="mt-3">
                      <RowStatus
                        draft={draft}
                        fallback={
                          <Badge variant="secondary">
                            {draft.status === 'archived' ? 'Archived' : 'Draft'}
                          </Badge>
                        }
                      />
                    </div>

                    {tags.length > 0 ? (
                      <div className="mt-2 flex flex-wrap gap-1">
                        {tags.map((tag) => (
                          <TagChip key={tag.id} tag={tag} />
                        ))}
                      </div>
                    ) : null}

                    <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2.5 text-caption text-muted-foreground">
                      <DestinationIcons destinations={destinations} emptyLabel="No account" />
                      <div className="flex items-center gap-2">
                        {tab === 'posted' && draft.publishedPosts > 0 ? (
                          <Button
                            aria-expanded={showingLinks}
                            className="h-6 px-1.5 text-[0.6875rem] text-sky-700 underline dark:text-sky-300"
                            onClick={() =>
                              setExpandedLinks((curr) => ({ ...curr, [draft.id]: !curr[draft.id] }))
                            }
                            size={null}
                            type="button"
                            variant="ghost"
                          >
                            {showingLinks ? 'Hide the links' : 'Where it went live'}
                          </Button>
                        ) : null}
                        {tab === 'archived' && canEdit ? (
                          <Button
                            disabled={busyRow !== null}
                            onClick={() => void restoreArchived(draft)}
                            size="sm"
                            type="button"
                            variant="outline"
                          >
                            Restore
                          </Button>
                        ) : tab === 'posted' && canEdit ? (
                          <Button
                            disabled={busyRow !== null}
                            onClick={() => void repurposePublished(draft)}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Repurpose
                          </Button>
                        ) : (
                          <span className="tabular-nums" title="Last edited">
                            {hydrated ? `Edited ${since(shown.updatedAt, now)}` : null}
                          </span>
                        )}
                      </div>
                    </div>
                    {showingLinks ? (
                      <div className="mt-2">
                        <DraftPostLinks draftId={draft.id} />
                      </div>
                    ) : null}
                  </article>
                )
              })}
            </div>
          </div>
        ) : (
          <div className="overflow-hidden rounded-xl border border-border bg-card">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  {canSelect ? (
                    <TableHead className="w-10 ps-4">
                      <Checkbox
                        aria-label="Select all posts on page"
                        checked={
                          allShownSelected ? true : someShownSelected ? 'indeterminate' : false
                        }
                        onCheckedChange={toggleSelectAll}
                      />
                    </TableHead>
                  ) : null}
                  <TableHead className={cn(!canSelect && 'ps-4')}>Post</TableHead>
                  <TableHead className="hidden w-40 md:table-cell">Platforms</TableHead>
                  <TableHead className="hidden w-56 lg:table-cell">Status</TableHead>
                  <TableHead className="hidden w-32 text-end sm:table-cell">Updated</TableHead>
                  <TableHead className="w-px pe-4 text-end whitespace-nowrap">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {shownLibrary.map((draft) => {
                  const shown = { ...draft, ...saved[draft.id] }
                  const destinations = resolveDestinations(shown.channelConnectionIds)
                  const tags = resolveTags(draft.tagIds)
                  const isSelected = selectedSet.has(draft.id)
                  const showingLinks = Boolean(expandedLinks[draft.id])
                  const statusFallback = (
                    <Badge variant="secondary">
                      {draft.status === 'archived' ? 'Archived' : 'Draft'}
                    </Badge>
                  )
                  return (
                    <TableRow
                      className={cn(
                        'group/row [&>td]:align-top',
                        isSelected && 'bg-sky-400/[0.06] hover:bg-sky-400/[0.08]'
                      )}
                      data-selecting={selected.length > 0 || undefined}
                      data-testid="draft-row"
                      key={draft.id}
                    >
                      {canSelect ? (
                        <TableCell className="w-10 ps-4 pt-3.5">
                          <Checkbox
                            aria-label={`Select ${draftName(shown)}`}
                            checked={isSelected}
                            onCheckedChange={() => select(draft.id, false)}
                          />
                        </TableCell>
                      ) : null}
                      <TableCell
                        className={cn('max-w-0 py-3 whitespace-normal', !canSelect && 'ps-4')}
                      >
                        <Link
                          className="block min-w-0"
                          href={draftHref(draft.id, data.activeSet?.id, undefined, tab)}
                          onClick={(event) => {
                            if (canSelect && (event.shiftKey || selected.length > 0)) {
                              event.preventDefault()
                              select(draft.id, event.shiftKey)
                            }
                          }}
                        >
                          <div className="flex min-w-0 items-start gap-1.5">
                            {shown.pinned ? (
                              <PushPinIcon
                                aria-label="Pinned"
                                className="mt-0.5 size-3.5 shrink-0 text-sky-700 dark:text-sky-300"
                                role="img"
                              />
                            ) : null}
                            <span className="line-clamp-2 min-w-0 break-words text-ui leading-snug text-foreground">
                              {shown.excerpt || (
                                <span className="text-muted-foreground">{draftName(shown)}</span>
                              )}
                            </span>
                          </div>
                          {((shown.title && shown.title !== 'Untitled draft') ||
                            draft.kind !== 'standard' ||
                            draft.media) && (
                            <div className="mt-1 flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-muted-foreground">
                              <PostMetaBadges draft={draft} />
                              {shown.title && shown.title !== 'Untitled draft' ? (
                                <span className="min-w-0 max-w-full truncate">{shown.title}</span>
                              ) : null}
                            </div>
                          )}
                        </Link>
                        {/* Compact metadata on narrower viewports where separate columns collapse. */}
                        <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 lg:hidden">
                          <div className="md:hidden">
                            <DestinationIcons destinations={destinations} emptyLabel="No account" />
                          </div>
                          <RowStatus draft={draft} fallback={statusFallback} />
                          <span className="text-caption text-muted-foreground tabular-nums sm:hidden">
                            {hydrated ? since(shown.updatedAt, now) : null}
                          </span>
                        </div>
                        {tags.length > 0 ? (
                          <div className="mt-1.5 flex flex-wrap gap-1">
                            {tags.map((tag) => (
                              <TagChip key={tag.id} tag={tag} />
                            ))}
                          </div>
                        ) : null}
                        {tab === 'posted' && draft.publishedPosts > 0 ? (
                          <Button
                            aria-expanded={showingLinks}
                            className="mt-1.5 h-6 px-0 text-[0.6875rem] text-sky-700 underline dark:text-sky-300"
                            onClick={() =>
                              setExpandedLinks((curr) => ({ ...curr, [draft.id]: !curr[draft.id] }))
                            }
                            size={null}
                            type="button"
                            variant="ghost"
                          >
                            {showingLinks ? 'Hide the links' : 'Where it went live'}
                          </Button>
                        ) : null}
                        {showingLinks ? (
                          <div className="mt-1">
                            <DraftPostLinks draftId={draft.id} />
                          </div>
                        ) : null}
                      </TableCell>
                      <TableCell className="hidden py-3 md:table-cell">
                        <DestinationIcons destinations={destinations} emptyLabel="—" />
                      </TableCell>
                      <TableCell className="hidden py-3 whitespace-normal lg:table-cell">
                        <div className="-mt-1">
                          <RowStatus draft={draft} fallback={statusFallback} />
                        </div>
                      </TableCell>
                      <TableCell className="hidden py-3 text-end text-caption text-muted-foreground tabular-nums sm:table-cell">
                        {hydrated ? since(shown.updatedAt, now) : null}
                      </TableCell>
                      <TableCell className="pe-4 py-2.5 text-end whitespace-nowrap">
                        <div className="flex items-center justify-end gap-1">
                          {tab === 'archived' && canEdit ? (
                            <Button
                              disabled={busyRow !== null}
                              onClick={() => void restoreArchived(draft)}
                              size="sm"
                              type="button"
                              variant="outline"
                            >
                              Restore
                            </Button>
                          ) : tab === 'posted' && canEdit ? (
                            <Button
                              className="transition-opacity [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover/row:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100"
                              disabled={busyRow !== null}
                              onClick={() => void repurposePublished(draft)}
                              size="sm"
                              type="button"
                              variant="ghost"
                            >
                              Repurpose
                            </Button>
                          ) : null}
                          <DraftRowMenu
                            draft={shown}
                            onSelect={canSelect ? () => select(draft.id, false) : undefined}
                          />
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}

        {/* Cursor pagination */}
        {tab !== 'queue' && data.hasMore ? (
          <div className="mt-4 flex justify-center" role="status">
            <Button
              disabled={loadingMore}
              onClick={() => void loadMore()}
              size="sm"
              type="button"
              variant="outline"
            >
              {loadingMore ? 'Loading more…' : 'Load more posts'}
            </Button>
          </div>
        ) : null}
      </section>

      {managingTags && data.activeSet ? (
        <TagManager onClose={() => setManagingTags(false)} setId={data.activeSet.id} />
      ) : null}
    </div>
  )
}
