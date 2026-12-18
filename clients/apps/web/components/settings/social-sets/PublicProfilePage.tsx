'use client'

import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { ChannelIcon } from '@/components/drafts/channel-meta'
import { Group, Row } from '@/components/platform-ui'
import { SaveStatus, useSaveState } from '@/components/settings/controls'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { channelForPlatform } from '@/lib/content-drafts/serialize'
import { type SocialSetRecord, useSaveSocialSet } from './api'

/**
 * A set's public creator & release hub settings (RFC 024 + Phase 2.3).
 * Off by default; when enabled, shows public identity, optional bio/website,
 * recent already-published posts, and optional owned-audience email capture.
 */
export function PublicProfilePage({
  canManage,
  set,
}: {
  canManage: boolean
  set: SocialSetRecord
}) {
  const save = useSaveSocialSet(set.id)
  const [state, run] = useSaveState()
  const [copyError, setCopyError] = useState(false)
  const [bio, setBio] = useState(set.publicBio ?? '')
  const [websiteUrl, setWebsiteUrl] = useState(set.publicWebsiteUrl ?? '')
  const addressRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    setBio(set.publicBio ?? '')
    setWebsiteUrl(set.publicWebsiteUrl ?? '')
  }, [set.publicBio, set.publicWebsiteUrl])

  const url =
    typeof window === 'undefined'
      ? `/p/${set.publicSlug}`
      : `${window.location.origin}/p/${set.publicSlug}`
  const accounts = set.accounts.filter((account) => account.health !== 'removed')

  return (
    <div className="grid gap-6">
      <Group>
        <Row
          description="Every profile has its own public creator hub. Drafts, members, and credentials always stay private."
          label="Make profile public"
        >
          <div className="flex items-center gap-3">
            <SaveStatus state={state} />
            <Switch
              aria-label="Make profile public"
              checked={set.publicProfile}
              disabled={!canManage}
              onCheckedChange={(publicProfile) => void run(() => save({ publicProfile }))}
            />
          </div>
        </Row>
        {set.publicProfile ? (
          <>
            <Row description="Anyone with this address can see the profile." label="Public address">
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  aria-label="Public profile address"
                  onFocus={(event) => event.target.select()}
                  readOnly
                  ref={addressRef}
                  value={url}
                />
                <Button
                  onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(url)
                      setCopyError(false)
                      toast.success('Address copied.')
                    } catch {
                      setCopyError(true)
                      addressRef.current?.focus()
                      addressRef.current?.select()
                    }
                  }}
                  size="sm"
                  type="button"
                  variant="outline"
                >
                  Copy
                </Button>
                {copyError ? (
                  <p className="text-xs text-destructive" role="alert">
                    Clipboard access failed. Select the address and copy it manually.
                  </p>
                ) : null}
                <Button asChild size="sm" variant="outline">
                  <a href={url} rel="noreferrer" target="_blank">
                    Open
                  </a>
                </Button>
              </div>
            </Row>
            <Row
              description="Let visitors subscribe by email into your workspace Audience list (never resurrecting unsubscribed contacts)."
              label="Email capture form"
            >
              <Switch
                aria-label="Enable email capture on public profile"
                checked={Boolean(set.publicEmailCapture)}
                disabled={!canManage}
                onCheckedChange={(publicEmailCapture) =>
                  void run(() => save({ publicEmailCapture }))
                }
              />
            </Row>
            <Row
              description="Allow search engines to index this public creator hub. Off keeps robots set to noindex."
              label="Search-engine indexing"
            >
              <Switch
                aria-label="Allow search engines to index public profile"
                checked={Boolean(set.publicIndexable)}
                disabled={!canManage}
                onCheckedChange={(publicIndexable) => void run(() => save({ publicIndexable }))}
              />
            </Row>
            <Row
              description="Short bio and primary website CTA displayed at the top of your public hub."
              label="Bio & website link"
              layout="stacked"
            >
              <form
                className="grid gap-3"
                onSubmit={(event) => {
                  event.preventDefault()
                  void run(() => save({ publicBio: bio, publicWebsiteUrl: websiteUrl }))
                }}
              >
                <div className="grid gap-1">
                  <Label htmlFor="public-bio">Bio</Label>
                  <Textarea
                    disabled={!canManage}
                    id="public-bio"
                    maxLength={400}
                    onChange={(e) => setBio(e.target.value)}
                    placeholder="Building developer tools in public. Weekly changelog notes & architecture lessons."
                    rows={3}
                    value={bio}
                  />
                </div>
                <div className="grid gap-1">
                  <Label htmlFor="public-website">Website URL</Label>
                  <Input
                    disabled={!canManage}
                    id="public-website"
                    maxLength={300}
                    onChange={(e) => setWebsiteUrl(e.target.value)}
                    placeholder="https://yourproduct.com"
                    type="url"
                    value={websiteUrl}
                  />
                </div>
                {canManage ? (
                  <div>
                    <Button disabled={state === 'saving'} size="sm" type="submit" variant="outline">
                      Save hub details
                    </Button>
                  </div>
                ) : null}
              </form>
            </Row>
          </>
        ) : null}
      </Group>
      <section
        aria-label="Public profile preview"
        className="grid gap-3 rounded-card border border-border p-5"
      >
        <p className="text-xs font-medium text-muted-foreground">
          Preview{set.publicProfile ? '' : ' (not public)'}
        </p>
        <div className="flex items-center gap-3">
          <span
            aria-hidden
            className="size-10 rounded-full"
            style={{ backgroundColor: set.color }}
          />
          <div>
            <p className="text-lg font-medium text-foreground">{set.name}</p>
            {websiteUrl ? <p className="text-xs text-primary">{websiteUrl}</p> : null}
          </div>
        </div>
        {bio ? <p className="text-sm text-muted-foreground">{bio}</p> : null}
        {accounts.length === 0 ? (
          <p className="text-sm text-muted-foreground">No accounts to show yet.</p>
        ) : (
          <ul className="grid gap-2">
            {accounts.map((account) => {
              const channel = channelForPlatform(account.platform)
              return (
                <li className="flex items-center gap-2 text-sm" key={account.id}>
                  {channel ? <ChannelIcon channel={channel} className="size-4" /> : null}
                  <span className="text-foreground">{account.displayName ?? account.platform}</span>
                  {account.handle ? (
                    <span className="text-muted-foreground">@{account.handle}</span>
                  ) : null}
                </li>
              )
            })}
          </ul>
        )}
      </section>
    </div>
  )
}
