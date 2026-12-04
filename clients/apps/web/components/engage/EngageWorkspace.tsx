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
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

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
  const [topics, setTopics] = useState<EngagementTopic[]>([])
  const [opportunities, setOpportunities] = useState<EngagementOpportunity[]>([])
  const [inbox, setInbox] = useState<SocialInboxReply[]>([])
  const [query, setQuery] = useState('')
  const [srcHN, setSrcHN] = useState(true)
  const [srcBsky, setSrcBsky] = useState(true)
  const [srcReddit, setSrcReddit] = useState(true)
  const [scanning, setScanning] = useState(false)
  const [draftingId, setDraftingId] = useState<string | null>(null)
  const [editedReplies, setEditedReplies] = useState<Record<string, string>>({})

  const activeSetId = sets[0]?.id

  const loadAll = useCallback(async (signal?: AbortSignal) => {
    try {
      const [topicsRes, oppRes, inboxRes] = await Promise.all([
        fetch('/api/v1/engage/topics', { signal }),
        fetch('/api/v1/engage/opportunities', { signal }),
        fetch('/api/v1/engage/inbox', { signal }),
      ])
      if (signal?.aborted) return
      if (topicsRes.ok) {
        const data = (await topicsRes.json()) as { items: EngagementTopic[] }
        setTopics(data.items ?? [])
      }
      if (oppRes.ok) {
        const data = (await oppRes.json()) as { items: EngagementOpportunity[] }
        setOpportunities(data.items ?? [])
      }
      if (inboxRes.ok) {
        const data = (await inboxRes.json()) as { items: SocialInboxReply[] }
        setInbox(data.items ?? [])
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void loadAll(controller.signal)
    return () => controller.abort()
  }, [loadAll])

  const addTopic = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!query.trim()) return
    const sources: Array<'hn' | 'bluesky' | 'reddit'> = []
    if (srcHN) sources.push('hn')
    if (srcBsky) sources.push('bluesky')
    if (srcReddit) sources.push('reddit')
    const res = await fetch('/api/v1/engage/topics', {
      body: JSON.stringify({
        query: query.trim(),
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
  }

  const removeTopic = async (topicId: string) => {
    const res = await fetch(`/api/v1/engage/topics/${encodeURIComponent(topicId)}`, {
      method: 'DELETE',
    })
    if (!res.ok) return
    setTopics((prev) => prev.filter((t) => t.id !== topicId))
  }

  const scanNow = async () => {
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
    } finally {
      setScanning(false)
    }
  }

  const draftReply = async (item: EngagementOpportunity) => {
    setDraftingId(item.id)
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
    } finally {
      setDraftingId(null)
    }
  }

  const updateOpportunity = async (
    itemId: string,
    status: EngagementOpportunity['status']
  ) => {
    const res = await fetch(`/api/v1/engage/opportunities/${encodeURIComponent(itemId)}`, {
      body: JSON.stringify({ status }),
      headers: { 'Content-Type': 'application/json' },
      method: 'PATCH',
    })
    if (!res.ok) return
    setOpportunities((prev) =>
      status === 'DISMISSED'
        ? prev.filter((item) => item.id !== itemId)
        : prev.map((item) => (item.id === itemId ? { ...item, status } : item))
    )
  }

  const updateInboxStatus = async (itemId: string, status: SocialInboxReply['status']) => {
    const res = await fetch(`/api/v1/engage/inbox/${encodeURIComponent(itemId)}`, {
      body: JSON.stringify({ status }),
      headers: { 'Content-Type': 'application/json' },
      method: 'PATCH',
    })
    if (!res.ok) return
    setInbox((prev) => prev.map((item) => (item.id === itemId ? { ...item, status } : item)))
  }

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 px-6 py-6">
      <WorkspaceNav active="engage" />
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">
            Engagement Radar &amp; Reply Inbox
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Solve cold-start distribution by answering real developer questions on Hacker News,
            Bluesky, and Reddit. Strictly human-posted — Shots never auto-replies or scrapes private
            accounts.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            onClick={() => setTab('radar')}
            size="sm"
            type="button"
            variant={tab === 'radar' ? 'default' : 'outline'}
          >
            ICP Radar ({opportunities.length})
          </Button>
          <Button
            onClick={() => setTab('inbox')}
            size="sm"
            type="button"
            variant={tab === 'inbox' ? 'default' : 'outline'}
          >
            Reply Inbox ({inbox.filter((r) => r.status === 'UNREAD').length})
          </Button>
        </div>
      </header>

      {tab === 'radar' ? (
        <div className="grid gap-6 lg:grid-cols-3">
          <aside className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
            <div className="flex items-center justify-between gap-2">
              <h2 className="text-sm font-semibold text-foreground">Watched ICP Topics</h2>
              {canEdit ? (
                <Button
                  disabled={scanning || topics.length === 0}
                  onClick={() => void scanNow()}
                  size="sm"
                  type="button"
                >
                  {scanning ? 'Scanning…' : 'Scan public feeds'}
                </Button>
              ) : null}
            </div>

            {canEdit ? (
              <form className="grid gap-3" onSubmit={addTopic}>
                <div className="grid gap-1">
                  <Label htmlFor="engage-topic">Pain point or keyword</Label>
                  <Input
                    id="engage-topic"
                    maxLength={120}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder="e.g. app store screenshots, social scheduler"
                    value={query}
                  />
                </div>
                <div className="flex flex-wrap gap-3 text-xs">
                  <Label className="flex items-center gap-1.5">
                    <Checkbox checked={srcHN} onCheckedChange={(v) => setSrcHN(v === true)} />
                    Hacker News
                  </Label>
                  <Label className="flex items-center gap-1.5">
                    <Checkbox checked={srcBsky} onCheckedChange={(v) => setSrcBsky(v === true)} />
                    Bluesky
                  </Label>
                  <Label className="flex items-center gap-1.5">
                    <Checkbox
                      checked={srcReddit}
                      onCheckedChange={(v) => setSrcReddit(v === true)}
                    />
                    Reddit
                  </Label>
                </div>
                <Button disabled={query.trim().length < 2} size="sm" type="submit" variant="outline">
                  Add watch
                </Button>
              </form>
            ) : null}

            <ul className="grid gap-2">
              {topics.map((topic) => (
                <li
                  className="flex items-center justify-between gap-2 rounded-lg border border-border px-3 py-2 text-xs"
                  key={topic.id}
                >
                  <div>
                    <p className="font-medium text-foreground">{topic.query}</p>
                    <p className="text-muted-foreground">{topic.sources.join(', ')}</p>
                  </div>
                  {canEdit ? (
                    <Button
                      onClick={() => void removeTopic(topic.id)}
                      size="sm"
                      type="button"
                      variant="ghost"
                    >
                      Remove
                    </Button>
                  ) : null}
                </li>
              ))}
            </ul>
          </aside>

          <section className="grid content-start gap-3 lg:col-span-2">
            {opportunities.length === 0 ? (
              <div className="rounded-xl border border-dashed border-border bg-card p-8 text-center">
                <p className="text-sm font-medium text-foreground">No opportunities surfaced yet</p>
                <p className="mt-1 text-xs text-muted-foreground">
                  Add 2–3 problem keywords on the left and click &ldquo;Scan public feeds&rdquo; to
                  find live developer conversations you can genuinely help with.
                </p>
              </div>
            ) : (
              opportunities.map((item) => {
                const draftText = editedReplies[item.id] ?? item.draftedReply ?? ''
                return (
                  <article
                    className="grid gap-3 rounded-xl border border-border bg-card p-4"
                    key={item.id}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                      <div className="flex items-center gap-2">
                        <span className="rounded-full bg-primary/10 px-2 py-0.5 font-medium uppercase text-primary">
                          {item.source}
                        </span>
                        <span className="text-muted-foreground">{item.authorHandle}</span>
                        <span className="rounded-full bg-muted px-2 py-0.5 text-muted-foreground">
                          Match {item.relevanceScore}%
                        </span>
                      </div>
                      <span className="text-muted-foreground">{item.status}</span>
                    </div>
                    <div>
                      <h3 className="text-sm font-semibold text-foreground">{item.title}</h3>
                      {item.excerpt ? (
                        <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                          {item.excerpt}
                        </p>
                      ) : null}
                    </div>
                    {draftText ? (
                      <div className="grid gap-2 rounded-lg border border-border bg-background/60 p-3">
                        <Label className="text-xs text-muted-foreground">
                          Drafted helpful reply (review &amp; post manually)
                        </Label>
                        <Textarea
                          onChange={(e) =>
                            setEditedReplies((prev) => ({ ...prev, [item.id]: e.target.value }))
                          }
                          rows={3}
                          value={draftText}
                        />
                        <div className="flex flex-wrap gap-2">
                          <Button
                            onClick={async () => {
                              await navigator.clipboard.writeText(draftText)
                              toast.success('Reply copied to clipboard.')
                            }}
                            size="sm"
                            type="button"
                            variant="outline"
                          >
                            Copy reply
                          </Button>
                          <Button asChild size="sm" variant="default">
                            <a href={item.url} rel="noreferrer" target="_blank">
                              Open thread to reply
                            </a>
                          </Button>
                        </div>
                      </div>
                    ) : null}
                    <div className="flex flex-wrap items-center gap-2">
                      {canEdit ? (
                        <Button
                          disabled={draftingId === item.id}
                          onClick={() => void draftReply(item)}
                          size="sm"
                          type="button"
                          variant="outline"
                        >
                          {draftingId === item.id
                            ? 'Drafting helpful reply…'
                            : 'Draft helpful reply'}
                        </Button>
                      ) : null}
                      <Button asChild size="sm" variant="ghost">
                        <a href={item.url} rel="noreferrer" target="_blank">
                          Open source thread
                        </a>
                      </Button>
                      {canEdit ? (
                        <>
                          <Button
                            onClick={() => void updateOpportunity(item.id, 'REPLIED')}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Mark replied
                          </Button>
                          <Button
                            onClick={() => void updateOpportunity(item.id, 'DISMISSED')}
                            size="sm"
                            type="button"
                            variant="ghost"
                          >
                            Dismiss
                          </Button>
                        </>
                      ) : null}
                    </div>
                  </article>
                )
              })
            )}
          </section>
        </div>
      ) : (
        <section className="grid gap-3">
          {inbox.length === 0 ? (
            <div className="rounded-xl border border-dashed border-border bg-card p-8 text-center">
              <p className="text-sm font-medium text-foreground">Reply inbox is caught up</p>
              <p className="mt-1 text-xs text-muted-foreground">
                Replies to your recent published Bluesky and Mastodon posts appear here when you run
                Scan now so you can respond inside the golden first hour.
              </p>
            </div>
          ) : (
            inbox.map((reply) => (
              <article
                className="flex flex-wrap items-start justify-between gap-4 rounded-xl border border-border bg-card p-4"
                key={reply.id}
              >
                <div className="grid gap-1">
                  <div className="flex items-center gap-2 text-xs text-muted-foreground">
                    <span className="font-medium uppercase text-foreground">{reply.platform}</span>
                    <span>@{reply.authorHandle || reply.authorName}</span>
                    <span>· {reply.status}</span>
                  </div>
                  <p className="text-sm text-foreground">{reply.body}</p>
                </div>
                <div className="flex items-center gap-2">
                  {reply.remoteUrl ? (
                    <Button asChild size="sm" variant="outline">
                      <a href={reply.remoteUrl} rel="noreferrer" target="_blank">
                        Reply on {reply.platform}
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
                      Mark replied
                    </Button>
                  ) : null}
                </div>
              </article>
            ))
          )}
        </section>
      )}
    </div>
  )
}
