'use client'

import { CaretDownIcon } from '@phosphor-icons/react/dist/ssr/CaretDown'
import { WarningIcon } from '@phosphor-icons/react/dist/ssr/Warning'
import { useWriteRouter } from '@/components/write/write-context'

import Link from 'next/link'
import type { SocialAccountHealth } from 'screenshot-studio-backend-sdk'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { ChannelIcon } from '@/components/drafts/channel-meta'
import { hasDefaultProfileName } from '@/components/settings/social-sets/api'
import { socialSetHref } from '@/components/workspace/settings-sections'
import { cn } from '@/lib/utils'
import { rememberSet, useWrite, type WriteSet } from './write-context'
import { platformLabel } from '@/lib/content-drafts/serialize'

/** An account's health in words, for a hint or a warning. */
export function healthLabel(health: SocialAccountHealth): string {
  switch (health) {
    case 'connected':
      return 'Connected'
    case 'unverified':
      return 'Credentials unverified: reconnect it'
    case 'reconnect_required':
      return 'Needs reconnecting'
    case 'expired':
      return 'Expired: reconnect it'
    case 'revoked':
      return 'Access revoked: reconnect it'
    case 'permission_required':
      return 'Needs a permission: reconnect it'
    case 'removed':
      return 'Removed'
  }
}

/** A set's colour dot. */
export function SetDot({ color, className }: { color: string; className?: string }) {
  return (
    <span
      aria-hidden
      className={cn('inline-block size-2.5 shrink-0 rounded-full', className)}
      style={{ backgroundColor: color }}
    />
  )
}

/**
 * The profile the library and composer write as (RFC 024). Sets with the
 * same name stay apart: each shows its accounts' handles, and the id is what
 * is used. Sets are created and edited in workspace settings.
 */
export function SocialSetSwitcher({ className }: { className?: string } = {}) {
  const router = useWriteRouter()
  const { activeId, canManageSets, data, setQuery } = useWrite()
  const active = data.activeSet
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          aria-label={`Profile: ${active?.name ?? 'none'}`}
          className={cn(
            'flex h-9 w-full min-w-0 items-center gap-2 rounded-lg px-2 text-left text-sm text-foreground hover:bg-foreground/[0.05]',
            className
          )}
          data-testid="social-set-switcher"
          size={null}
          type="button"
          variant="custom"
        >
          {active ? <SetDot color={active.color} /> : null}
          <span className="min-w-0 flex-1 whitespace-normal break-words font-medium">
            {active?.name ?? 'No profile'}
          </span>
          {active ? (
            <span className="hidden xl:contents">
              <SetAccounts set={active} />
            </span>
          ) : null}
          {active?.needsAttention ? (
            <span
              className="text-xs text-amber-700 dark:text-amber-300"
              title="An account needs attention"
            >
              <WarningIcon aria-label="An account needs attention" className="size-3.5" />
            </span>
          ) : null}
          <CaretDownIcon aria-hidden className="size-3.5 text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80">
        <DropdownMenuLabel>Profiles</DropdownMenuLabel>
        {data.sets.map((set) => (
          <DropdownMenuItem
            className="flex items-center gap-2"
            key={set.id}
            onSelect={() => {
              rememberSet(set.id)
              // A draft open from another set is that set's: leave it for the library.
              if (
                activeId &&
                activeId !== 'plan' &&
                activeId !== 'settings' &&
                activeId !== 'analyze' &&
                set.id !== data.activeSet?.id
              )
                router.push(`/publish?set=${encodeURIComponent(set.id)}`)
              else setQuery({ account: undefined, q: undefined, set: set.id, tag: undefined })
            }}
          >
            <SetDot color={set.color} />
            <span className="min-w-0 flex-1">
              <span className="block truncate">{set.name}</span>
              <span className="block truncate text-[0.6875rem] text-muted-foreground">
                {set.accounts.length === 0
                  ? 'No accounts yet'
                  : set.accounts
                      .map((account) => (account.handle ? `@${account.handle}` : account.platform))
                      .join(' · ')}
              </span>
            </span>
            {set.visibility === 'PRIVATE' ? (
              <span className="text-[0.625rem] text-muted-foreground" title="Only its owner sees it">
                private
              </span>
            ) : null}
            {set.id === active?.id ? <span aria-label="Current set">✓</span> : null}
          </DropdownMenuItem>
        ))}
        {canManageSets ? (
          <>
            <DropdownMenuSeparator />
            {active ? (
              <DropdownMenuItem asChild>
                <Link href={socialSetHref(active.id)}>
                  {hasDefaultProfileName(active.name) ? 'Name this profile…' : `Edit ${active.name}…`}
                </Link>
              </DropdownMenuItem>
            ) : null}
            <DropdownMenuItem asChild>
              <Link href="/settings/publishing-brands">New profile…</Link>
            </DropdownMenuItem>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** A set's account icons, with a warning on any that needs attention. */
export function SetAccounts({ set }: { set: WriteSet }) {
  return (
    <span className="flex shrink-0 items-center gap-1 text-muted-foreground">
      {set.accounts.map((account) => (
        <span
          className={cn(account.health !== 'connected' && 'text-amber-700 dark:text-amber-300')}
          key={account.id}
          title={`${account.displayName ?? account.handle ?? platformLabel(account.platform)}${
            account.health === 'connected' ? '' : `: ${healthLabel(account.health).toLowerCase()}`
          }`}
        >
          <ChannelIcon channel={account.channel} />
        </span>
      ))}
    </span>
  )
}
