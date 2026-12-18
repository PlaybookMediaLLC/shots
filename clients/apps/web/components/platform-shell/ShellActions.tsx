'use client'

import { useTranslations } from 'next-intl'
import { AddIcon, SearchIcon } from './icons'
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { founderHubDeviceSchema } from 'screenshot-studio-backend-sdk'
import { z } from 'zod'
import { useNewPost } from '@/components/write/pending-draft'
import { loadWork, recentWorkQuery } from '@/components/platform-hub/work'
import { useTRPCClient } from '@/lib/trpc/react'
import { trackFunnelEvent } from '@/lib/analytics'
import { cn } from '@/lib/utils'
import { useKeys } from '@/components/write/shortcuts'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { roleLabels } from '@/lib/auth/role-descriptions'
import { accessAllows, normalizeOrganizationRole, type Permission } from '@/lib/auth/permissions'
import { Input } from '@/components/ui/input'
import {
  CREATE_TOOLS,
  matchesDestination,
  PLATFORM_DESTINATIONS,
  withPublishAccess,
} from '@/lib/platform/navigation'
import {
  getPaletteContextVersion,
  groupPaletteContextActions,
  matchPaletteContextActions,
  type PaletteContextAction,
  readPaletteContextActions,
  subscribePaletteContext,
} from '@/lib/platform/palette-context'
import { settingsRequest } from '@/lib/settings/client'
import { useVoiceSettings } from '@/lib/voice/client'
import { recentPages } from './PageVisits'
import { type PalettePage, palettePages, searchPages, visitedPages } from './palette-pages'
import { SidebarLink } from './SidebarLink'

const founderHubDevicesSchema = z.array(founderHubDeviceSchema)

function useFounderHubConnected(enabled: boolean, userId?: string): boolean {
  const devices = useQuery({
    enabled: enabled && Boolean(userId),
    queryFn: ({ signal }) =>
      settingsRequest('/api/founder-hub/devices', founderHubDevicesSchema, { signal }),
    queryKey: ['founder-hub-devices', userId ?? ''],
    refetchOnWindowFocus: false,
    retry: false,
    staleTime: 5 * 60_000,
  })
  return (devices.data?.length ?? 0) > 0
}

// `permission` is what the destination checks before it creates anything.
// Store screenshots stay on this browser, so any role may make them.
const TOOL_PERMISSIONS: Partial<Record<string, Permission>> = {
  Canvas: 'artifact:edit',
  Screenshot: 'artifact:edit',
  'Story Set': 'artifact:edit',
}
const NEW_ITEMS: { href: string; label: string; paid: boolean; permission?: Permission }[] = [
  ...CREATE_TOOLS.map((tool) => ({
    href: tool.create,
    label: tool.label,
    paid: true,
    permission: TOOL_PERMISSIONS[tool.label],
  })),
  { href: '/publish', label: 'Post', paid: false, permission: 'artifact:edit' },
  { href: '/campaigns/new', label: 'Campaign', paid: true, permission: 'release:create' },
  { href: '/workflows/new', label: 'Workflow', paid: true, permission: 'workspace:update' },
]

/** Search beside the logo or in the mobile header: an icon that opens the unified command palette (⌘K). */
export function SearchButton({
  className,
  testId,
}: {
  className?: string
  testId?: string
} = {}) {
  const t = useTranslations('platformNavigation')
  const keys = useKeys()
  return (
    <Button
      data-platform-action
      data-testid={testId}
      data-tour-id="search"
      variant="ghost"
      size={null}
      className={cn(
        'touch-hitbox grid size-8 place-items-center rounded-full p-0 text-muted-foreground hover:text-foreground',
        className
      )}
      aria-label={t('searchCommands')}
      title={`${t('searchCommands')} (${keys.label({ key: 'k', mod: true })})`}
      onClick={() => window.dispatchEvent(new Event('shots:search'))}
    >
      <SearchIcon className="size-4" aria-hidden="true" />
    </Button>
  )
}

/** The same command search, drawn as a search field for a page's header. */
export function SearchField() {
  const t = useTranslations('platformNavigation')
  const keys = useKeys()
  return (
    <Button
      variant="custom"
      size={null}
      className="flex h-8 w-full min-w-0 items-center gap-2 rounded-[var(--radius-control)] border border-border bg-card px-2.5 text-ui text-muted-foreground transition-colors hover:border-border-strong hover:text-foreground sm:w-64"
      onClick={() => window.dispatchEvent(new Event('shots:search'))}
    >
      <SearchIcon className="size-4 shrink-0" aria-hidden="true" />
      <span className="flex-1 text-start">{t('search')}</span>
      <kbd
        aria-hidden="true"
        className="rounded border border-border bg-background px-1.5 font-sans text-label text-tertiary"
      >
        {keys.label({ key: 'k', mod: true })}
      </kbd>
    </Button>
  )
}

export function ShellActions({
  collapsed,
  campaignsEnabled,
  draftsEnabled,
  draftsPlan = true,
  onNavigate,
  paidPlan = true,
  role,
  deniedPermissions,
}: {
  collapsed: boolean
  campaignsEnabled: boolean
  draftsEnabled: boolean
  /** Without content drafts, Post says Pro and opens the plan page instead of a draft that fails. */
  draftsPlan?: boolean
  onNavigate?: () => void
  /** Without it, paid items say Pro and open the plan page instead of bouncing. */
  paidPlan?: boolean
  /** Items the role may not create are shown unavailable, with who can grant access. */
  role: string
  /** What the member's permission group subtracts from `role`. */
  deniedPermissions: readonly string[]
}) {
  const t = useTranslations('platformNavigation')
  const newPost = useNewPost(onNavigate)
  const items = NEW_ITEMS.filter(
    (item) =>
      (campaignsEnabled || item.label !== 'Campaign') && (draftsEnabled || item.label !== 'Post')
  )
  const allowed = (item: (typeof NEW_ITEMS)[number]) =>
    !item.permission || accessAllows({ deniedPermissions, role }, item.permission)
  const locked = (item: (typeof NEW_ITEMS)[number]) =>
    item.label === 'Post' ? !draftsPlan : item.paid && !paidPlan
  const unavailable = items.filter((item) => !allowed(item))
  return (
    <div className="grid gap-1">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            data-platform-action
            data-tour-id="new"
            variant="brand"
            size={null}
            className={cn(
              // The console's one brand-blue action.
              'flex h-8 w-full items-center justify-start gap-2 rounded-[var(--radius-row)] px-3 text-ui font-medium',
              collapsed && 'mx-auto size-9 justify-center px-0'
            )}
            aria-label={t('new')}
          >
            <AddIcon className="size-4" aria-hidden="true" />
            {!collapsed ? t('new') : null}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="start"
          className="platform-overlay min-w-52"
          collisionPadding={12}
        >
          {items.map((item) =>
            !allowed(item) ? (
              <DropdownMenuItem disabled key={item.href}>
                {item.label}
              </DropdownMenuItem>
            ) : item.label === 'Post' && !locked(item) ? (
              <DropdownMenuItem key={item.href} onSelect={newPost}>
                {item.label}
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem key={item.href} asChild>
                {locked(item) ? (
                  <SidebarLink
                    aria-label={`${item.label} (Pro)`}
                    href={`/upgrade?from=${encodeURIComponent(item.href)}`}
                    onClick={onNavigate}
                  >
                    {item.label}
                    <span aria-hidden="true" className="platform-pro-badge ms-auto">
                      Pro
                    </span>
                  </SidebarLink>
                ) : (
                  <SidebarLink href={item.href} onClick={onNavigate}>
                    {item.label}
                  </SidebarLink>
                )}
              </DropdownMenuItem>
            )
          )}
          {unavailable.length ? (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuLabel className="max-w-60 text-xs font-normal text-muted-foreground">
                Not available to your {roleLabels[normalizeOrganizationRole(role)]} role:{' '}
                {unavailable.map((item) => item.label).join(', ')}. Ask a workspace owner or admin
                for access.
              </DropdownMenuLabel>
            </>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

/** One unified ⌘K command palette across every signed-in route, including Publish and editors. */
export function ShellSearch({
  campaignsEnabled,
  canManage,
  canManageBilling = canManage,
  draftsEnabled,
  paidPlan,
  userId,
  workspaceId,
}: {
  campaignsEnabled: boolean
  canManage: boolean
  canManageBilling?: boolean
  draftsEnabled: boolean
  /** Screenshots and canvases are a paid feature; without it only posts are searched. */
  paidPlan: boolean
  /** Signed-in user ID for Founder Hub connection check when the palette opens. */
  userId?: string
  /** The workspace this page shows, so its recent work is shared with Home's. */
  workspaceId?: string
}) {
  const t = useTranslations('platformNavigation')
  const client = useTRPCClient()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  // The pages this tab visited before the one it is on, read when Search opens.
  const [visits, setVisits] = useState<string[]>([])
  const [contextActions, setContextActions] = useState<PaletteContextAction[]>([])
  const launcher = useRef<HTMLElement | null>(null)
  const suppressCloseFocusRef = useRef(false)
  const triggerRef = useRef<'shortcut' | 'button'>('button')
  const zeroResultTermRef = useRef<string | null>(null)
  const contextVersion = useSyncExternalStore(
    subscribePaletteContext,
    getPaletteContextVersion,
    () => 0
  )

  useEffect(() => {
    const show = (trigger: 'shortcut' | 'button') => {
      launcher.current = document.activeElement as HTMLElement | null
      suppressCloseFocusRef.current = false
      triggerRef.current = trigger
      zeroResultTermRef.current = null
      setQuery('')
      setVisits(recentPages().slice(1))
      setContextActions(readPaletteContextActions())
      setOpen(true)
      trackFunnelEvent('command_palette_used', { result_kind: 'open', trigger })
    }
    const onButtonShow = () => show('button')
    const key = (event: KeyboardEvent) => {
      if (
        !(event.metaKey || event.ctrlKey) ||
        event.shiftKey ||
        event.altKey ||
        event.key.toLowerCase() !== 'k'
      )
        return
      // Selected text in a post editor: ⌘K edits its link there (Plate's shortcut).
      const target = event.target instanceof Element ? event.target : null
      if (target?.closest('[data-slate-editor]') && !window.getSelection()?.isCollapsed) return
      event.preventDefault()
      event.stopImmediatePropagation()
      show('shortcut')
    }
    window.addEventListener('keydown', key, true)
    window.addEventListener('shots:search', onButtonShow)
    return () => {
      window.removeEventListener('keydown', key, true)
      window.removeEventListener('shots:search', onButtonShow)
    }
  }, [])

  useEffect(() => {
    if (open) setContextActions(readPaletteContextActions())
  }, [open, contextVersion])

  const voice = useVoiceSettings(open && paidPlan)
  const founderHubConnected = useFounderHubConnected(open, userId)

  const items = PLATFORM_DESTINATIONS.filter(
    (item) =>
      (campaignsEnabled || item.key !== 'campaigns') &&
      matchesDestination(item.key, t(item.key), query)
  ).map((item) => withPublishAccess(item, draftsEnabled))

  const pages = palettePages({
    campaignsEnabled,
    canManage,
    canManageBilling,
    draftsEnabled,
    founderHubConnected,
    paidPlan,
    sectionLabel: (key) => t(key),
    voiceNotes: voice.data?.workspace.voiceNotes ?? false,
  })
  const visited = query.trim() ? [] : visitedPages(pages, visits).slice(0, 5)
  // A page that opens the same address as a place found above it is listed once.
  const pageMatches = searchPages(pages, query).filter(
    (page) => !items.some((item) => item.href === page.href)
  )
  const contextMatches = useMemo(
    () => matchPaletteContextActions(contextActions, query),
    [contextActions, query]
  )
  const contextGroups = useMemo(() => groupPaletteContextActions(contextMatches), [contextMatches])
  const replacedCommands = useMemo(
    () =>
      new Set(
        contextActions
          .map((action) => action.replacesGlobalCommand)
          .filter((command): command is NonNullable<typeof command> => Boolean(command))
      ),
    [contextActions]
  )

  const searchesWork = draftsEnabled || paidPlan
  // Work is found by its name or words too, a moment after typing stops.
  const [term, setTerm] = useState('')
  useEffect(() => {
    const timer = setTimeout(() => setTerm(query.trim()), 200)
    return () => clearTimeout(timer)
  }, [query])
  const searching = term.length >= 2
  // An empty box offers the work the person was last on, as Home does.
  const recent = useQuery({
    ...recentWorkQuery(client, workspaceId ?? '', draftsEnabled, paidPlan, campaignsEnabled),
    enabled: open && searchesWork && Boolean(workspaceId) && !query.trim(),
  })
  const found = useQuery({
    enabled: open && searchesWork && searching && Boolean(workspaceId),
    queryKey: ['shell-search', workspaceId, term, draftsEnabled, paidPlan, campaignsEnabled],
    queryFn: ({ signal }) =>
      loadWork(client, {
        campaignsEnabled,
        draftsEnabled,
        limit: 4,
        paidPlan,
        search: term,
        signal,
      }),
  })
  const work = !query.trim() ? recent : searching ? found : null
  const workItems = (work?.data?.items ?? []).slice(0, 6)
  // A failure stays a failure: the dialog says what could not be searched, not that nothing matched.
  const failed = Boolean(work && (work.isError || work.data?.partial))
  const kinds = new Intl.ListFormat('en', { type: 'conjunction' }).format([
    ...(draftsEnabled ? ['posts'] : []),
    ...(paidPlan ? ['screenshots', 'canvases'] : []),
    ...(paidPlan && campaignsEnabled ? ['releases', 'campaigns'] : []),
  ])
  const link = 'min-h-11 justify-between rounded-lg font-normal'
  const newPost = useNewPost(() => setOpen(false))
  const wanted = query.trim().toLowerCase()
  const shows = (label: string) => !wanted || label.toLowerCase().includes(wanted)

  const showNewPost = draftsEnabled && !replacedCommands.has('new-post') && shows('New post')
  const globalCommands = draftsEnabled
    ? [
        { command: 'go-to-calendar' as const, href: '/publish/calendar', label: 'Go to calendar' },
        { command: 'go-to-drafts' as const, href: '/publish', label: 'Go to drafts' },
      ].filter((item) => !replacedCommands.has(item.command) && shows(item.label))
    : []

  const isZeroResults = Boolean(
    open &&
      term.length >= 2 &&
      term === query.trim() &&
      !contextMatches.length &&
      !showNewPost &&
      !globalCommands.length &&
      !items.length &&
      !pageMatches.length &&
      !workItems.length &&
      !failed &&
      (!searchesWork || !found.isFetching)
  )

  useEffect(() => {
    if (!isZeroResults || zeroResultTermRef.current === term) return
    zeroResultTermRef.current = term
    trackFunnelEvent('command_palette_zero_results', {
      query_length: term.length,
      searches_work: searchesWork,
    })
  }, [isZeroResults, searchesWork, term])

  const runContextAction = (action: PaletteContextAction) => {
    trackFunnelEvent('command_palette_used', {
      result_kind: 'context',
      trigger: triggerRef.current,
    })
    if (action.opensDialog) suppressCloseFocusRef.current = true
    setOpen(false)
    action.run()
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent
        data-testid="shell-search-dialog"
        // Pinned near the top, so the box stays put as results come and go.
        className="platform-overlay top-[12dvh] max-h-[calc(88dvh-1rem)] w-[calc(100%-2rem)] max-w-xl translate-y-0 gap-5 overflow-y-auto rounded-card p-5 sm:max-w-xl sm:p-6"
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          if (suppressCloseFocusRef.current) {
            suppressCloseFocusRef.current = false
            return
          }
          launcher.current?.focus()
        }}
      >
        <DialogHeader className="text-start">
          <DialogTitle>{t('searchCommands')}</DialogTitle>
          <DialogDescription>
            This workspace · Tools, places, settings
            {kinds ? `, plus ${kinds} by name or words` : ''}
          </DialogDescription>
        </DialogHeader>
        <Input
          aria-label="Search destinations"
          placeholder={
            searchesWork
              ? 'Go to a tool, setting, or find your work… try video, crop, or billing'
              : 'Go to a tool or setting… try crop or billing'
          }
          type="search"
          maxLength={200}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <nav aria-label="Search results" className="grid max-h-[50dvh] gap-1 overflow-y-auto">
          {contextGroups.map((group) => (
            <div className="contents" key={group.group}>
              <p className="px-3 pt-1 text-xs text-muted-foreground">{group.group}</p>
              {group.actions.map((action) => (
                <Button
                  className={link}
                  key={`${group.group}:${action.id}`}
                  onClick={() => runContextAction(action)}
                  type="button"
                  variant="ghost"
                >
                  <span className="flex min-w-0 items-center gap-2 truncate">
                    <span className="truncate">{action.label}</span>
                    {action.detail ? (
                      <span className="truncate text-xs text-muted-foreground">
                        {action.detail}
                      </span>
                    ) : null}
                  </span>
                  {action.shortcut ? (
                    <kbd className="shrink-0 font-sans text-xs text-muted-foreground">
                      {action.shortcut}
                    </kbd>
                  ) : (
                    <span className="shrink-0 text-xs text-muted-foreground">Action</span>
                  )}
                </Button>
              ))}
            </div>
          ))}
          {showNewPost ? (
            <Button className={link} onClick={newPost} variant="ghost">
              New post
              <span className="shrink-0 text-xs text-muted-foreground">Command</span>
            </Button>
          ) : null}
          {globalCommands.map((command) => (
            <Button asChild className={link} key={command.href} variant="ghost">
              <SidebarLink href={command.href} onClick={() => setOpen(false)}>
                {command.label}
                <span className="shrink-0 text-xs text-muted-foreground">Command</span>
              </SidebarLink>
            </Button>
          ))}
          {!query.trim() && workItems.length ? (
            <p className="px-3 pt-2 text-xs text-muted-foreground">Recent work</p>
          ) : null}
          {!query.trim()
            ? workItems.map((item) => (
                <Button asChild className={link} key={`${item.type}-${item.id}`} variant="ghost">
                  <SidebarLink href={item.href} onClick={() => setOpen(false)}>
                    <span className="min-w-0 truncate">{item.title}</span>
                    <span className="shrink-0 text-xs text-muted-foreground">{item.type}</span>
                  </SidebarLink>
                </Button>
              ))
            : null}
          {visited.length ? (
            <p className="px-3 pt-3 text-xs text-muted-foreground">Recently visited</p>
          ) : null}
          {visited.map((page) => (
            <PageResult
              key={`visited:${page.section}:${page.href}:${page.label}`}
              onSelect={() => setOpen(false)}
              page={page}
            />
          ))}
          {!query.trim() && (contextGroups.length || workItems.length || visited.length) ? (
            <p className="px-3 pt-3 text-xs text-muted-foreground">Places</p>
          ) : null}
          {items.map((item) => (
            <Button asChild className={link} key={item.key} variant="ghost">
              <SidebarLink href={item.href} onClick={() => setOpen(false)}>
                {t(item.key)}
                <span className="shrink-0 text-xs text-muted-foreground">Destination</span>
              </SidebarLink>
            </Button>
          ))}
          {pageMatches.map((page) => (
            <PageResult
              key={`${page.section}:${page.href}:${page.label}`}
              onSelect={() => setOpen(false)}
              page={page}
            />
          ))}
          {query.trim()
            ? workItems.map((item) => (
                <Button asChild className={link} key={`${item.type}-${item.id}`} variant="ghost">
                  <SidebarLink href={item.href} onClick={() => setOpen(false)}>
                    <span className="min-w-0 truncate">{item.title}</span>
                    <span className="shrink-0 text-xs text-muted-foreground">{item.type}</span>
                  </SidebarLink>
                </Button>
              ))
            : null}
          {failed ? (
            <p role="status" className="flex items-center gap-2 p-3 text-sm text-muted-foreground">
              {searching
                ? 'Some work could not be searched right now.'
                : 'Some recent work could not load.'}
              <Button onClick={() => void work?.refetch()} size="sm" variant="outline">
                Try again
              </Button>
            </p>
          ) : null}
          {query.trim() &&
          !contextMatches.length &&
          !showNewPost &&
          !globalCommands.length &&
          !items.length &&
          !pageMatches.length &&
          !workItems.length &&
          !failed ? (
            <p role="status" className="p-3 text-sm text-muted-foreground">
              {searchesWork && (!searching || found.isFetching)
                ? 'Searching…'
                : searchesWork
                  ? `Nothing matches. Search finds places in Shots and ${kinds} by name or words.`
                  : 'No destinations match. Search finds places in Shots, not the work inside them.'}
            </p>
          ) : null}
        </nav>
      </DialogContent>
    </Dialog>
  )
}

/** A page or tool Search found, named with its section, as "Deliveries · Campaigns". */
function PageResult({ onSelect, page }: { onSelect: () => void; page: PalettePage }) {
  const badge = page.kind === 'tool' ? 'Tool' : page.kind === 'command' ? 'Command' : 'Page'
  return (
    <Button asChild className="min-h-11 justify-between rounded-lg font-normal" variant="ghost">
      <SidebarLink href={page.href} onClick={onSelect}>
        <span className="min-w-0 truncate">
          {page.section ? `${page.label} · ${page.section}` : page.label}
        </span>
        <span className="shrink-0 text-xs text-muted-foreground">{badge}</span>
      </SidebarLink>
    </Button>
  )
}
