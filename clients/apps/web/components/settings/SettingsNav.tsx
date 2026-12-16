'use client'

import { useQuery } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import { usePathname } from 'next/navigation'
import { useEffect, useId, useRef, useState, useSyncExternalStore } from 'react'
import { z } from 'zod'
import {
  AddBusinessIcon,
  AdminIcon,
  AgentIcon,
  AiModelsIcon,
  ArrowBackIcon,
  BrushIcon,
  CalendarIcon,
  CloseIcon,
  CodeIcon,
  ContrastIcon,
  CreditCardIcon,
  ExtensionIcon,
  GearIcon,
  GroupIcon,
  HubIcon,
  InstallIcon,
  InstructionsIcon,
  InventoryIcon,
  LinkIcon,
  LockIcon,
  LoginIcon,
  MicrophoneIcon,
  NotificationsIcon,
  PersonIcon,
  ReceiptIcon,
  ScienceIcon,
  SearchIcon,
  SettingsIcon,
  VoiceIcon,
  WebIcon,
} from '@/components/platform-shell/icons'
import { type NavIcon, NavRow } from '@/components/platform-shell/NavRow'
import { settingsOrigin } from '@/components/platform-shell/PageVisits'
import { Button } from '@/components/ui/button'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import {
  partitionSettingsNav,
  type SettingId,
  type SettingSection,
  settingsGroupTitle,
  settingsHref,
  settingsSectionAt,
} from '@/components/workspace/settings-sections'
import { founderHubDeviceSchema } from 'screenshot-studio-backend-sdk'
import { accessAllows } from '@/lib/auth/permissions'
import { withoutLocale } from '@/lib/settings/appearance'
import { settingsRequest } from '@/lib/settings/client'

const noSubscription = () => () => {}

const founderHubDevicesSchema = z.array(founderHubDeviceSchema)

const ICONS = {
  'founder-hub': HubIcon,
  profile: PersonIcon,
  notifications: NotificationsIcon,
  appearance: ContrastIcon,
  security: LockIcon,
  install: InstallIcon,
  general: GearIcon,
  billing: CreditCardIcon,
  members: GroupIcon,
  roles: AdminIcon,
  voice: MicrophoneIcon,
  'new-team': AddBusinessIcon,
  'ai-models': AiModelsIcon,
  'ai-instructions': InstructionsIcon,
  brand: BrushIcon,
  product: InventoryIcon,
  surfaces: WebIcon,
  'queue-schedule': CalendarIcon,
  'publishing-preferences': SettingsIcon,
  sharing: LinkIcon,
  'social-sets': VoiceIcon,
  channels: HubIcon,
  integrations: ExtensionIcon,
  agents: AgentIcon,
  sso: LoginIcon,
  audit: ReceiptIcon,
  'permission-groups': LockIcon,
  whitelabel: ContrastIcon,
  api: CodeIcon,
  experimental: ScienceIcon,
} satisfies Record<SettingId, NavIcon>

function SectionRows({
  collapsed,
  current,
  items,
  onNavigate,
  showGroupHint = false,
}: {
  collapsed: boolean
  current?: SettingId
  items: readonly SettingSection[]
  onNavigate?: () => void
  showGroupHint?: boolean
}) {
  return (
    <>
      {items.map((section) => (
        <NavRow
          active={section.id === current}
          badge={
            showGroupHint && !collapsed ? (
              <span
                aria-hidden="true"
                className="ms-auto max-w-[6.5rem] truncate text-label font-normal text-muted-foreground"
              >
                {settingsGroupTitle(section.id)}
              </span>
            ) : undefined
          }
          collapsed={collapsed}
          href={settingsHref(section)}
          icon={ICONS[section.id]}
          key={section.id}
          label={section.title}
          onNavigate={onNavigate}
        />
      ))}
    </>
  )
}

/**
 * Queries Founder Hub desktop devices only while Settings is open and no
 * explicit `founderHubConnected` override was provided, reusing the same cache
 * key as `FounderHubSettings`. Fails closed to `false` while loading or on error.
 */
function useFounderHubConnected(userId?: string, override?: boolean): boolean {
  const devices = useQuery({
    enabled: override === undefined && Boolean(userId),
    queryFn: ({ signal }) =>
      settingsRequest('/api/founder-hub/devices', founderHubDevicesSchema, { signal }),
    queryKey: ['founder-hub-devices', userId ?? ''],
    refetchOnWindowFocus: false,
    retry: false,
    staleTime: 5 * 60_000,
  })
  if (override !== undefined) return override
  return (devices.data?.length ?? 0) > 0
}

/**
 * Simplified, role- and plan-aware settings sidebar: shows <=12 essential
 * sections by default and tucks advanced, enterprise, and secondary routes
 * inside a collapsible "Advanced & Enterprise" disclosure. Search matches across
 * every eligible section immediately, and visiting any tucked route expands
 * the disclosure automatically so the active item stays highlighted.
 */
export function SettingsNav({
  collapsed,
  deniedPermissions = [],
  draftsEnabled = true,
  founderHubConnected: founderHubConnectedOverride,
  onNavigate,
  paidPlan = true,
  role = 'viewer',
  userId,
}: {
  collapsed: boolean
  deniedPermissions?: readonly string[]
  draftsEnabled?: boolean
  founderHubConnected?: boolean
  onNavigate?: () => void
  paidPlan?: boolean
  role?: string
  userId?: string
}) {
  const t = useTranslations('platformNavigation')
  const pathname = usePathname()
  const [query, setQuery] = useState('')
  const current = settingsSectionAt(withoutLocale(pathname ?? '/'))?.id
  const [prevSection, setPrevSection] = useState(current)
  const [manualOpen, setManualOpen] = useState<boolean | null>(null)
  if (prevSection !== current) {
    setPrevSection(current)
    setManualOpen(null)
  }
  // Settings pages never write the origin, so it only changes on the way in.
  const origin = useSyncExternalStore(noSubscription, settingsOrigin, () => '/home')
  const founderHubConnected = useFounderHubConnected(userId, founderHubConnectedOverride)

  const canManageWorkspace = accessAllows({ deniedPermissions, role }, 'workspace:update')
  const canManageBilling = accessAllows({ deniedPermissions, role }, 'billing:manage')
  const nav = partitionSettingsNav({
    canManageBilling,
    canManageWorkspace,
    currentId: current,
    draftsEnabled,
    founderHubConnected,
    paidPlan,
    // The compact rail has no search box, so search applies only when expanded.
    search: collapsed ? '' : query,
  })
  const idPrefix = useId()
  const navRef = useRef<HTMLElement | null>(null)
  const searchInputRef = useRef<HTMLInputElement | null>(null)
  const moreOpen = manualOpen ?? nav.expandSecondaryByDefault

  // Only scroll an active tucked section into view on navigation/auto-expand, never
  // when manually toggling Advanced & Enterprise from a primary section at the top.
  useEffect(() => {
    if (!current || collapsed || nav.searching || !nav.expandSecondaryByDefault || !moreOpen) return
    const navElement = navRef.current
    if (!navElement) return
    const scrollActive = () => {
      const active = navElement.querySelector<HTMLElement>('[aria-current="page"]')
      if (active && typeof active.scrollIntoView === 'function') {
        active.scrollIntoView({ block: 'nearest' })
      }
    }
    const rafId = requestAnimationFrame(scrollActive)
    const disclosure = navElement.querySelector<HTMLElement>('[data-slot="disclosure-content"]')
    const handleTransitionEnd = (event: TransitionEvent) => {
      if (event.target === disclosure) scrollActive()
    }
    disclosure?.addEventListener('transitionend', handleTransitionEnd)
    return () => {
      cancelAnimationFrame(rafId)
      disclosure?.removeEventListener('transitionend', handleTransitionEnd)
    }
  }, [collapsed, current, moreOpen, nav.expandSecondaryByDefault, nav.searching])

  const handleSearchResultNavigate = () => {
    setQuery('')
    onNavigate?.()
  }

  return (
    <div className="flex min-h-full flex-col gap-4">
      <div data-platform-back>
        <NavRow
          active={false}
          collapsed={collapsed}
          href={origin}
          icon={ArrowBackIcon}
          label={t('back')}
          name={t('leaveSettings')}
          onNavigate={onNavigate}
        />
      </div>
      <nav
        aria-label="Settings sections"
        className="grid gap-4"
        data-testid="settings-nav"
        ref={navRef}
      >
        {collapsed ? null : (
          <div className="relative">
            <SearchIcon
              aria-hidden="true"
              className="pointer-events-none absolute top-1/2 start-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              aria-label="Search settings"
              className="h-8 pe-7 ps-8 text-sm [@media(pointer:coarse)]:min-h-11 [@media(pointer:coarse)]:pe-12 [&::-webkit-search-cancel-button]:appearance-none [&::-webkit-search-decoration]:appearance-none"
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Escape' && query) {
                  event.preventDefault()
                  event.stopPropagation()
                  setQuery('')
                }
              }}
              placeholder="Search settings"
              ref={searchInputRef}
              type="search"
              value={query}
            />
            {query ? (
              <Button
                aria-label="Clear settings search"
                className="absolute top-1/2 end-1 grid size-6 -translate-y-1/2 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-foreground/[0.06] hover:text-foreground"
                onClick={() => {
                  setQuery('')
                  searchInputRef.current?.focus()
                }}
                size={null}
                type="button"
                variant="custom"
              >
                <CloseIcon aria-hidden="true" className="size-3.5" />
              </Button>
            ) : null}
          </div>
        )}

        {nav.searching ? (
          nav.searchMatches.length === 0 ? (
            <p className="px-3 text-sm text-muted-foreground" role="status">
              No settings match your search.
            </p>
          ) : (
            <div className="grid gap-0.5">
              <SectionRows
                collapsed={false}
                current={current}
                items={nav.searchMatches}
                onNavigate={handleSearchResultNavigate}
                showGroupHint
              />
            </div>
          )
        ) : (
          <>
            {nav.primaryGroups.map((group) => (
              <div
                aria-labelledby={collapsed ? undefined : `${idPrefix}-settings-group-${group.id}`}
                className="grid gap-0.5"
                key={group.id}
                role={collapsed ? undefined : 'group'}
              >
                {collapsed ? null : (
                  <p
                    className="platform-eyebrow mb-1 px-3"
                    id={`${idPrefix}-settings-group-${group.id}`}
                  >
                    {group.title}
                  </p>
                )}
                <SectionRows
                  collapsed={collapsed}
                  current={current}
                  items={group.items}
                  onNavigate={onNavigate}
                />
              </div>
            ))}

            {nav.secondaryCount > 0 ? (
              collapsed ? (
                <div className="grid gap-0.5 border-t border-border pt-3">
                  {nav.secondaryGroups.map((group) => (
                    <SectionRows
                      collapsed
                      current={current}
                      items={group.items}
                      key={group.id}
                      onNavigate={onNavigate}
                    />
                  ))}
                </div>
              ) : (
                <div className="border-t border-border pt-3">
                  <Disclosure onOpenChange={setManualOpen} open={moreOpen}>
                    <DisclosureTrigger
                      className="gap-1 rounded-lg px-1 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-foreground/[0.04] hover:text-foreground"
                      data-testid="settings-more-trigger"
                    >
                      <span className="block tracking-tight">Advanced &amp; Enterprise</span>
                      {!moreOpen && (
                        <span className="block font-normal tabular-nums">{nav.secondaryCount} more</span>
                      )}
                    </DisclosureTrigger>
                    <DisclosureContent className="grid gap-3 pt-2">
                      {moreOpen
                        ? nav.secondaryGroups.map((group) => (
                            <div
                              aria-labelledby={`${idPrefix}-settings-group-${group.id}`}
                              className="grid gap-0.5"
                              key={group.id}
                              role="group"
                            >
                              <p
                                className="platform-eyebrow mb-1 px-3"
                                id={`${idPrefix}-settings-group-${group.id}`}
                              >
                                {group.title}
                              </p>
                              <SectionRows
                                collapsed={false}
                                current={current}
                                items={group.items}
                                onNavigate={onNavigate}
                              />
                            </div>
                          ))
                        : null}
                    </DisclosureContent>
                  </Disclosure>
                </div>
              )
            ) : null}
          </>
        )}
      </nav>
    </div>
  )
}
