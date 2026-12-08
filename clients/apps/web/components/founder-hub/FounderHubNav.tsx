'use client'

import { usePathname } from 'next/navigation'
import { useState } from 'react'
import {
  AddressBook,
  ArrowsClockwise,
  Bell,
  BookOpen,
  Brain,
  ChartLine,
  CheckSquare,
  Code,
  CreditCard,
  DownloadSimple,
  FileText,
  Gear,
  Gift,
  House,
  Lightning,
  LockKey,
  Microphone,
  ShieldCheck,
  Sun,
  User,
  UsersThree,
  VideoCamera,
  Waveform,
} from '@phosphor-icons/react'
import { ArrowBackIcon, OutwardIcon } from '@/components/platform-shell/icons'
import { NavRow } from '@/components/platform-shell/NavRow'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import {
  FOUNDER_HUB_PAGES,
  findFounderHubPage,
  type FounderHubPage,
} from '@/components/settings/founder-hub/pages'
import { Input } from '@/components/ui/input'
import { withoutLocale } from '@/lib/settings/appearance'

const HUB_PAGE_ICONS = {
  account: User,
  general: Gear,
  appearance: Sun,
  dictionary: BookOpen,
  meetings: VideoCamera,
  privacy: ShieldCheck,
  notifications: Bell,
  permissions: LockKey,
  templates: FileText,
  dictation: Microphone,
  intelligence: Brain,
  transcription: Waveform,
  automations: Lightning,
  sync: ArrowsClockwise,
  todo: CheckSquare,
  developers: Code,
  crm: AddressBook,
  billing: CreditCard,
  team: UsersThree,
  referrals: Gift,
  imports: DownloadSimple,
  insights: ChartLine,
} satisfies Record<FounderHubPage, typeof User>

type FounderHubNavProps = {
  collapsed: boolean
  onNavigate?: () => void
}

/**
 * Dedicated contextual sidebar navigation rendered inside `PlatformSidebar`
 * whenever the user is inside the `/hub` Founder Hub application experience.
 */
export function FounderHubNav({ collapsed, onNavigate }: FounderHubNavProps) {
  const pathname = usePathname()
  const [search, setSearch] = useState('')
  const normalized = withoutLocale(pathname).replace(/\/+$/, '') || '/'
  const currentSegment = normalized.startsWith('/hub/') ? normalized.slice('/hub/'.length) : ''
  const currentPage = currentSegment ? findFounderHubPage(currentSegment) : undefined
  const isOverview = normalized === '/hub'

  // Ignore any typed search filter while collapsed so the icon rail can never be trapped blank.
  const needle = collapsed ? '' : search.trim().toLowerCase()
  const showOverview = !needle || 'overview home'.includes(needle)
  const showVoiceNotes = !needle || 'voice notes capture'.includes(needle)
  const visible = FOUNDER_HUB_PAGES.filter((item) => {
    if (!needle) return true
    return (
      item.title.toLowerCase().includes(needle) ||
      item.group.toLowerCase().includes(needle) ||
      item.id.toLowerCase().includes(needle)
    )
  })
  const groups = [...new Set(visible.map((item) => item.group))]
  const hasAnyMatches = showOverview || showVoiceNotes || visible.length > 0

  const handleSelectResult = () => {
    if (search) setSearch('')
    onNavigate?.()
  }

  return (
    <nav
      aria-label="Founder Hub navigation"
      data-testid="founder-hub-nav"
      className="flex min-h-full flex-col gap-3"
    >
      <div className="grid gap-1">
        <NavRow
          active={false}
          collapsed={collapsed}
          href="/home"
          icon={ArrowBackIcon}
          label="Back to Shots"
          onNavigate={handleSelectResult}
        />
        {!collapsed ? (
          <div className="pt-1">
            <Input
              aria-label="Search Founder Hub"
              className="h-8"
              onChange={(event) => setSearch(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Escape' && search) {
                  event.preventDefault()
                  event.stopPropagation()
                  setSearch('')
                }
              }}
              placeholder="Search Founder Hub"
              type="search"
              value={search}
            />
          </div>
        ) : null}
      </div>

      <div className="flex flex-1 flex-col gap-4 pe-1 pb-4">
        {showOverview || showVoiceNotes ? (
          <div className="grid gap-0.5">
            {showOverview ? (
              <NavRow
                active={isOverview}
                collapsed={collapsed}
                href="/hub"
                icon={House}
                label="Overview"
                onNavigate={handleSelectResult}
              />
            ) : null}
            {showVoiceNotes ? (
              <NavRow
                active={false}
                collapsed={collapsed}
                href="/create/voice"
                icon={Microphone}
                label="Voice notes"
                onNavigate={handleSelectResult}
              />
            ) : null}
          </div>
        ) : null}

        {groups.map((group) => (
          <div key={group} className="grid gap-0.5">
            {!collapsed ? (
              <span className="px-2.5 pb-1 text-[0.6875rem] font-medium tracking-wider text-muted-foreground/70 uppercase">
                {group}
              </span>
            ) : null}
            {visible
              .filter((item) => item.group === group)
              .map((item) => {
                const Icon = HUB_PAGE_ICONS[item.id]
                return (
                  <NavRow
                    key={item.id}
                    active={currentPage === item.id}
                    collapsed={collapsed}
                    href={`/hub/${item.id}`}
                    icon={Icon}
                    label={item.title}
                    onNavigate={handleSelectResult}
                  />
                )
              })}
          </div>
        ))}

        {!hasAnyMatches ? (
          <p role="status" className="px-2.5 py-2 text-xs text-muted-foreground">
            No Founder Hub pages match &ldquo;{search.trim()}&rdquo;.
          </p>
        ) : null}
      </div>

      {!collapsed ? (
        <div className="mt-auto border-t border-border/70 pt-2.5">
          <SidebarLink
            className="flex items-center gap-1.5 px-2 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
            href="/founder-hub"
            onNavigate={onNavigate}
          >
            <DownloadSimple aria-hidden="true" className="size-3.5 shrink-0" />
            Download desktop app
            <OutwardIcon aria-hidden="true" className="ms-auto size-3 shrink-0" />
          </SidebarLink>
        </div>
      ) : null}
    </nav>
  )
}
