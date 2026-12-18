'use client'

import { publicImageUrl } from '@/lib/assets/public-image'
import { accessAllows } from '@/lib/auth/permissions'

import { PaletteIcon } from '@phosphor-icons/react/dist/ssr/Palette'
import { RocketLaunchIcon } from '@phosphor-icons/react/dist/ssr/RocketLaunch'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import {
  ActivityIcon,
  AutomateIcon,
  CampaignsIcon,
  CategoryIcon,
  ChevronDownIcon,
  CreateIcon,
  HomeIcon,
  HubIcon,
  LibraryIcon,
  MenuIcon,
  OutwardIcon,
  PublishIcon,
  SettingsIcon,
  SidebarIcon,
} from './icons'
import {
  type AreaLink,
  areaLocked,
  createLinks,
  mobileHeaderTitle,
  PLATFORM_DESTINATIONS,
  platformArea,
  platformHref,
  withPublishAccess,
} from '@/lib/platform/navigation'
import { prepareLinkNavigation } from '@/lib/platform/navigation-guard'
import {
  readModeRoute,
  resolveModeSwitchHref,
  setActiveWorkspaceModeUser,
  useWorkspaceMode,
  type WorkspaceMode,
} from '@/lib/platform/workspace-mode'
import { AreaSubNav } from '@/components/platform-hub/AreaNavigation'
import { SearchButton, ShellActions, ShellSearch } from './ShellActions'
import Image from 'next/image'
import { useTranslations } from 'next-intl'
import { usePathname, useRouter, useSearchParams } from 'next/navigation'
import {
  Suspense,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type RefObject,
} from 'react'
import { toast } from 'sonner'
import { NotificationCenter } from '@/components/notifications/NotificationCenter'
import { AccountMenu } from '@/components/auth/AccountMenu'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useHydratedSession } from '@/lib/auth/client'
import { useVoiceSettings } from '@/lib/voice/client'
import { cn } from '@/lib/utils'
import { usePreferences } from '@/components/settings/PreferencesProvider'
import { useMediaQuery } from '@/hooks/useMediaQuery'
import {
  DYNAMIC_NAVIGATION_QUERY,
  resolveNavigationLayout,
  withoutLocale,
} from '@/lib/settings/appearance'
import type { navigationLayoutSchema } from '@/lib/api/contracts/settings-platform'
import type { z } from 'zod'
import { surface } from './shell-config'
import { Button } from '@/components/ui/button'
import { FeedbackButton } from './FeedbackButton'
import { NavRow, type NavIcon } from './NavRow'
import { ProductTourMenu } from './ProductTour'
import { SidebarLink } from './SidebarLink'
import { SidebarRecents } from './SidebarRecents'
import { AssistantLauncher } from '@/components/assistant/AssistantBar'
import { FounderHubNav } from '@/components/founder-hub/FounderHubNav'
import { SettingsNav } from '@/components/settings/SettingsNav'
import { RememberVisits } from './PageVisits'
import { ThemeToggle } from './ThemeToggle'
import { WorkspaceReadinessCard } from './WorkspaceReadinessCard'

type NavItem = {
  href: string
  icon: NavIcon
  label: string
  key: (typeof PLATFORM_DESTINATIONS)[number]['key']
}

const ICONS = {
  home: HomeIcon,
  create: CreateIcon,
  campaigns: CampaignsIcon,
  publish: PublishIcon,
  library: LibraryIcon,
  automate: AutomateIcon,
  activity: ActivityIcon,
  settings: SettingsIcon,
}
const withIcons = (items: readonly (typeof PLATFORM_DESTINATIONS)[number][]) =>
  items.map((item) => ({ ...item, icon: ICONS[item.key] }))
type NavGroup = { items: ReturnType<typeof withIcons> }
const AREAS_GROUP: NavGroup = { items: withIcons(PLATFORM_DESTINATIONS.slice(0, 6)) }

const STUDIO_KEYS = new Set<NavItem['key']>(['home', 'create', 'library', 'publish'])
const STUDIO_NO_CAMPAIGNS_KEYS = new Set<NavItem['key']>([...STUDIO_KEYS, 'automate'])
const LAUNCHES_KEYS = new Set<NavItem['key']>(['home', 'campaigns', 'automate'])

function ModeSwitcher({
  collapsed,
  mode,
  onSelect,
}: {
  collapsed: boolean
  mode: WorkspaceMode
  onSelect: (next: WorkspaceMode) => void
}) {
  if (collapsed) {
    const next: WorkspaceMode = mode === 'studio' ? 'launches' : 'studio'
    const Icon = mode === 'studio' ? PaletteIcon : RocketLaunchIcon
    return (
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            aria-label={`Workspace mode: ${mode === 'studio' ? 'Studio' : 'Launches'}. Switch to ${next === 'studio' ? 'Studio' : 'Launches'}`}
            className="mx-auto grid size-9 place-items-center rounded-[var(--radius-row)] border border-border bg-card text-foreground transition-colors hover:bg-surface-hover"
            data-testid="workspace-mode-switcher"
            data-tour-id="mode-switcher"
            onClick={() => onSelect(next)}
            size={null}
            type="button"
            variant="custom"
          >
            <Icon aria-hidden="true" className="size-4" />
          </Button>
        </TooltipTrigger>
        <TooltipContent side="right">
          {mode === 'studio'
            ? 'Studio mode — click for Launches'
            : 'Launches mode — click for Studio'}
        </TooltipContent>
      </Tooltip>
    )
  }

  return (
    <div
      aria-label="Workspace mode"
      className="grid grid-cols-2 gap-0.5 rounded-[var(--radius-row)] bg-surface-hover p-0.5"
      data-testid="workspace-mode-switcher"
      data-tour-id="mode-switcher"
      role="group"
    >
      <Button
        aria-pressed={mode === 'studio'}
        className={cn(
          'flex h-7 items-center justify-center gap-1.5 rounded-md px-2.5 text-caption font-medium transition-colors',
          mode === 'studio'
            ? 'bg-card text-foreground shadow-[0_1px_2px_rgb(0_0_0/8%)] ring-1 ring-border dark:bg-surface-active dark:ring-transparent'
            : 'text-muted-foreground hover:text-foreground'
        )}
        onClick={() => onSelect('studio')}
        size={null}
        type="button"
        variant="custom"
      >
        <PaletteIcon aria-hidden="true" className="size-3.5 shrink-0" />
        Studio
      </Button>
      <Button
        aria-pressed={mode === 'launches'}
        className={cn(
          'flex h-7 items-center justify-center gap-1.5 rounded-md px-2.5 text-caption font-medium transition-colors',
          mode === 'launches'
            ? 'bg-card text-foreground shadow-[0_1px_2px_rgb(0_0_0/8%)] ring-1 ring-border dark:bg-surface-active dark:ring-transparent'
            : 'text-muted-foreground hover:text-foreground'
        )}
        onClick={() => onSelect('launches')}
        size={null}
        type="button"
        variant="custom"
      >
        <RocketLaunchIcon aria-hidden="true" className="size-3.5 shrink-0" />
        Launches
      </Button>
    </div>
  )
}

function NavLink({
  activeOverride,
  collapsed,
  item: { href, icon, key },
  locked,
  onNavigate,
  subs,
}: {
  activeOverride?: boolean
  collapsed: boolean
  item: NavItem
  /** The plan does not include the area: it is marked Pro and opens the plan page. */
  locked: boolean
  onNavigate?: () => void
  /** The area's pages, listed under the row while the area is open (Polar's NavList). */
  subs?: AreaLink[]
}) {
  const t = useTranslations('platformNavigation')
  const pathname = usePathname()
  const active = activeOverride ?? platformArea(pathname) === platformArea(href)
  const listed = active && subs && !collapsed && !locked
  return (
    <>
      <NavRow
        active={active}
        badge={
          locked ? (
            <span aria-hidden="true" className="platform-pro-badge ms-auto">
              Pro
            </span>
          ) : null
        }
        collapsed={collapsed}
        // Locked areas open the plan page directly instead of bouncing off a server redirect.
        href={locked ? `/upgrade?from=${encodeURIComponent(href)}` : href}
        icon={icon}
        label={t(key)}
        name={locked ? `${t(key)} (Pro)` : undefined}
        onNavigate={onNavigate}
        section={Boolean(listed)}
        tourId={`nav-${key}`}
      />
      {listed ? <AreaSubNav items={subs} label={t(key)} onNavigate={onNavigate} /> : null}
    </>
  )
}

function BrandNavRow({
  active,
  collapsed,
  onNavigate,
  paidPlan,
}: {
  active: boolean
  collapsed: boolean
  onNavigate?: () => void
  paidPlan: boolean
}) {
  const brandLocked = !paidPlan
  const row = (
    <NavRow
      active={active}
      badge={
        brandLocked ? (
          <span aria-hidden="true" className="platform-pro-badge ms-auto">
            Pro
          </span>
        ) : null
      }
      collapsed={collapsed}
      href={
        brandLocked
          ? `/upgrade?from=${encodeURIComponent('/library?view=brand')}`
          : '/library?view=brand'
      }
      icon={CategoryIcon}
      label="Brand"
      name={brandLocked ? 'Brand (Pro)' : undefined}
      onNavigate={onNavigate}
    />
  )
  if (!collapsed || !brandLocked) return row
  return (
    <div className="relative">
      {row}
      <span
        aria-hidden="true"
        className="pointer-events-none absolute end-1 top-1 size-1.5 rounded-full bg-primary ring-2 ring-[var(--sidebar)]"
      />
    </div>
  )
}

function isFounderHubAppPath(pathname: string): boolean {
  const path = withoutLocale(pathname).replace(/\/+$/, '') || '/'
  return path === '/hub' || path.startsWith('/hub/')
}

function SharedBottomRail({
  brandActive,
  collapsed,
  onNavigate,
  paidPlan,
}: {
  brandActive: boolean
  collapsed: boolean
  onNavigate?: () => void
  paidPlan: boolean
}) {
  const t = useTranslations('platformNavigation')

  return (
    <div className="grid gap-0.5 border-t border-border/70 pt-2">
      <NavRow
        active={false}
        collapsed={collapsed}
        href="/hub"
        icon={HubIcon}
        label="Founder Hub"
        onNavigate={onNavigate}
        tourId="nav-founder-hub"
      />
      <BrandNavRow
        active={brandActive}
        collapsed={collapsed}
        onNavigate={onNavigate}
        paidPlan={paidPlan}
      />
      <NavRow
        active={false}
        collapsed={collapsed}
        href="/settings"
        icon={SettingsIcon}
        label={t('settings')}
        onNavigate={onNavigate}
        tourId="nav-settings"
      />
    </div>
  )
}

type NavigationProps = {
  campaignsEnabled: boolean
  collapsed: boolean
  deniedPermissions: readonly string[]
  draftsEnabled: boolean
  draftsPlan: boolean
  hideBottomRail?: boolean
  initialMode: WorkspaceMode
  onNavigate?: () => void
  paidPlan: boolean
  role: string
  userId?: string
  workspaceId?: string
}

function OuterRailBrandRowContent({ paidPlan }: { paidPlan: boolean }) {
  const searchParams = useSearchParams()
  return <BrandNavRow active={searchParams.get('view') === 'brand'} collapsed paidPlan={paidPlan} />
}

function OuterRailBrandRow({
  area,
  paidPlan,
}: {
  area: ReturnType<typeof platformArea>
  paidPlan: boolean
}) {
  const fallback = <BrandNavRow active={false} collapsed paidPlan={paidPlan} />
  if (area !== 'library') return fallback
  return (
    <Suspense fallback={fallback}>
      <OuterRailBrandRowContent paidPlan={paidPlan} />
    </Suspense>
  )
}

function NavigationToggleButton({
  buttonRef,
  expanded,
  onToggle,
  ready,
}: {
  buttonRef?: RefObject<HTMLButtonElement | null>
  expanded: boolean
  onToggle: () => void
  ready: boolean
}) {
  const t = useTranslations('platformNavigation')
  const label = expanded ? t('collapse') : t('expand')
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          aria-expanded={expanded}
          aria-label={label}
          className="touch-hitbox grid size-8 shrink-0 place-items-center rounded-[var(--radius-row)] text-muted-foreground hover:bg-surface-hover hover:text-foreground"
          disabled={!ready}
          onClick={onToggle}
          ref={buttonRef}
          size={null}
          type="button"
          variant="custom"
        >
          <SidebarIcon className="size-4" aria-hidden="true" />
        </Button>
      </TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  )
}

function SidebarFooterCards({
  onNavigate,
  paidPlan,
  workspaceId,
}: {
  onNavigate?: () => void
  paidPlan: boolean
  workspaceId?: string
}) {
  return (
    <>
      {!paidPlan ? <PlanCard /> : null}
      {paidPlan && workspaceId ? (
        <WorkspaceReadinessCard onNavigate={onNavigate} workspaceId={workspaceId} />
      ) : null}
    </>
  )
}

/**
 * Far-left slim utility rail for the expanded desktop dual-rail sidebar:
 * owns global identity, Search, Notifications, Brand, Settings, Theme, and
 * Account so nothing is duplicated in the inner navigation panel.
 */
function DualRailUtilityBar({
  brand,
  notificationIdentity,
  organizationName,
  paidPlan,
}: {
  brand: SidebarBrand
  notificationIdentity?: { userId: string; workspaceId: string }
  organizationName: string
  paidPlan: boolean
}) {
  const t = useTranslations('platformNavigation')
  const pathname = usePathname()
  const area = platformArea(pathname)
  const inSettings = area === 'settings'
  const inFounderHub = isFounderHubAppPath(pathname)

  return (
    <div
      data-dual-rail="utility"
      className={cn(
        'flex h-full min-h-0 w-[var(--platform-nav-utility)] shrink-0 flex-col items-center gap-3 overflow-x-hidden overflow-y-auto overscroll-contain border-e border-border/70 px-1 pt-3.5 pb-3',
        process.env.NODE_ENV === 'development' && 'pb-14'
      )}
    >
      <div className="flex shrink-0 flex-col items-center gap-1.5">
        <div className="grid size-8 place-items-center">
          <Brand brand={brand} collapsed />
        </div>
        <div aria-hidden="true" className="my-1 h-px w-5 bg-border" />
        <SearchButton />
        <NotificationCenter initialIdentity={notificationIdentity} side="right" />
        {inSettings || inFounderHub ? null : <ProductTourMenu align="start" />}
        <FeedbackButton key={JSON.stringify(notificationIdentity)} />
      </div>

      <div className="mt-auto flex shrink-0 flex-col items-center gap-1.5">
        <nav aria-label="Utilities" className="flex flex-col items-center gap-1.5">
          <NavRow
            active={inFounderHub}
            collapsed
            href="/hub"
            icon={HubIcon}
            label="Founder Hub"
            section={inFounderHub}
            tourId="nav-founder-hub"
          />
          <OuterRailBrandRow area={area} paidPlan={paidPlan} />
          <NavRow
            active={inSettings}
            collapsed
            href="/settings"
            icon={SettingsIcon}
            label={t('settings')}
            section={inSettings}
            tourId="nav-settings"
          />
        </nav>
        <div aria-hidden="true" className="my-1 h-px w-5 bg-border" />
        <ThemeToggle />
        <WorkspaceSwitcher collapsed organizationName={organizationName} />
      </div>
    </div>
  )
}

function DualRailPanelFooter({
  paidPlan,
  workspaceId,
}: {
  paidPlan: boolean
  workspaceId?: string
}) {
  const pathname = usePathname()
  const settings = platformArea(pathname) === 'settings'
  if (settings || isFounderHubAppPath(pathname)) return null
  return (
    <div className="mt-2 grid w-full min-w-0 shrink-0 grid-cols-[minmax(0,1fr)] gap-2">
      <SidebarFooterCards paidPlan={paidPlan} workspaceId={workspaceId} />
      <a
        className="flex w-fit items-center gap-1.5 ps-2 pt-1 text-sm text-muted-foreground transition-colors hover:text-foreground"
        href="/docs"
        rel="noopener"
        target="_blank"
      >
        Documentation <OutwardIcon aria-hidden="true" className="size-3.5 shrink-0" />
      </a>
    </div>
  )
}

function LibraryNavigation(props: NavigationProps) {
  const searchParams = useSearchParams()
  return <NavigationContent {...props} isBrandView={searchParams.get('view') === 'brand'} />
}

/** Isolates `useSearchParams()` to Library routes so query changes elsewhere do not re-render the sidebar. */
function Navigation(props: NavigationProps) {
  const pathname = usePathname()
  if (platformArea(pathname) === 'library') {
    return (
      <Suspense fallback={<NavigationContent {...props} isBrandView={false} />}>
        <LibraryNavigation {...props} />
      </Suspense>
    )
  }
  return <NavigationContent {...props} isBrandView={false} />
}

function NavigationContent({
  campaignsEnabled,
  collapsed,
  deniedPermissions,
  draftsEnabled,
  draftsPlan,
  hideBottomRail = false,
  initialMode,
  isBrandView,
  onNavigate,
  paidPlan,
  role,
  userId,
  workspaceId,
}: NavigationProps & { isBrandView: boolean }) {
  const t = useTranslations('platformNavigation')
  const pathname = usePathname()
  const router = useRouter()
  const area = platformArea(pathname)
  // Brand sits on the shared bottom rail across both modes, like Home and Settings.
  const modeArea = isBrandView ? undefined : area
  const [mode, setMode] = useWorkspaceMode(campaignsEnabled, modeArea, initialMode, userId)
  const mountedRef = useRef(true)
  const switchSeqRef = useRef(0)
  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])
  // Create lists Voice notes only while it is open, so other pages never ask.
  const voice = useVoiceSettings(area === 'create' && paidPlan)
  // Dedicated Founder Hub application experience swaps the panel for its own navigation.
  if (isFounderHubAppPath(pathname)) {
    return (
      <div className="flex h-full min-h-0 flex-col gap-3">
        <AssistantLauncher collapsed={collapsed} onNavigate={onNavigate} />
        <div className="min-h-0 flex-1">
          <FounderHubNav collapsed={collapsed} onNavigate={onNavigate} />
        </div>
      </div>
    )
  }

  // As in Polar, settings swap the destinations for their own sections.
  if (area === 'settings') {
    return (
      <div className="flex h-full min-h-0 flex-col gap-3">
        <AssistantLauncher collapsed={collapsed} onNavigate={onNavigate} />
        <div className="min-h-0 flex-1">
          <SettingsNav
            collapsed={collapsed}
            deniedPermissions={deniedPermissions}
            draftsEnabled={draftsEnabled}
            onNavigate={onNavigate}
            paidPlan={paidPlan}
            role={role}
            userId={userId}
          />
        </div>
      </div>
    )
  }

  const handleSelectMode = (next: WorkspaceMode) => {
    if (next === mode) {
      switchSeqRef.current += 1
      return
    }
    const target = resolveModeSwitchHref(next, modeArea, readModeRoute(next, undefined, userId))
    if (!target) {
      switchSeqRef.current += 1
      setMode(next)
      return
    }
    const resolvedTarget =
      !draftsEnabled && target.startsWith('/publish') && !target.startsWith('/publish/link-checks')
        ? '/publish/link-checks'
        : target
    const seq = ++switchSeqRef.current
    void prepareLinkNavigation()
      .then(() => {
        if (!mountedRef.current || seq !== switchSeqRef.current) return
        setMode(next)
        onNavigate?.()
        router.push(platformHref(pathname, resolvedTarget))
      })
      .catch((caught: unknown) => {
        if (!mountedRef.current || seq !== switchSeqRef.current) return
        toast.error(
          caught instanceof Error ? caught.message : 'Save your work before switching modes.'
        )
      })
  }

  const normalizedPath = withoutLocale(pathname).replace(/\/+$/, '') || '/'
  const isReleaseInbox =
    normalizedPath === '/campaigns/releases' || normalizedPath.startsWith('/releases/')
  const allowedKeys = !campaignsEnabled
    ? STUDIO_NO_CAMPAIGNS_KEYS
    : mode === 'launches'
      ? LAUNCHES_KEYS
      : STUDIO_KEYS
  const visibleAreas = AREAS_GROUP.items
    .filter((item) => allowedKeys.has(item.key))
    .map((item) => withPublishAccess(item, draftsEnabled))
  const releasesLocked = areaLocked('campaigns', { draftsEnabled, draftsPlan, paidPlan })

  return (
    <nav aria-label={t('workspace')} className="flex h-full min-h-0 flex-col gap-3">
      {campaignsEnabled ? (
        <div className="shrink-0">
          <ModeSwitcher collapsed={collapsed} mode={mode} onSelect={handleSelectMode} />
        </div>
      ) : null}
      {/* Only the areas scroll, so Brand and Settings are never cut off on a short window.
          The fade says there is more below; the padding clears it at rest. */}
      <div className="-mx-1.5 flex min-h-24 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain px-1.5 pt-1.5 pb-6 scroll-pb-6 [mask-image:linear-gradient(to_bottom,black_calc(100%-1.5rem),transparent)]">
        <ShellActions
          collapsed={collapsed}
          campaignsEnabled={campaignsEnabled}
          draftsEnabled={draftsEnabled}
          draftsPlan={draftsPlan}
          onNavigate={onNavigate}
          paidPlan={paidPlan}
          deniedPermissions={deniedPermissions}
          role={role}
        />
        <AssistantLauncher collapsed={collapsed} onNavigate={onNavigate} />
        <div className="grid gap-0.5">
          {visibleAreas.map((item) => (
            <div className="contents" key={item.href}>
              <NavLink
                activeOverride={
                  (item.key === 'campaigns' && isReleaseInbox) ||
                  (item.key === 'library' && isBrandView)
                    ? false
                    : undefined
                }
                collapsed={collapsed}
                item={item}
                locked={areaLocked(item.key, { draftsEnabled, draftsPlan, paidPlan })}
                onNavigate={onNavigate}
                subs={
                  item.key === 'create'
                    ? createLinks(voice.data?.workspace.voiceNotes ?? false)
                    : undefined
                }
              />
              {mode === 'launches' && item.key === 'home' && campaignsEnabled ? (
                <NavRow
                  active={isReleaseInbox}
                  badge={
                    releasesLocked ? (
                      <span aria-hidden="true" className="platform-pro-badge ms-auto">
                        Pro
                      </span>
                    ) : null
                  }
                  collapsed={collapsed}
                  href={
                    releasesLocked
                      ? `/upgrade?from=${encodeURIComponent('/campaigns/releases')}`
                      : '/campaigns/releases'
                  }
                  icon={SparkleIcon}
                  label="Releases"
                  name={releasesLocked ? 'Releases (Pro)' : undefined}
                  onNavigate={onNavigate}
                />
              ) : null}
            </div>
          ))}
        </div>
        {collapsed ? null : (
          <SidebarRecents
            initialWorkspaceId={workspaceId}
            onNavigate={onNavigate}
            paidPlan={paidPlan}
          />
        )}
      </div>
      {hideBottomRail ? null : (
        <div className="shrink-0">
          <SharedBottomRail
            brandActive={isBrandView}
            collapsed={collapsed}
            onNavigate={onNavigate}
            paidPlan={paidPlan}
          />
        </div>
      )}
    </nav>
  )
}

/**
 * Polar's footer switcher: the workspace's mark and name with the signed-in
 * email under it. One menu holds workspace switching and the account.
 */
function WorkspaceSwitcher({
  collapsed,
  organizationName,
}: {
  collapsed: boolean
  organizationName: string
}) {
  const { data: session, isPending } = useHydratedSession()
  const triggerClassName = cn(
    'flex h-11 w-full min-w-0 items-center gap-2.5 rounded-[var(--radius-row)] px-2 text-start transition-colors hover:bg-surface-hover',
    collapsed && 'mx-auto size-9 justify-center px-0'
  )
  const row = (
    <>
      <span
        aria-hidden="true"
        className="grid size-7 shrink-0 place-items-center rounded-[var(--radius-row)] bg-foreground text-xs font-medium text-background"
      >
        {organizationName.trim().charAt(0).toUpperCase() || 'W'}
      </span>
      {collapsed ? null : (
        <>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-ui-lg font-medium text-foreground">
              {organizationName}
            </span>
            <span className="block truncate text-xs text-muted-foreground">
              {session?.user.email ?? 'Account'}
            </span>
          </span>
          <ChevronDownIcon className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
        </>
      )}
    </>
  )
  // The workspace is known from the server, so its row shows while the session
  // loads instead of an empty gap; the menu opens once the session is in.
  if (isPending)
    return (
      <div aria-hidden="true" className={triggerClassName}>
        {row}
      </div>
    )
  return (
    <AccountMenu
      workspaceName={organizationName}
      align={collapsed ? 'end' : 'start'}
      side={collapsed ? 'right' : 'top'}
      triggerClassName={triggerClassName}
    >
      {row}
    </AccountMenu>
  )
}

/** Polar's plan card: a workspace without a plan, and the way up. */
function PlanCard() {
  return (
    <div className="rounded-card border border-border bg-card p-3.5">
      <p className="text-sm text-foreground">No plan yet</p>
      <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
        Pro opens Publish, Create, Library, Campaigns and Automate.
      </p>
      <SidebarLink
        className="mt-2 inline-block text-xs font-medium text-foreground underline underline-offset-4"
        href="/upgrade"
      >
        Upgrade
      </SidebarLink>
    </div>
  )
}

/** The footer: plan card, help and display controls, then the switcher. */
function SidebarFooter({
  collapsed,
  navigation,
  onNavigate,
  onToggleNavigation,
  organizationName,
  paidPlan,
  toggleButtonRef,
  userId,
  workspaceId,
}: {
  collapsed: boolean
  navigation?: { expanded: boolean; ready: boolean }
  onNavigate?: () => void
  onToggleNavigation?: () => void
  organizationName: string
  paidPlan: boolean
  toggleButtonRef?: RefObject<HTMLButtonElement | null>
  userId?: string
  workspaceId?: string
}) {
  const pathname = usePathname()
  const inFounderHub = isFounderHubAppPath(pathname)
  const settings = platformArea(pathname) === 'settings' || inFounderHub
  return (
    <div
      className={cn(
        'mt-3 grid w-full min-w-0 shrink-0 grid-cols-[minmax(0,1fr)] gap-2',
        // In development, room for the Next.js dev badge, which otherwise
        // sits on the switcher and swallows clicks.
        process.env.NODE_ENV === 'development' && 'mb-12'
      )}
    >
      {!collapsed && !settings ? (
        <SidebarFooterCards onNavigate={onNavigate} paidPlan={paidPlan} workspaceId={workspaceId} />
      ) : null}
      <div
        className={cn(
          'flex items-center gap-0.5',
          collapsed ? 'flex-col' : 'ps-2.5',
          settings && 'justify-end'
        )}
      >
        {collapsed || settings ? null : (
          // The docs open beside the app, so reading them never leaves your work.
          <a
            className="me-auto flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
            href="/docs"
            rel="noopener"
            target="_blank"
          >
            Documentation <OutwardIcon aria-hidden="true" className="size-3.5 shrink-0" />
          </a>
        )}
        {/* The settings sidebar lists its own sections, not the places the tours show. */}
        {settings ? null : <ProductTourMenu />}
        <FeedbackButton key={JSON.stringify([userId, workspaceId])} />
        <ThemeToggle />
        {navigation && onToggleNavigation ? (
          <NavigationToggleButton
            buttonRef={toggleButtonRef}
            expanded={navigation.expanded}
            onToggle={onToggleNavigation}
            ready={navigation.ready}
          />
        ) : null}
      </div>
      <div className="border-t border-border pt-2">
        <WorkspaceSwitcher collapsed={collapsed} organizationName={organizationName} />
      </div>
    </div>
  )
}

function Brand({ brand, collapsed }: { brand: SidebarBrand; collapsed: boolean }) {
  return (
    <SidebarLink
      className="flex min-w-0 items-center gap-2.5 rounded-md"
      href="/home"
      aria-label={`${brand.name} Home`}
    >
      {brand.logoUrl ? (
        // An organization's own host, which next/image is not configured for.
        <img alt="" className="size-6 rounded-md object-contain" src={brand.logoUrl} />
      ) : (
        <Image
          alt=""
          className="size-6 rounded-md"
          height={24}
          src={publicImageUrl('/logo-mark.png')}
          width={24}
        />
      )}
      {collapsed ? null : (
        <span className="truncate text-ui-lg font-medium text-foreground">{brand.name}</span>
      )}
    </SidebarLink>
  )
}

type SidebarBrand = { logoUrl?: string; name: string }

export interface PlatformSidebarProps {
  /** The organization's white-label name and logo, or Shots'. */
  brand?: SidebarBrand
  campaignsEnabled: boolean
  /** Show Drafts; content drafts are behind PLATFORM_CONTENT_DRAFTS. */
  draftsEnabled?: boolean
  /** The mode the workspace-mode cookie names, for zero-CLS SSR. */
  initialMode?: WorkspaceMode
  /** The layout the navigation cookie names, for the first paint. */
  initialNavigation?: z.infer<typeof navigationLayoutSchema>
  /** Who is signed in where, from the server, for the notification count. */
  notificationIdentity?: { userId: string; workspaceId: string }
  organizationName?: string
  /** False when the plan lacks content drafts: Home, Publish and New → Post are marked Pro. */
  draftsPlan?: boolean
  /** False without a paid plan, which marks the paid areas before they are opened. */
  paidPlan?: boolean
  /** What the member's permission group subtracts from `role`. */
  deniedPermissions?: readonly string[]
  /** The member's workspace role; New offers what it may create. */
  role?: string
  variant: 'editor' | 'page'
}

const navigationOverrides = new Map<string, boolean>()
function subscribeNavigation(callback: () => void) {
  window.addEventListener('shots:navigation', callback)
  return () => window.removeEventListener('shots:navigation', callback)
}

/**
 * Keep the user's temporary sidebar toggle scoped per workspace and shell
 * variant so expanding the rail inside an editor does not affect page routes.
 */
function useNavigationExpanded(
  initial: z.infer<typeof navigationLayoutSchema>,
  variant: 'editor' | 'page'
) {
  const { preferences, status } = usePreferences()
  const { data: session } = useHydratedSession()
  const layout = resolveNavigationLayout(initial, preferences?.navigation, variant)
  const wide = useMediaQuery(DYNAMIC_NAVIGATION_QUERY)
  const key = session
    ? `shots:nav:${session.user.id}:${session.session.activeOrganizationId}:${variant}:${layout}`
    : null
  const temporary = useSyncExternalStore(
    subscribeNavigation,
    useCallback(() => {
      if (!key) return null
      if (navigationOverrides.has(key)) return navigationOverrides.get(key)!
      try {
        const remembered = sessionStorage.getItem(key)
        return remembered === 'expanded' ? true : remembered === 'compact' ? false : null
      } catch {
        return null
      }
    }, [key]),
    () => null
  )
  return {
    ready: Boolean(key) && status !== 'loading',
    expanded: temporary ?? (layout === 'expanded' || (layout === 'dynamic' && wide)),
    setTemporary: (value: boolean) => {
      if (!key) return
      navigationOverrides.set(key, value)
      try {
        sessionStorage.setItem(key, value ? 'expanded' : 'compact')
      } catch {
        /* The in-memory override still survives client navigation. */
      }
      window.dispatchEvent(new Event('shots:navigation'))
    },
  }
}

/**
 * Desktop expanded: dual-rail navigation (slim global utility rail + contextual panel).
 * Desktop compact: single slim icon rail with tooltips (default inside editors).
 * Mobile: full-height navigation drawer.
 */
function PanelHeading({ brandName }: { brandName: string }) {
  const pathname = usePathname()
  return (
    <span className="truncate text-ui-lg font-semibold text-foreground">
      {isFounderHubAppPath(pathname) ? 'Founder Hub' : brandName}
    </span>
  )
}

function MobileHeaderTitleText() {
  const pathname = usePathname()
  const search = useSearchParams().toString()
  return (
    <span
      className="min-w-0 truncate text-sm font-medium text-foreground"
      data-testid="mobile-header-title"
    >
      {mobileHeaderTitle(pathname, search)}
    </span>
  )
}

function MobileHeaderTitle() {
  const pathname = usePathname()
  return (
    <Suspense
      fallback={
        <span
          className="min-w-0 truncate text-sm font-medium text-foreground"
          data-testid="mobile-header-title"
        >
          {mobileHeaderTitle(pathname)}
        </span>
      }
    >
      <MobileHeaderTitleText />
    </Suspense>
  )
}

export function PlatformSidebar({
  brand = { name: 'Shots' },
  campaignsEnabled,
  deniedPermissions = [],
  draftsEnabled = false,
  draftsPlan = true,
  initialMode = 'studio',
  initialNavigation = 'expanded',
  notificationIdentity,
  organizationName = 'Workspace',
  paidPlan = true,
  role = 'viewer',
  variant,
}: PlatformSidebarProps) {
  const t = useTranslations('platformNavigation')
  // Keep the same account position in every workspace.
  const [mobileOpen, setMobileOpen] = useState(false)
  const isDesktop = useMediaQuery('(min-width: 768px)')
  const navigation = useNavigationExpanded(initialNavigation, variant)
  const collapsed = !navigation.expanded
  const toggleButtonRef = useRef<HTMLButtonElement | null>(null)
  const restoreToggleFocusRef = useRef(false)

  useEffect(() => {
    if (notificationIdentity?.userId) {
      setActiveWorkspaceModeUser(notificationIdentity.userId)
    }
  }, [notificationIdentity?.userId])

  useEffect(() => {
    if (!restoreToggleFocusRef.current) return
    restoreToggleFocusRef.current = false
    toggleButtonRef.current?.focus()
  }, [collapsed])

  const handleToggleNavigation = () => {
    restoreToggleFocusRef.current = true
    navigation.setTemporary(!navigation.expanded)
  }

  return (
    <>
      <Suspense fallback={null}>
        <RememberVisits initialMode={initialMode} userId={notificationIdentity?.userId} />
      </Suspense>
      <ShellSearch
        campaignsEnabled={campaignsEnabled}
        canManage={accessAllows({ deniedPermissions, role }, 'workspace:update')}
        canManageBilling={accessAllows({ deniedPermissions, role }, 'billing:manage')}
        // Posts are searched only where the plan can read them.
        draftsEnabled={draftsEnabled && draftsPlan}
        paidPlan={paidPlan}
        userId={notificationIdentity?.userId}
        workspaceId={notificationIdentity?.workspaceId}
      />
      <aside
        aria-label="Primary navigation"
        data-platform-sidebar
        className={cn(
          'hidden h-full shrink-0 md:flex',
          collapsed
            ? 'w-[var(--platform-nav-compact)] flex-col items-center pt-4 pb-3'
            : 'w-[var(--platform-nav-expanded)] flex-row',
          surface.base
        )}
        data-navigation={collapsed ? 'compact' : 'expanded'}
      >
        {collapsed ? (
          <>
            <div className="flex w-full flex-col items-center gap-2">
              <Brand brand={brand} collapsed />
              <div className="flex flex-col items-center gap-0.5">
                <NotificationCenter initialIdentity={notificationIdentity} side="right" />
                <SearchButton />
              </div>
            </div>

            <div className="mt-5 min-h-0 w-full flex-1 overflow-y-auto overscroll-contain px-1 py-1.5">
              <Suspense fallback={null}>
                <Navigation
                  campaignsEnabled={campaignsEnabled}
                  collapsed
                  draftsEnabled={draftsEnabled}
                  draftsPlan={draftsPlan}
                  initialMode={initialMode}
                  paidPlan={paidPlan}
                  deniedPermissions={deniedPermissions}
                  role={role}
                  userId={notificationIdentity?.userId}
                  workspaceId={notificationIdentity?.workspaceId}
                />
              </Suspense>
            </div>

            <SidebarFooter
              collapsed
              navigation={navigation}
              onToggleNavigation={handleToggleNavigation}
              organizationName={organizationName}
              paidPlan={paidPlan}
              toggleButtonRef={toggleButtonRef}
              userId={notificationIdentity?.userId}
              workspaceId={notificationIdentity?.workspaceId}
            />
          </>
        ) : (
          <>
            <DualRailUtilityBar
              brand={brand}
              notificationIdentity={notificationIdentity}
              organizationName={organizationName}
              paidPlan={paidPlan}
            />
            <div
              data-dual-rail="panel"
              className="flex h-full min-w-0 flex-1 flex-col px-3 pt-3.5 pb-3"
            >
              <div className="flex h-8 shrink-0 items-center justify-between gap-2 ps-1.5">
                <PanelHeading brandName={brand.name} />
                <NavigationToggleButton
                  buttonRef={toggleButtonRef}
                  expanded={navigation.expanded}
                  onToggle={handleToggleNavigation}
                  ready={navigation.ready}
                />
              </div>

              <div className="mt-3.5 min-h-0 w-full flex-1 overflow-y-auto overscroll-contain px-1.5 py-1.5">
                <Suspense fallback={null}>
                  <Navigation
                    campaignsEnabled={campaignsEnabled}
                    collapsed={false}
                    draftsEnabled={draftsEnabled}
                    draftsPlan={draftsPlan}
                    hideBottomRail
                    initialMode={initialMode}
                    paidPlan={paidPlan}
                    deniedPermissions={deniedPermissions}
                    role={role}
                    userId={notificationIdentity?.userId}
                    workspaceId={notificationIdentity?.workspaceId}
                  />
                </Suspense>
              </div>

              <DualRailPanelFooter
                paidPlan={paidPlan}
                workspaceId={notificationIdentity?.workspaceId}
              />
            </div>
          </>
        )}
      </aside>

      <header
        className={cn(
          'platform-mobile-header z-30 flex shrink-0 items-center gap-2 border-b border-border md:hidden',
          surface.base
        )}
      >
        <Brand brand={brand} collapsed />
        <span aria-hidden="true" className="text-muted-foreground/50">
          /
        </span>
        <MobileHeaderTitle />
        <div className="ms-auto flex shrink-0 items-center gap-1">
          <SearchButton testId="mobile-header-search" />
          <ThemeToggle />
          <NotificationCenter initialIdentity={notificationIdentity} />
          <Sheet onOpenChange={setMobileOpen} open={mobileOpen && !isDesktop}>
            <SheetTrigger asChild>
              <Button
                variant="custom"
                size={null}
                aria-label={t('openNavigation')}
                className="grid size-11 place-items-center rounded-[var(--radius-row)] text-muted-foreground hover:bg-surface-hover hover:text-foreground"
                type="button"
              >
                <MenuIcon aria-hidden="true" className="size-5" />
              </Button>
            </SheetTrigger>
            <SheetContent
              data-platform-sidebar
              className="platform-overlay platform-navigation-drawer gap-0 border-border p-3"
              onEscapeKeyDown={(event) => {
                if (
                  event.target instanceof HTMLInputElement &&
                  event.target.type === 'search' &&
                  event.target.value.length > 0
                ) {
                  event.preventDefault()
                }
              }}
              side="left"
            >
              <SheetTitle className="sr-only">{t('navigation')}</SheetTitle>
              <div className="flex h-8 shrink-0 items-center justify-between gap-2 ps-2 pe-12">
                <Brand brand={brand} collapsed={false} />
                <SearchButton />
              </div>
              <div className="mt-5 min-h-0 flex-1 overflow-y-auto overscroll-contain px-1 py-1">
                <Suspense fallback={null}>
                  <Navigation
                    campaignsEnabled={campaignsEnabled}
                    collapsed={false}
                    draftsEnabled={draftsEnabled}
                    draftsPlan={draftsPlan}
                    initialMode={initialMode}
                    paidPlan={paidPlan}
                    deniedPermissions={deniedPermissions}
                    role={role}
                    userId={notificationIdentity?.userId}
                    workspaceId={notificationIdentity?.workspaceId}
                    onNavigate={() => setMobileOpen(false)}
                  />
                </Suspense>
              </div>
              <SidebarFooter
                collapsed={false}
                onNavigate={() => setMobileOpen(false)}
                organizationName={organizationName}
                paidPlan={paidPlan}
                userId={notificationIdentity?.userId}
                workspaceId={notificationIdentity?.workspaceId}
              />
            </SheetContent>
          </Sheet>
        </div>
      </header>
    </>
  )
}
