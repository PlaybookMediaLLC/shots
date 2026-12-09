'use client'

import { usePathname } from 'next/navigation'
import { useId, useRef, useState } from 'react'
import { DownloadSimple, House, Microphone } from '@phosphor-icons/react'
import {
  ArrowBackIcon,
  CloseIcon,
  OutwardIcon,
  SearchIcon,
} from '@/components/platform-shell/icons'
import { NavRow } from '@/components/platform-shell/NavRow'
import { SidebarLink } from '@/components/platform-shell/SidebarLink'
import { FOUNDER_HUB_PAGE_ICONS } from '@/components/settings/founder-hub/page-icons'
import {
  FOUNDER_HUB_PAGES,
  findFounderHubPage,
} from '@/components/settings/founder-hub/pages'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { withoutLocale } from '@/lib/settings/appearance'

type FounderHubNavProps = {
  collapsed: boolean
  onNavigate?: () => void
}

/**
 * Dedicated contextual sidebar navigation rendered inside `PlatformSidebar`
 * whenever the user is inside the `/hub` Founder Hub application experience.
 * Mirrors Shots' `SettingsNav` search, clear button, back treatment, and group rhythm.
 */
export function FounderHubNav({ collapsed, onNavigate }: FounderHubNavProps) {
  const pathname = usePathname()
  const [search, setSearch] = useState('')
  const searchInputRef = useRef<HTMLInputElement | null>(null)
  const idPrefix = useId()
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
    <div className="flex min-h-full flex-col gap-4">
      <div data-platform-back>
        <NavRow
          active={false}
          collapsed={collapsed}
          href="/home"
          icon={ArrowBackIcon}
          label="Back to Shots"
          onNavigate={handleSelectResult}
        />
      </div>

      <nav
        aria-label="Founder Hub navigation"
        className="flex flex-1 flex-col gap-4"
        data-testid="founder-hub-nav"
      >
        {!collapsed ? (
          <div className="relative">
            <SearchIcon
              aria-hidden="true"
              className="pointer-events-none absolute top-1/2 start-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              aria-label="Search Founder Hub"
              className="h-8 pe-7 ps-8 text-sm [@media(pointer:coarse)]:min-h-11 [@media(pointer:coarse)]:pe-12 [&::-webkit-search-cancel-button]:appearance-none [&::-webkit-search-decoration]:appearance-none"
              onChange={(event) => setSearch(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Escape' && search) {
                  event.preventDefault()
                  event.stopPropagation()
                  setSearch('')
                }
              }}
              placeholder="Search Founder Hub"
              ref={searchInputRef}
              type="search"
              value={search}
            />
            {search ? (
              <Button
                aria-label="Clear Founder Hub search"
                className="absolute top-1/2 end-1 grid size-6 -translate-y-1/2 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-foreground/[0.06] hover:text-foreground"
                onClick={() => {
                  setSearch('')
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
        ) : null}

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

          {groups.map((group) => {
            const groupId = `${idPrefix}-hub-group-${group.toLowerCase().replace(/[^a-z0-9]+/g, '-')}`
            return (
              <div
                aria-labelledby={collapsed ? undefined : groupId}
                className="grid gap-0.5"
                key={group}
                role={collapsed ? undefined : 'group'}
              >
                {!collapsed ? (
                  <p className="platform-eyebrow mb-1 px-3" id={groupId}>
                    {group}
                  </p>
                ) : null}
                {visible
                  .filter((item) => item.group === group)
                  .map((item) => {
                    const Icon = FOUNDER_HUB_PAGE_ICONS[item.id]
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
            )
          })}

          {!hasAnyMatches ? (
            <p role="status" className="px-3 text-sm text-muted-foreground">
              No Founder Hub pages match &ldquo;{search.trim()}&rdquo;.
            </p>
          ) : null}
        </div>

        {!collapsed ? (
          <div className="mt-auto border-t border-border/70 pt-3">
            <SidebarLink
              className="flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-foreground/[0.04] hover:text-foreground"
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
    </div>
  )
}
