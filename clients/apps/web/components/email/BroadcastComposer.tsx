'use client'

import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { useTRPCClient } from '@/lib/trpc/react'

type SubscriberItem = {
  createdAt: string | Date
  email: string
  id: string
  name: string | null
  unsubscribedAt: string | Date | null
}

type AnnouncementItem = {
  id: string
  releaseDocument?: {
    release?: { id: string; title: string } | null
    revision?: number
  } | null
  scheduledFor?: string | Date | null
  status: string
}

/**
 * Owned-Audience Email Broadcast Composer & Subscriber Hub (Phase 2.3).
 * Surfaces the existing backend `audience` and `announcement` engines so founders
 * can turn rented social followers into an owned email list and send release updates.
 */
export function BroadcastComposer({ canPublish }: { canPublish: boolean }) {
  const trpc = useTRPCClient()
  const [reach, setReach] = useState<number>(0)
  const [subscribers, setSubscribers] = useState<SubscriberItem[]>([])
  const [announcements, setAnnouncements] = useState<AnnouncementItem[]>([])
  const [loading, setLoading] = useState(true)

  // Add subscriber form
  const [subEmail, setSubEmail] = useState('')
  const [subName, setSubName] = useState('')
  const [addingSub, setAddingSub] = useState(false)

  // Compose broadcast form
  const [subject, setSubject] = useState('')
  const [summary, setSummary] = useState('')
  const [ctaUrl, setCtaUrl] = useState('')
  const [sending, setSending] = useState(false)

  const loadData = useCallback(async () => {
    if (!canPublish) {
      setLoading(false)
      return
    }
    setLoading(true)
    try {
      const [reachRes, subsRes, annRes] = await Promise.all([
        trpc.announcement.reach.query(),
        trpc.audience.list.query({ includeUnsubscribed: false, limit: 100 }),
        trpc.announcement.list.query({ limit: 25 }),
      ])
      setReach(reachRes.reach)
      setSubscribers(subsRes.subscribers)
      setAnnouncements(annRes.announcements)
    } catch {
      toast.error('Could not load email audience data.')
    } finally {
      setLoading(false)
    }
  }, [canPublish, trpc])

  useEffect(() => {
    void loadData()
  }, [loadData])

  const addSubscriber = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!subEmail.trim()) return
    setAddingSub(true)
    try {
      const res = await trpc.audience.add.mutate({
        subscribers: [
          {
            email: subEmail.trim(),
            ...(subName.trim() ? { name: subName.trim() } : {}),
          },
        ],
      })
      setSubEmail('')
      setSubName('')
      await loadData()
      toast.success(
        res.added > 0
          ? 'Subscriber added to your owned audience.'
          : 'Address already exists (unsubscribed opt-outs are never resurrected).'
      )
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not add subscriber.')
    } finally {
      setAddingSub(false)
    }
  }

  const sendBroadcast = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!subject.trim() || !summary.trim()) return
    setSending(true)
    try {
      const idempotencyKey =
        typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
          ? crypto.randomUUID()
          : `broadcast-${Date.now()}`
      await trpc.announcement.broadcast.mutate({
        bodyMarkdown: summary.trim(),
        ...(ctaUrl.trim() ? { ctaUrl: ctaUrl.trim() } : {}),
        idempotencyKey,
        subject: subject.trim(),
      })
      setSubject('')
      setSummary('')
      setCtaUrl('')
      await loadData()
      toast.success(`Broadcast queued for ${reach} active subscribers.`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not queue email broadcast.')
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 px-6 py-6">
      <WorkspaceNav active="email" />
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">
            Owned Audience &amp; Email Broadcasts
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Convert social followers into subscribers via your public profile hub and ship release
            updates directly to their inbox.
          </p>
        </div>
        <div className="rounded-xl border border-border bg-card px-4 py-2 text-right">
          <p className="text-xs text-muted-foreground">Active subscribers</p>
          <p className="text-xl font-semibold text-foreground">{reach}</p>
        </div>
      </header>

      {!canPublish ? (
        <p className="rounded-xl border border-border bg-card p-5 text-sm text-muted-foreground">
          You need publishing permissions (`publish:manage`) to view subscribers and send email
          broadcasts.
        </p>
      ) : loading ? (
        <p className="text-sm text-muted-foreground">Loading audience…</p>
      ) : (
        <div className="grid gap-6 lg:grid-cols-2">
          <section className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
            <div>
              <h2 className="text-base font-semibold text-foreground">Compose Release Broadcast</h2>
              <p className="text-xs text-muted-foreground">
                Sends to all {reach} opted-in workspace subscribers with a 1-click unsubscribe link.
              </p>
            </div>
            <form className="grid gap-3" onSubmit={sendBroadcast}>
              <div className="grid gap-1">
                <Label htmlFor="email-subject">Subject / Release Headline</Label>
                <Input
                  id="email-subject"
                  maxLength={140}
                  onChange={(e) => setSubject(e.target.value)}
                  placeholder="What we shipped this week in v2.4"
                  required
                  value={subject}
                />
              </div>
              <div className="grid gap-1">
                <Label htmlFor="email-body">Update summary</Label>
                <Textarea
                  id="email-body"
                  maxLength={4_000}
                  onChange={(e) => setSummary(e.target.value)}
                  placeholder="Share the concrete improvements, benchmarks, and why it matters for users..."
                  required
                  rows={5}
                  value={summary}
                />
              </div>
              <div className="grid gap-1">
                <Label htmlFor="email-cta">Changelog or CTA URL (optional)</Label>
                <Input
                  id="email-cta"
                  onChange={(e) => setCtaUrl(e.target.value)}
                  placeholder="https://yourproduct.com/changelog"
                  type="url"
                  value={ctaUrl}
                />
              </div>
              <div>
                <Button
                  disabled={sending || reach === 0 || !subject.trim() || !summary.trim()}
                  type="submit"
                >
                  {sending
                    ? 'Queuing broadcast…'
                    : reach === 0
                      ? 'Add at least 1 subscriber first'
                      : `Send broadcast to ${reach} subscribers`}
                </Button>
              </div>
            </form>

            {announcements.length > 0 ? (
              <div className="grid gap-2 border-t border-border pt-4">
                <h3 className="text-xs font-medium uppercase tracking-wider text-muted-foreground">
                  Recent Broadcasts
                </h3>
                <ul className="grid gap-2 text-xs">
                  {announcements.map((item) => (
                    <li
                      className="flex items-center justify-between rounded-lg border border-border px-3 py-2"
                      key={item.id}
                    >
                      <span className="truncate font-medium text-foreground">
                        {item.releaseDocument?.release?.title ?? item.id}
                      </span>
                      <span className="rounded-full bg-muted px-2 py-0.5 text-muted-foreground">
                        {item.status}
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </section>

          <section className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
            <div>
              <h2 className="text-base font-semibold text-foreground">Subscribers</h2>
              <p className="text-xs text-muted-foreground">
                Add subscribers manually or turn on Email Capture on your Social Set&apos;s Public
                Profile settings to grow your list automatically.
              </p>
            </div>
            <form className="grid gap-3 sm:grid-cols-5" onSubmit={addSubscriber}>
              <div className="grid gap-1 sm:col-span-3">
                <Label htmlFor="sub-email">Email</Label>
                <Input
                  id="sub-email"
                  onChange={(e) => setSubEmail(e.target.value)}
                  placeholder="founder@example.com"
                  required
                  type="email"
                  value={subEmail}
                />
              </div>
              <div className="grid gap-1 sm:col-span-2">
                <Label htmlFor="sub-name">Name</Label>
                <Input
                  id="sub-name"
                  onChange={(e) => setSubName(e.target.value)}
                  placeholder="Optional"
                  value={subName}
                />
              </div>
              <div className="sm:col-span-5">
                <Button disabled={addingSub || !subEmail.trim()} size="sm" type="submit" variant="outline">
                  {addingSub ? 'Adding…' : 'Add subscriber'}
                </Button>
              </div>
            </form>

            {subscribers.length === 0 ? (
              <p className="rounded-lg border border-dashed border-border p-4 text-xs text-muted-foreground">
                No subscribers yet. Enable Email Capture on your public profile or add your first
                subscriber above.
              </p>
            ) : (
              <ul className="grid max-h-96 gap-2 overflow-y-auto text-xs">
                {subscribers.map((sub) => (
                  <li
                    className="flex items-center justify-between rounded-lg border border-border px-3 py-2"
                    key={sub.id}
                  >
                    <div className="min-w-0">
                      <p className="truncate font-medium text-foreground">{sub.email}</p>
                      {sub.name ? <p className="text-muted-foreground">{sub.name}</p> : null}
                    </div>
                    <span className="text-muted-foreground">
                      {new Date(sub.createdAt).toLocaleDateString()}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      )}
    </div>
  )
}
