'use client'

import * as React from 'react'
import { registerNavigationGuard } from '@/lib/platform/navigation-guard'
import { usePathname, useRouter, useSearchParams } from 'next/navigation'
import type { WriteData } from '@/app/[locale]/publish/write-data'
import {
  defaultSortForTab,
  draftHref,
  libraryDraft,
  libraryQuery,
  libraryRange,
} from '@/lib/write/library'
import type { DraftWire } from '@/lib/content-drafts/client'
import { toast } from 'sonner'
import { platformHref } from '@/lib/platform/navigation'
import { SOCIAL_SET_COOKIE } from '@/lib/settings/appearance'
import { blankDraftContext } from '@/lib/write/composing-session'
import { startBlankDraft } from './pending-draft'
import type { Shortcut } from './shortcuts'

// The draft URL lives with the library helpers, so a link to a draft does not load the composer.
export { draftHref }

/** An editor command as the palette lists it. */
export type EditorCommandEntry = {
  id: string
  label: string
  shortcut?: Pick<Shortcut, 'alt' | 'key' | 'mod' | 'shift'>
  run: () => void
}

/**
 * Write's shared client state (RFC 025): the library the page loaded, and
 * helpers to change the URL state it is filtered by. Panels and dialogs are
 * UI state only; nothing here is saved with a draft.
 */

/** The library a Write page loaded. */
export type WriteLibrary = WriteData

/** A profile as the browser holds it. */
export type WriteSet = WriteData['sets'][number]

/** One action of the open draft, as the command palette lists it. */
export type DraftCommand = {
  label: string
  run: () => void
  /** The shortcut that runs it, as the composer shows it. */
  shortcut?: string
}

/** A draft row in the library. */
export type LibraryDraft = WriteData['library'][number]

/** A set's tag in the library. */
export type LibraryTag = WriteData['tags'][number]

type WriteContextValue = {
  data: WriteLibrary
  /** The draft open in the main area, if any. */
  activeId?: string
  canEdit: boolean
  canManageSets: boolean
  canPublish: boolean
  canReview: boolean
  /** Update the library's URL state; undefined removes a key. */
  setQuery: (next: Record<string, string | undefined>) => void
  /** The draft list as last saved or edited here: the open draft's line stays current. */
  showSaved: (draft: { id: string } & DraftLine) => void
  hideDraft: (id: string) => void
  beforeLeaveRef: React.MutableRefObject<(() => Promise<void>) | null>
  /** Opens the mounted composer's preview without navigation or an editor remount. */
  openPreviewRef: React.MutableRefObject<(() => void) | null>
  /** The open draft's actions, as its composer offers them, for the command palette. */
  draftCommandsRef: React.MutableRefObject<DraftCommand[]>
  /** Archives or restores the open draft through its composer, which keeps its version. */
  archiveRef: React.MutableRefObject<((status: 'draft' | 'archived') => Promise<void>) | null>
  /** Syncs the mounted composer after an external rail/bulk mutation updates the active draft. */
  syncActiveRef: React.MutableRefObject<((saved?: DraftWire) => Promise<void> | void) | null>
  /** The open editor's commands (composer/commands.tsx), for the command palette. */
  editorCommandsRef: React.MutableRefObject<(() => EditorCommandEntry[]) | null>
  /** Save the open draft and start a blank one on its accounts (Save draft & new). */
  nextDraftRef: React.MutableRefObject<(() => void) | null>
  saved: Record<string, DraftLine>
  /** The list for the chosen tab or search is still loading. */
  libraryPending: boolean
  /** Non-null message when the last client-side tab/search fetch failed. */
  libraryError: string | null
  /** Re-runs the current client-side tab/search fetch after an error. */
  retryLibrary: () => void
  /** Loads the next cursor page of drafts into the current view. */
  loadMore: () => Promise<void>
  /** True while the next cursor page is fetching. */
  loadingMore: boolean
}

/** What this browser knows about a draft's row before the server's list does. */
type DraftLine = {
  channelConnectionIds?: string[]
  excerpt?: string
  pinned?: boolean
  title?: string
  updatedAt?: string
}

const WriteContext = React.createContext<WriteContextValue | null>(null)

const TABS = [
  'all',
  'drafts',
  'scheduled',
  'queue',
  'in_review',
  'posted',
  'failed',
  'archived',
] as const

/** The Write context; every Write component sits inside a provider. */
export function useWrite(): WriteContextValue {
  const value = React.useContext(WriteContext)
  if (!value) throw new Error('useWrite outside WriteProvider')
  return value
}

/** Provides the library and its URL state to the Write components. */
export function WriteProvider({
  activeId,
  canEdit,
  canManageSets,
  canPublish,
  canReview,
  children,
  data,
}: {
  activeId?: string
  canEdit: boolean
  canManageSets: boolean
  canPublish: boolean
  canReview: boolean
  children: React.ReactNode
  data: WriteLibrary
}) {
  const router = useRouter()
  const pathname = usePathname()
  const params = useSearchParams()
  const beforeLeaveRef = React.useRef<(() => Promise<void>) | null>(null)
  const openPreviewRef = React.useRef<(() => void) | null>(null)
  const draftCommandsRef = React.useRef<DraftCommand[]>([])
  const archiveRef = React.useRef<((status: 'draft' | 'archived') => Promise<void>) | null>(null)
  const syncActiveRef = React.useRef<((saved?: DraftWire) => Promise<void> | void) | null>(null)
  const editorCommandsRef = React.useRef<(() => EditorCommandEntry[]) | null>(null)
  const nextDraftRef = React.useRef<(() => void) | null>(null)
  React.useEffect(() => registerNavigationGuard(() => beforeLeaveRef.current?.()), [])
  // The server reads the remembered set's library alongside the set list, so
  // a person who never chose a set gets the open one. The cookie is shared by
  // every workspace, so a set chosen anywhere is never replaced here.
  const activeSetId = data.activeSet?.id
  React.useEffect(() => {
    const remembered = document.cookie
      .split('; ')
      .some((cookie) => cookie.startsWith(`${SOCIAL_SET_COOKIE}=`))
    if (activeSetId && !remembered) rememberSet(activeSetId)
  }, [activeSetId])
  React.useEffect(() => {
    const guard = (event: MouseEvent) => {
      const target = event.target as Element | null
      const link = target?.closest<HTMLAnchorElement>('a[href]')
      if (
        !link ||
        event.defaultPrevented ||
        event.button !== 0 ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        event.altKey ||
        link.target ||
        link.download
      )
        return
      if (link.closest('[data-selecting="true"]')) return
      const url = new URL(link.href)
      if (
        url.origin !== window.location.origin ||
        url.pathname === window.location.pathname ||
        !beforeLeaveRef.current
      )
        return
      event.preventDefault()
      event.stopPropagation()
      void beforeLeaveRef
        .current()
        .then(() => router.push(url.pathname + url.search + url.hash))
        .catch(() => {})
    }
    document.addEventListener('click', guard, true)
    return () => document.removeEventListener('click', guard, true)
  }, [router])
  const [removed, setRemoved] = React.useState<string[]>([])
  const hideDraft = React.useCallback(
    (id: string) => {
      // A confirmed deletion must not try to flush the now-missing draft on its way out.
      if (id === activeId) beforeLeaveRef.current = null
      setRemoved((current) => [...current, id])
    },
    [activeId]
  )
  const [saved, setSaved] = React.useState<WriteContextValue['saved']>({})
  const [query] = React.useState(() => libraryQuery(() => window.location.search))
  // Any committed URL, ours or back/forward, is the query from here on.
  React.useEffect(() => query.settle(), [params, pathname, query])
  const setQuery = React.useCallback(
    (next: Record<string, string | undefined>) => {
      const { navigate, search } = query.change(next)
      const href = `${pathname}${search ? `?${search}` : ''}`
      if (navigate) router.replace(href, { scroll: false })
      else window.history.replaceState(null, '', href)
    },
    [pathname, query, router]
  )
  const showSaved = React.useCallback<WriteContextValue['showSaved']>(
    ({ id, ...draft }) =>
      setSaved((current) => ({ ...current, [id]: { ...current[id], ...draft } })),
    []
  )
  // A pin shows at once, until the server's list arrives; from then on, it is the server's.
  React.useEffect(
    () =>
      setSaved((current) =>
        Object.values(current).some((line) => line.pinned !== undefined)
          ? Object.fromEntries(
              Object.entries(current).map(([id, line]) => {
                const next = { ...line }
                delete next.pinned
                return [id, next]
              })
            )
          : current
      ),
    [data]
  )
  const search = params.get('q') ?? ''
  // Tabs switch in the browser: Drafts and Queue share the loaded list, others load as JSON.
  const tab = TABS.find((item) => item === params.get('tab')) ?? 'drafts'
  const view = tab === 'queue' ? 'drafts' : tab
  const loaded = view === (data.query.tab === 'queue' ? 'drafts' : data.query.tab)
  const [results, setResults] = React.useState<{
    counts?: WriteLibrary['counts']
    error?: boolean
    failedCount?: number
    hasMore: boolean
    items: LibraryDraft[]
    key: string
    nextCursor: string | null
  } | null>(null)
  const [extraPages, setExtraPages] = React.useState<{
    items: LibraryDraft[]
    key: string
    nextCursor: string | null
  } | null>(null)
  const [loadingMore, setLoadingMore] = React.useState(false)
  const [fetchNonce, setFetchNonce] = React.useState(0)
  const loadMoreAbortRef = React.useRef<AbortController | null>(null)
  const searchQuery = new URLSearchParams({ limit: '100', search })
  // All leaves the view out, which leaves out only archived drafts.
  if (view !== 'all') searchQuery.set('view', view)
  if (data.query.account) searchQuery.set('connectionId', data.query.account)
  for (const [key, at] of Object.entries(
    libraryRange(data.query, data.activeSet?.timeZone ?? 'UTC')
  ))
    searchQuery.set(key, at)
  if (data.activeSet) searchQuery.set('socialSetId', data.activeSet.id)
  if (data.query.kind) searchQuery.set('kind', data.query.kind)
  const effectiveSort = data.query.sort ?? defaultSortForTab(tab)
  if (effectiveSort) searchQuery.set('sort', effectiveSort)
  if (data.experiments.tags && data.query.tag) searchQuery.set('tagId', data.query.tag)
  const searchKey = searchQuery.toString()
  // Abort any in-flight pagination and reset appended pages whenever data or query changes.
  React.useEffect(() => {
    loadMoreAbortRef.current?.abort()
    loadMoreAbortRef.current = null
    setLoadingMore(false)
    setExtraPages(null)
    return () => {
      loadMoreAbortRef.current?.abort()
      loadMoreAbortRef.current = null
    }
  }, [data, searchKey])
  // Another tab, or a search past the loaded page, comes from the drafts API.
  const fetched = !loaded || Boolean(search && data.hasMore)
  const retryLibrary = React.useCallback(() => {
    setResults(null)
    setFetchNonce((n) => n + 1)
  }, [])
  React.useEffect(() => {
    if (!fetched) return
    // Clear any stale error entry for this tab so returning to a failed tab shows skeletons while refetching.
    setResults((current) => (current?.error && current.key === searchKey ? null : current))
    // Search beyond the loaded page, or load another tab, through JSON without remounting the route.
    const controller = new AbortController()
    void fetch(`/api/v1/content-drafts?${searchKey}`, { signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) throw new Error('Search failed. Try again.')
        const page = (await response.json()) as {
          counts?: WriteLibrary['counts']
          failedCount?: number
          items: DraftWire[]
          nextCursor: string | null
          pinned: DraftWire[]
        }
        if (!controller.signal.aborted)
          setResults({
            counts: page.counts ?? undefined,
            error: false,
            failedCount: page.failedCount,
            hasMore: page.nextCursor !== null,
            items: [...page.pinned, ...page.items].map(libraryDraft),
            key: searchKey,
            nextCursor: page.nextCursor,
          })
      })
      .catch(() => {
        if (controller.signal.aborted) return
        toast.error(
          loaded
            ? 'Search failed. Showing matches from loaded drafts.'
            : 'This list could not load. Try again.'
        )
        // A tab with nothing loaded stops showing its loading rows and surfaces a retryable error.
        if (!loaded)
          setResults({ error: true, hasMore: false, items: [], key: searchKey, nextCursor: null })
      })
    return () => controller.abort()
    // A refreshed page (after an archive, restore or pin) reloads the fetched list too.
  }, [data, fetched, fetchNonce, loaded, searchKey])
  const activeRemote = fetched && results?.key === searchKey ? results : null
  const activeExtra = extraPages?.key === searchKey ? extraPages : null
  const currentNextCursor =
    activeExtra !== null
      ? activeExtra.nextCursor
      : activeRemote !== null
        ? activeRemote.nextCursor
        : !fetched && loaded
          ? data.nextCursor
          : null
  const libraryPending = !loaded && !activeRemote
  const libraryError =
    !loaded && activeRemote?.error ? 'This list could not load. Try again.' : null
  const loadMore = React.useCallback(async () => {
    if (loadMoreAbortRef.current || !currentNextCursor) return
    const controller = new AbortController()
    loadMoreAbortRef.current = controller
    setLoadingMore(true)
    try {
      const nextParams = new URLSearchParams(searchKey)
      nextParams.set('cursor', currentNextCursor)
      const response = await fetch(`/api/v1/content-drafts?${nextParams}`, {
        signal: controller.signal,
      })
      if (!response.ok) throw new Error('Could not load more posts. Try again.')
      const page = (await response.json()) as {
        items: DraftWire[]
        nextCursor: string | null
      }
      if (controller.signal.aborted || loadMoreAbortRef.current !== controller) return
      const added = page.items.map(libraryDraft)
      setExtraPages((current) => {
        const prev = current?.key === searchKey ? current.items : []
        const seen = new Set(prev.map((item) => item.id))
        return {
          items: [...prev, ...added.filter((item) => !seen.has(item.id))],
          key: searchKey,
          nextCursor: page.nextCursor,
        }
      })
    } catch (error) {
      if (controller.signal.aborted || loadMoreAbortRef.current !== controller) return
      toast.error(error instanceof Error ? error.message : 'Could not load more posts.')
    } finally {
      if (loadMoreAbortRef.current === controller) {
        loadMoreAbortRef.current = null
        setLoadingMore(false)
      }
    }
  }, [currentNextCursor, searchKey])
  const searchSaved = search ? saved : null
  const visibleData = React.useMemo(() => {
    const baseItems = activeRemote?.items ?? (loaded ? data.library : [])
    const combined = activeExtra
      ? (() => {
          const baseIds = new Set(baseItems.map((base) => base.id))
          return [...baseItems, ...activeExtra.items.filter((item) => !baseIds.has(item.id))]
        })()
      : baseItems
    const removedSet = removed.length > 0 ? new Set(removed) : null
    const needle = search ? search.toLocaleLowerCase() : ''
    const filteredLibrary =
      !removedSet && !needle
        ? combined
        : combined.filter((draft) => {
            if (removedSet?.has(draft.id)) return false
            if (!needle) return true
            const latest = searchSaved?.[draft.id]
            return `${latest?.title ?? draft.title} ${draft.searchText} ${latest?.excerpt ?? ''}`
              .toLocaleLowerCase()
              .includes(needle)
          })
    // Keep schedule chronology intact whenever sorted by soonest scheduled; otherwise failed/attention leads.
    const orderedLibrary =
      effectiveSort === 'scheduled_asc'
        ? filteredLibrary
        : [...filteredLibrary].sort(
            (a, b) => Number(b.attentionPosts > 0) - Number(a.attentionPosts > 0)
          )
    return {
      ...data,
      counts: activeRemote?.counts ?? data.counts,
      failedCount: activeRemote?.failedCount ?? data.failedCount,
      hasMore: currentNextCursor !== null,
      library: orderedLibrary,
      nextCursor: currentNextCursor,
      query: { ...data.query, q: search || undefined, tab },
      queue: needle
        ? data.queue.filter((item) => item.caption.toLocaleLowerCase().includes(needle))
        : data.queue,
    }
  }, [
    activeExtra,
    activeRemote,
    currentNextCursor,
    data,
    effectiveSort,
    loaded,
    removed,
    search,
    searchSaved,
    tab,
  ])
  const value = React.useMemo(
    () => ({
      beforeLeaveRef,
      draftCommandsRef,
      openPreviewRef,
      archiveRef,
      syncActiveRef,
      editorCommandsRef,
      nextDraftRef,
      hideDraft,
      activeId,
      canEdit,
      canManageSets,
      canPublish,
      canReview,
      data: visibleData,
      libraryError,
      libraryPending,
      loadMore,
      loadingMore,
      retryLibrary,
      saved,
      setQuery,
      showSaved,
    }),
    [
      activeId,
      canEdit,
      canManageSets,
      canPublish,
      canReview,
      hideDraft,
      visibleData,
      libraryError,
      libraryPending,
      loadMore,
      loadingMore,
      retryLibrary,
      saved,
      setQuery,
      showSaved,
    ]
  )
  return <WriteContext.Provider value={value}>{children}</WriteContext.Provider>
}

/** "now", "5m", "3h", "2d", then a date: how long ago something happened. */
export function since(iso: string, now = Date.now()): string {
  const minutes = Math.round((now - new Date(iso).getTime()) / 60_000)
  if (minutes < 1) return 'now'
  if (minutes < 60) return `${minutes}m`
  if (minutes < 60 * 24) return `${Math.round(minutes / 60)}h`
  if (minutes < 60 * 24 * 7) return `${Math.round(minutes / 60 / 24)}d`
  return new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
}

/** Remember the set chosen last, for the next visit. */
export function rememberSet(id: string): void {
  // biome-ignore lint/suspicious/noDocumentCookie: a plain preference cookie, read by the server
  document.cookie = `${SOCIAL_SET_COOKIE}=${encodeURIComponent(id)}; path=/; max-age=31536000; samesite=lax`
}

/** Save the open document before a programmatic navigation. */
export function useWriteRouter() {
  const router = useRouter()
  const pathname = usePathname()
  const { beforeLeaveRef } = useWrite()
  return React.useMemo(
    () => ({
      ...router,
      push: (...args: Parameters<typeof router.push>) => {
        args[0] = platformHref(pathname, args[0])
        if (!beforeLeaveRef.current) return router.push(...args)
        void beforeLeaveRef
          .current()
          .then(() => router.push(...args))
          .catch(() => {})
      },
      replace: (...args: Parameters<typeof router.replace>) => {
        args[0] = platformHref(pathname, args[0])
        if (!beforeLeaveRef.current) return router.replace(...args)
        void beforeLeaveRef
          .current()
          .then(() => router.replace(...args))
          .catch(() => {})
      },
    }),
    [beforeLeaveRef, pathname, router]
  )
}

/**
 * Start a blank post from Write. With a draft open it is Save draft & new: the
 * open draft is saved and the new one keeps its accounts. Otherwise the post
 * opens on the brand's accounts as `blankDraftContext` picks them, shown above
 * the text before anything is saved.
 */
export function useNewDraft(): () => void {
  const router = useWriteRouter()
  const { beforeLeaveRef, data, nextDraftRef } = useWrite()
  return () => {
    if (nextDraftRef.current) return nextDraftRef.current()
    const context = blankDraftContext(data.activeSet)
    startBlankDraft(
      {
        channelConnectionIds: context.channelConnectionIds,
        // With the brand's defaults the server picks the main platform, as this shows it.
        primaryPlatform: context.channelConnectionIds ? context.primaryPlatform : undefined,
        socialSetId: data.activeSet?.id,
        tagIds: data.experiments.tags && data.query.tag ? [data.query.tag] : undefined,
      },
      (id) => router.push(draftHref(id, data.activeSet?.id)),
      beforeLeaveRef.current ?? undefined,
      {
        accounts: context.accounts,
        choices: data.activeSet?.accounts,
        profile: data.activeSet?.name,
        channel: context.primaryPlatform,
      }
    )
  }
}
