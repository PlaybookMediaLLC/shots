'use client'

import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import type {
  EngagementOpportunity,
  EngagementTopic,
  SocialInboxReply,
  SocialSet,
} from 'screenshot-studio-backend-sdk'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import {
  AddIcon,
  AiModelsIcon,
  CheckIcon,
  CopyIcon,
  DeleteIcon,
  OutwardIcon,
  PublishIcon,
  RefreshIcon,
  SearchIcon,
  VerifiedIcon,
} from '@/components/platform-shell/icons'
import { EmptyState, Group, Page, Pill, type PillTone, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { Segmented } from '@/components/write/batch/Segmented'
import { platformLabel } from '@/lib/content-drafts/serialize'
import { cn } from '@/lib/utils'

const STARTER_TOPICS = ['postgres migrations', 'app store screenshots', 'social scheduler']

function sourceTone(source: string): PillTone {
  switch (source.toLowerCase()) {
    case 'hn':
      return 'yellow'
    case 'bluesky':
      return 'blue'
    case 'reddit':
      return 'red'
    case 'mastodon':
    case 'mastodon-custom':
      return 'purple'
    default:
      return 'gray'
  }
}

function sourceLabel(source: string): string {
  switch (source.toLowerCase()) {
    case 'hn':
      return 'Hacker News'
    case 'reddit':
      return 'Reddit'
    default:
      return platformLabel(source)
  }
}

function statusTone(status: string): PillTone {
  switch (status) {
    case 'REPLIED':
      return 'green'
    case 'SAVED':
      return 'blue'
    case 'UNREAD':
    case 'NEW':
      return 'yellow'
    default:
      return 'gray'
  }
}

function initialFor(primary?: string | null, fallback?: string | null): string {
  const source = primary?.trim() || fallback?.trim() || '?'
  return Array.from(source)[0]?.toUpperCase() ?? '?'
}

async function copyText(text: string, successMessage: string) {
  try {
    if (!navigator.clipboard?.writeText) throw new Error('Clipboard API unavailable')
    await navigator.clipboard.writeText(text)
    toast.success(successMessage)
  } catch {
    toast.error('Could not copy to clipboard.')
  }
}

type InboxFilter = 'ACTIVE' | 'UNREAD' | 'REPLIED' | 'ARCHIVED'

type EngageWorkspaceProps = {
  canEdit: boolean
  sets: SocialSet[]
}

/**
 * Compliant Engagement Radar & First-Hour Reply Inbox (Phase 2.1).
 * Surfaces public Hacker News, Bluesky, and Reddit discussions matching your ICP topics
 * and co-drafts helpful, zero-pitch replies for explicit human posting. Zero auto-reply bots.
 */
export function EngageWorkspace({ canEdit, sets }: EngageWorkspaceProps) {
  const [tab, setTab] = useState<'radar' | 'inbox'>('radar')
  const [inboxFilter, setInboxFilter] = useState<InboxFilter>('ACTIVE')
  const [topics, setTopics] = useState<EngagementTopic[]>([])
  const [opportunities, setOpportunities] = useState<EngagementOpportunity[]>([])
  const [inbox, setInbox] = useState<SocialInboxReply[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const [srcHN, setSrcHN] = useState(true)
  const [srcBsky, setSrcBsky] = useState(true)
  const [srcReddit, setSrcReddit] = useState(true)
  const [addingTopic, setAddingTopic] = useState(false)
  const [scanning, setScanning] = useState(false)
  const [draftingIds, setDraftingIds] = useState<ReadonlySet<string>>(() => new Set())
  const [editedReplies, setEditedReplies] = useState<Record<string, string>>({})

  const activeSetId = sets[0]?.id

  const loadAll = useCallback(async (signal?: AbortSignal) => {
    setLoadError(null)
    try {
      const [topicsRes, oppRes, inboxRes] = await Promise.all([
        fetch('/api/v1/engage/topics', { signal }),
        fetch('/api/v1/engage/opportunities', { signal }),
        fetch('/api/v1/engage/inbox', { signal }),
      ])
      if (signal?.aborted) return
      if (!topicsRes.ok || !oppRes.ok || !inboxRes.ok) {
        setLoadError('Could not load engagement radar data.')
        return
      }
      const [topicsData, oppData, inboxData] = await Promise.all([
        topicsRes.json() as Promise<{ items: EngagementTopic[] }>,
        oppRes.json() as Promise<{ items: EngagementOpportunity[] }>,
        inboxRes.json() as Promise<{ items: SocialInboxReply[] }>,
      ])
      if (signal?.aborted) return
      setTopics(topicsData.items ?? [])
      setOpportunities(oppData.items ?? [])
      setInbox(inboxData.items ?? [])
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
      setLoadError('Could not load engagement radar data.')
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void loadAll(controller.signal)
    return () => controller.abort()
  }, [loadAll])

  const addTopic = async (event: React.FormEvent) => {
    event.preventDefault()
    const trimmed = query.trim()
    if (trimmed.length < 2 || addingTopic) return
    setAddingTopic(true)
    try {
      const sources: Array<'hn' | 'bluesky' | 'reddit'> = []
      if (srcHN) sources.push('hn')
      if (srcBsky) sources.push('bluesky')
      if (srcReddit) sources.push('reddit')
      const res = await fetch('/api/v1/engage/topics', {
        body: JSON.stringify({
          query: trimmed,
          socialSetId: activeSetId ?? null,
          sources: sources.length ? sources : ['hn', 'bluesky', 'reddit'],
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Could not add radar topic.')
        return
      }
      const created = (await res.json()) as EngagementTopic
      setTopics((prev) => [created, ...prev])
      setQuery('')
      toast.success(`Watching "${created.query}".`)
    } catch {
      toast.error('Network error while adding radar topic.')
    } finally {
      setAddingTopic(false)
    }
  }

  const removeTopic = async (topicId: string) => {
    try {
      const res = await fetch(`/api/v1/engage/topics/${encodeURIComponent(topicId)}`, {
        method: 'DELETE',
      })
      if (!res.ok) {
        toast.error('Could not remove radar topic.')
        return
      }
      setTopics((prev) => prev.filter((t) => t.id !== topicId))
    } catch {
      toast.error('Network error while removing radar topic.')
    }
  }

  const scanNow = async () => {
    if (scanning) return
    setScanning(true)
    try {
      const res = await fetch('/api/v1/engage/scan', {
        body: JSON.stringify({}),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Could not scan public feeds right now.')
        return
      }
      const data = (await res.json()) as { items: EngagementOpportunity[] }
      await loadAll()
      toast.success(
        data.items.length > 0
          ? `Found ${data.items.length} fresh discussions.`
          : 'Scan complete — no new matches yet.'
      )
    } catch {
      toast.error('Network error while scanning public feeds.')
    } finally {
      setScanning(false)
    }
  }

  const draftReply = async (item: EngagementOpportunity) => {
    if (draftingIds.has(item.id)) return
    setDraftingIds((prev) => {
      const next = new Set(prev)
      next.add(item.id)
      return next
    })
    try {
      const res = await fetch('/api/v1/engage/draft-reply', {
        body: JSON.stringify({
          authorHandle: item.authorHandle,
          excerpt: item.excerpt || item.title,
          socialSetId: activeSetId,
          source: item.source,
          title: item.title,
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Could not draft a reply.')
        return
      }
      const data = (await res.json()) as { reply: string }
      setEditedReplies((prev) => ({ ...prev, [item.id]: data.reply }))
      const saveRes = await fetch(`/api/v1/engage/opportunities/${encodeURIComponent(item.id)}`, {
        body: JSON.stringify({ draftedReply: data.reply, status: 'SAVED' }),
        headers: { 'Content-Type': 'application/json' },
        method: 'PATCH',
      })
      if (!saveRes.ok) {
        toast.error('Reply drafted locally, but could not save status to the workspace.')
        return
      }
      setOpportunities((prev) =>
        prev.map((opp) =>
          opp.id === item.id ? { ...opp, draftedReply: data.reply, status: 'SAVED' } : opp
        )
      )
      toast.success('Helpful reply drafted — edit and post manually in the thread.')
    } catch {
      toast.error('Network error while drafting reply.')
    } finally {
      setDraftingIds((prev) => {
        const next = new Set(prev)
        next.delete(item.id)
        return next
      })
    }
  }

  const updateOpportunity = async (
    itemId: string,
    status: EngagementOpportunity['status']
  ) => {
    try {
      const res = await fetch(`/api/v1/engage/opportunities/${encodeURIComponent(itemId)}`, {
        body: JSON.stringify({ status }),
        headers: { 'Content-Type': 'application/json' },
        method: 'PATCH',
      })
      if (!res.ok) {
        toast.error('Could not update opportunity status.')
        return
      }
      setOpportunities((prev) =>
        status === 'DISMISSED'
          ? prev.filter((item) => item.id !== itemId)
          : prev.map((item) => (item.id === itemId ? { ...item, status } : item))
      )
    } catch {
      toast.error('Network error while updating opportunity.')
    }
  }

  const updateInboxStatus = async (itemId: string, status: SocialInboxReply['status']) => {
    try {
      const res = await fetch(`/api/v1/engage/inbox/${encodeURIComponent(itemId)}`, {
        body: JSON.stringify({ status }),
        headers: { 'Content-Type': 'application/json' },
        method: 'PATCH',
      })
      if (!res.ok) {
        toast.error('Could not update reply status.')
        return
      }
      setInbox((prev) => prev.map((item) => (item.id === itemId ? { ...item, status } : item)))
    } catch {
      toast.error('Network error while updating reply status.')
    }
  }

  const unreadCount = inbox.filter((r) => r.status === 'UNREAD').length
  const visibleInbox =
    inboxFilter === 'ACTIVE'
      ? inbox.filter((item) => item.status !== 'ARCHIVED')
      : inbox.filter((item) => item.status === inboxFilter)

  return (
    <div className="flex min-h-full flex-col">
      <WorkspaceNav active="engage" />
      <Page
        actions={
          <>
            <Segmented
              label="Engage view"
              onChange={setTab}
              options={[
                ['radar', `ICP Radar (${opportunities.length})`],
                ['inbox', `Reply Inbox (${unreadCount})`],
              ]}
              value={tab}
            />
            {canEdit ? (
              <Button
                disabled={scanning || topics.length === 0}
                onClick={() => void scanNow()}
                type="button"
              >
                <RefreshIcon
                  aria-hidden="true"
                  className={cn('size-4', scanning && 'animate-spin')}
                />
                {scanning ? 'Scanning…' : 'Scan public feeds'}
              </Button>
            ) : null}
          </>
        }
        description="Find real developer questions on Hacker News, Bluesky, and Reddit and answer early commenters on your published posts. Strictly human-posted — never auto-replied."
        title="Engagement Radar & Reply Inbox"
      >
        {loading ? (
          <div aria-label="Loading Engage" className="grid gap-6 xl:grid-cols-12" role="status">
            <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-4" />
            <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-8" />
          </div>
        ) : loadError ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
              <span>{loadError}</span>
              <Button onClick={() => void loadAll()} size="sm" type="button" variant="outline">
                Retry
              </Button>
            </AlertDescription>
          </Alert>
        ) : tab === 'radar' ? (
          <div className="grid items-start gap-8 xl:grid-cols-12">
            {/* Left rail: Watched ICP Topics */}
            <aside className="flex min-w-0 flex-col gap-5 xl:col-span-4">
              <Section
                description="Track 2–5 concrete buyer pain points across public feeds."
                title="Watched ICP topics"
              >
                <Group>
                  {canEdit ? (
                    <form className="flex flex-col gap-3.5 px-4 py-4" onSubmit={addTopic}>
                      <div className="grid gap-1.5">
                        <Label
                          className="text-caption text-muted-foreground"
                          htmlFor="engage-topic"
                        >
                          Pain point or keyword
                        </Label>
                        <Input
                          id="engage-topic"
                          maxLength={120}
                          onChange={(e) => setQuery(e.target.value)}
                          placeholder="e.g. postgres migrations, app screenshots"
                          value={query}
                        />
                      </div>

                      <div className="flex flex-wrap gap-2">
                        <Label
                          className={cn(
                            'flex cursor-pointer items-center gap-2 rounded-full border px-2.5 py-1 text-caption transition-colors',
                            srcHN
                              ? 'border-amber-500/40 bg-amber-500/10 text-foreground'
                              : 'border-border text-muted-foreground hover:text-foreground'
                          )}
                        >
                          <Checkbox
                            checked={srcHN}
                            onCheckedChange={(v) => setSrcHN(v === true)}
                          />
                          Hacker News
                        </Label>
                        <Label
                          className={cn(
                            'flex cursor-pointer items-center gap-2 rounded-full border px-2.5 py-1 text-caption transition-colors',
                            srcBsky
                              ? 'border-sky-500/40 bg-sky-500/10 text-foreground'
                              : 'border-border text-muted-foreground hover:text-foreground'
                          )}
                        >
                          <Checkbox
                            checked={srcBsky}
                            onCheckedChange={(v) => setSrcBsky(v === true)}
                          />
                          Bluesky
                        </Label>
                        <Label
                          className={cn(
                            'flex cursor-pointer items-center gap-2 rounded-full border px-2.5 py-1 text-caption transition-colors',
                            srcReddit
                              ? 'border-rose-500/40 bg-rose-500/10 text-foreground'
                              : 'border-border text-muted-foreground hover:text-foreground'
                          )}
                        >
                          <Checkbox
                            checked={srcReddit}
                            onCheckedChange={(v) => setSrcReddit(v === true)}
                          />
                          Reddit
                        </Label>
                      </div>

                      <Button
                        disabled={addingTopic || query.trim().length < 2}
                        size="sm"
                        type="submit"
                        variant="outline"
                      >
                        <AddIcon aria-hidden="true" className="size-3.5" />
                        {addingTopic ? 'Adding…' : 'Add watch'}
                      </Button>
                    </form>
                  ) : null}

                  {topics.length === 0 ? (
                    <div className="flex flex-col gap-2.5 px-4 py-4">
                      <p className="text-caption text-muted-foreground">
                        {canEdit
                          ? 'Try watching a developer problem you can genuinely answer:'
                          : 'No ICP topics are being watched yet.'}
                      </p>
                      {canEdit ? (
                        <div className="flex flex-wrap gap-1.5">
                          {STARTER_TOPICS.map((suggestion) => (
                            <Button
                              disabled={addingTopic}
                              key={suggestion}
                              onClick={() => setQuery(suggestion)}
                              size="sm"
                              type="button"
                              variant="ghost"
                            >
                              + {suggestion}
                            </Button>
                          ))}
                        </div>
                      ) : null}
                    </div>
                  ) : (
                    <ul className="divide-y divide-[var(--divider,var(--border))]">
                      {topics.map((topic) => (
                        <li
                          className="group flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/30"
                          key={topic.id}
                        >
                          <div className="min-w-0">
                            <p className="truncate text-ui-lg font-medium text-foreground">
                              {topic.query}
                            </p>
                            <div className="mt-1.5 flex flex-wrap gap-1.5">
                              {topic.sources.map((src) => (
                                <Pill key={src} tone={sourceTone(src)}>
                                  {sourceLabel(src)}
                                </Pill>
                              ))}
                            </div>
                          </div>
                          {canEdit ? (
                            <Button
                              aria-label={`Remove ${topic.query}`}
                              className="shrink-0 text-muted-foreground opacity-70 transition-opacity hover:text-destructive focus-visible:opacity-100 group-hover:opacity-100"
                              onClick={() => void removeTopic(topic.id)}
                              size="icon"
                              type="button"
                              variant="ghost"
                            >
                              <DeleteIcon aria-hidden="true" className="size-4" />
                            </Button>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  )}

                  <div className="flex items-start gap-2.5 bg-muted/20 px-4 py-3 text-caption text-muted-foreground">
                    <VerifiedIcon
                      aria-hidden="true"
                      className="mt-0.5 size-4 shrink-0 text-[var(--success)]"
                    />
                    <span>
                      Strictly human-in-the-loop. Shots reads only public APIs and never posts
                      automated replies or scrapes private accounts.
                    </span>
                  </div>
                </Group>
              </Section>
            </aside>

            {/* Right main feed: Surfaced Conversations */}
            <div className="flex min-w-0 flex-col gap-5 xl:col-span-8">
              <Section
                description="High-signal threads where builders are asking for help right now."
                title={`Surfaced conversations (${opportunities.length})`}
              >
                {opportunities.length === 0 ? (
                  <EmptyState
                    action={
                      canEdit && topics.length > 0 ? (
                        <Button disabled={scanning} onClick={() => void scanNow()} type="button">
                          <RefreshIcon
                            aria-hidden="true"
                            className={cn('size-4', scanning && 'animate-spin')}
                          />
                          {scanning ? 'Scanning public feeds…' : 'Scan public feeds now'}
                        </Button>
                      ) : null
                    }
                    description="Add 2–3 concrete problem keywords on the left, then scan Hacker News, Bluesky, and Reddit to surface conversations worth a real human reply."
                    icon={SearchIcon}
                    title="No opportunities surfaced yet"
                  />
                ) : (
                  <div className="flex flex-col gap-3">
                    {opportunities.map((item) => {
                      const hasScratchpad = item.id in editedReplies || Boolean(item.draftedReply)
                      const draftText = editedReplies[item.id] ?? item.draftedReply ?? ''
                      const isDrafting = draftingIds.has(item.id)
                      return (
                        <article
                          className="flex min-w-0 flex-col gap-3.5 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] p-5 transition-colors hover:border-foreground/20"
                          key={item.id}
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex flex-wrap items-center gap-2">
                              <Pill tone={sourceTone(item.source)}>
                                {sourceLabel(item.source)}
                              </Pill>
                              <span className="text-caption font-medium text-foreground">
                                {item.authorHandle}
                              </span>
                              <Pill tone="gray">Match {item.relevanceScore}%</Pill>
                            </div>
                            <Pill tone={statusTone(item.status)}>{item.status}</Pill>
                          </div>

                          <div className="flex min-w-0 flex-col gap-1.5">
                            <h3 className="text-body font-medium text-foreground [overflow-wrap:anywhere]">
                              {item.title}
                            </h3>
                            {item.excerpt ? (
                              <p className="text-ui leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                                {item.excerpt}
                              </p>
                            ) : null}
                          </div>

                          {hasScratchpad ? (
                            <div className="flex flex-col gap-2.5 rounded-xl border border-border bg-background/60 p-3.5">
                              <div className="flex items-center justify-between gap-2">
                                <Label
                                  className="text-caption font-medium text-muted-foreground"
                                  htmlFor={`reply-${item.id}`}
                                >
                                  Helpful human reply scratchpad (edit &amp; post manually)
                                </Label>
                                <span className="text-caption text-muted-foreground">
                                  {draftText.length} chars
                                </span>
                              </div>
                              <Textarea
                                id={`reply-${item.id}`}
                                onChange={(e) =>
                                  setEditedReplies((prev) => ({
                                    ...prev,
                                    [item.id]: e.target.value,
                                  }))
                                }
                                readOnly={!canEdit}
                                rows={3}
                                value={draftText}
                              />
                              <div className="flex flex-wrap items-center gap-2">
                                <Button
                                  disabled={!draftText.trim()}
                                  onClick={() =>
                                    void copyText(
                                      draftText,
                                      'Reply copied — open the thread to post it yourself.'
                                    )
                                  }
                                  size="sm"
                                  type="button"
                                  variant="outline"
                                >
                                  <CopyIcon aria-hidden="true" className="size-3.5" />
                                  Copy reply
                                </Button>
                                {canEdit && item.status !== 'REPLIED' ? (
                                  <Button
                                    onClick={() => void updateOpportunity(item.id, 'REPLIED')}
                                    size="sm"
                                    type="button"
                                  >
                                    <CheckIcon aria-hidden="true" className="size-3.5" />
                                    Mark as replied
                                  </Button>
                                ) : null}
                              </div>
                            </div>
                          ) : null}

                          <div className="flex flex-wrap items-center gap-2 border-t border-[var(--divider,var(--border))] pt-3">
                            {canEdit ? (
                              <Button
                                disabled={isDrafting}
                                onClick={() => void draftReply(item)}
                                size="sm"
                                type="button"
                                variant="outline"
                              >
                                <AiModelsIcon aria-hidden="true" className="size-3.5" />
                                {isDrafting ? 'Drafting helpful reply…' : 'Draft helpful reply'}
                              </Button>
                            ) : null}
                            <Button asChild size="sm" variant="ghost">
                              <a href={item.url} rel="noopener noreferrer" target="_blank">
                                Open thread
                                <OutwardIcon aria-hidden="true" className="size-3.5" />
                              </a>
                            </Button>
                            {canEdit && !hasScratchpad && item.status !== 'REPLIED' ? (
                              <Button
                                onClick={() => void updateOpportunity(item.id, 'REPLIED')}
                                size="sm"
                                type="button"
                                variant="ghost"
                              >
                                <CheckIcon aria-hidden="true" className="size-3.5" />
                                Mark replied
                              </Button>
                            ) : null}
                            {canEdit ? (
                              <Button
                                className="ms-auto text-muted-foreground hover:text-foreground"
                                onClick={() => void updateOpportunity(item.id, 'DISMISSED')}
                                size="sm"
                                type="button"
                                variant="ghost"
                              >
                                Dismiss
                              </Button>
                            ) : null}
                          </div>
                        </article>
                      )
                    })}
                  </div>
                )}
              </Section>
            </div>
          </div>
        ) : (
          <Section
            actions={
              <Segmented
                label="Filter replies"
                onChange={setInboxFilter}
                options={[
                  ['ACTIVE', 'Active'],
                  ['UNREAD', 'Unread'],
                  ['REPLIED', 'Replied'],
                  ['ARCHIVED', 'Archived'],
                ]}
                value={inboxFilter}
              />
            }
            description="Respond to early commenters within the first hour — one of the strongest organic reach signals across social feeds."
            title="First-hour reply inbox"
          >
            {visibleInbox.length === 0 ? (
              <EmptyState
                description="Public replies on your published Bluesky and Mastodon posts sync here when you run Scan public feeds, and any channel can also ingest replies via API."
                icon={PublishIcon}
                title={
                  inboxFilter === 'ACTIVE'
                    ? 'No incoming replies synced yet'
                    : `No ${inboxFilter.toLowerCase()} replies`
                }
              />
            ) : (
              <Group>
                {visibleInbox.map((reply) => {
                  const initial = initialFor(reply.authorName, reply.authorHandle)
                  return (
                    <div className="flex flex-col gap-3 px-4 py-4" key={reply.id}>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-2.5">
                          <span
                            aria-hidden="true"
                            className="grid size-7 shrink-0 place-items-center rounded-full border border-border bg-muted text-caption font-medium text-foreground"
                          >
                            {initial}
                          </span>
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-ui-lg font-medium text-foreground">
                              {reply.authorName || reply.authorHandle}
                            </span>
                            {reply.authorHandle ? (
                              <span className="text-caption text-muted-foreground">
                                @{reply.authorHandle.replace(/^@/, '')}
                              </span>
                            ) : null}
                            <Pill tone={sourceTone(reply.platform)}>
                              {sourceLabel(reply.platform)}
                            </Pill>
                          </div>
                        </div>
                        <Pill tone={statusTone(reply.status)}>{reply.status}</Pill>
                      </div>

                      <p className="ps-9 text-ui leading-relaxed text-foreground/90 [overflow-wrap:anywhere]">
                        {reply.body}
                      </p>

                      <div className="flex flex-wrap items-center gap-2 ps-9">
                        {reply.remoteUrl ? (
                          <Button asChild size="sm" variant="outline">
                            <a href={reply.remoteUrl} rel="noopener noreferrer" target="_blank">
                              Reply in thread
                              <OutwardIcon aria-hidden="true" className="size-3.5" />
                            </a>
                          </Button>
                        ) : null}
                        {canEdit && reply.status !== 'REPLIED' ? (
                          <Button
                            onClick={() => void updateInboxStatus(reply.id, 'REPLIED')}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            <CheckIcon aria-hidden="true" className="size-3.5" />
                            Mark replied
                          </Button>
                        ) : null}
                        {canEdit && reply.status !== 'ARCHIVED' ? (
                          <Button
                            className="text-muted-foreground hover:text-foreground"
                            onClick={() => void updateInboxStatus(reply.id, 'ARCHIVED')}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Archive
                          </Button>
                        ) : canEdit && reply.status === 'ARCHIVED' ? (
                          <Button
                            className="text-muted-foreground hover:text-foreground"
                            onClick={() => void updateInboxStatus(reply.id, 'UNREAD')}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Restore
                          </Button>
                        ) : null}
                      </div>
                    </div>
                  )
                })}
              </Group>
            )}
          </Section>
        )}
      </Page>
    </div>
  )
}
