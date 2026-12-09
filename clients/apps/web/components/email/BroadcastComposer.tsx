'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import dynamic from 'next/dynamic'
import Link from 'next/link'
import { SparkleIcon } from '@phosphor-icons/react/dist/ssr/Sparkle'
import { toast } from 'sonner'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import {
  AddIcon,
  GroupIcon,
  LinkIcon,
  LockIcon,
  OutwardIcon,
  PublishIcon,
  VerifiedIcon,
} from '@/components/platform-shell/icons'
import { EmptyState, Group, Page, Pill, type PillTone, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { useTRPCClient } from '@/lib/trpc/react'

const EmailOpenUiDesigner = dynamic(() => import('@/components/openui/EmailOpenUiDesigner'), {
  ssr: false,
})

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

function broadcastStatusTone(status: string): PillTone {
  switch (status.toUpperCase()) {
    case 'DELIVERED':
    case 'SENT':
    case 'COMPLETED':
      return 'green'
    case 'PROCESSING':
    case 'SCHEDULED':
    case 'QUEUED':
      return 'blue'
    case 'FAILED':
    case 'CANCELLED':
      return 'red'
    default:
      return 'gray'
  }
}

function initialFor(primary?: string | null, fallback?: string | null): string {
  const source = primary?.trim() || fallback?.trim() || '?'
  return Array.from(source)[0]?.toUpperCase() ?? '?'
}

function newIdempotencyKey(): string {
  return typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `broadcast-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

/**
 * Owned-Audience Email Broadcast Composer & Subscriber Hub (Phase 2.3).
 * Uses Shots' Polar/console layout: hairline reach summary strip, editorial
 * newsletter composer with envelope bar, and clean subscriber & broadcast lists.
 */
export function BroadcastComposer({ canPublish }: { canPublish: boolean }) {
  const trpc = useTRPCClient()
  const [reach, setReach] = useState<number>(0)
  const [subscribers, setSubscribers] = useState<SubscriberItem[]>([])
  const [announcements, setAnnouncements] = useState<AnnouncementItem[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  // Add subscriber form
  const [subEmail, setSubEmail] = useState('')
  const [subName, setSubName] = useState('')
  const [addingSub, setAddingSub] = useState(false)

  // Compose broadcast form
  const [subject, setSubject] = useState('')
  const [summary, setSummary] = useState('')
  const [ctaUrl, setCtaUrl] = useState('')
  const [sending, setSending] = useState(false)
  const [showAiDesigner, setShowAiDesigner] = useState(false)
  // Keep a stable per-draft idempotency key across retries / double-Enter until the draft changes or succeeds.
  const idempotencyKeyRef = useRef<string>(newIdempotencyKey())

  const updateSubject = (value: string) => {
    setSubject(value)
    idempotencyKeyRef.current = newIdempotencyKey()
  }

  const updateSummary = (value: string) => {
    setSummary(value)
    idempotencyKeyRef.current = newIdempotencyKey()
  }

  const updateCtaUrl = (value: string) => {
    setCtaUrl(value)
    idempotencyKeyRef.current = newIdempotencyKey()
  }

  const loadData = useCallback(
    async (options: { silent?: boolean } = {}) => {
      if (!canPublish) {
        setLoading(false)
        return
      }
      if (!options.silent) setLoading(true)
      setLoadError(null)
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
        if (options.silent) {
          toast.error('Could not refresh email audience data.')
        } else {
          setLoadError('Could not load email audience data.')
        }
      } finally {
        if (!options.silent) setLoading(false)
      }
    },
    [canPublish, trpc]
  )

  useEffect(() => {
    void loadData()
  }, [loadData])

  const addSubscriber = async (event: React.FormEvent) => {
    event.preventDefault()
    if (addingSub || !subEmail.trim()) return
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
      await loadData({ silent: true })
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
    if (sending || reach === 0 || !subject.trim() || !summary.trim()) return
    setSending(true)
    try {
      await trpc.announcement.broadcast.mutate({
        bodyMarkdown: summary.trim(),
        ...(ctaUrl.trim() ? { ctaUrl: ctaUrl.trim() } : {}),
        idempotencyKey: idempotencyKeyRef.current,
        subject: subject.trim(),
      })
      idempotencyKeyRef.current = newIdempotencyKey()
      setSubject('')
      setSummary('')
      setCtaUrl('')
      await loadData({ silent: true })
      toast.success(`Broadcast queued for ${reach} active subscribers.`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not queue email broadcast.')
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="flex min-h-full flex-col">
      <WorkspaceNav active="email" />
      <Page
        actions={
          <Button asChild size="sm" variant="outline">
            <Link href="/settings/publishing-brands">
              Public capture settings
              <OutwardIcon aria-hidden="true" className="size-3.5" />
            </Link>
          </Button>
        }
        description="Convert rented social followers into an owned subscriber list through your public profile hub, and ship crisp release updates straight to their inbox."
        title="Owned Audience & Email Broadcasts"
      >
        {!canPublish ? (
          <EmptyState
            description="You need publishing permissions (publish:manage) to view subscribers and send release broadcasts."
            icon={LockIcon}
            title="Publishing permission required"
          />
        ) : loading ? (
          <div aria-label="Loading email audience" className="grid gap-6" role="status">
            <div className="grid gap-3 sm:grid-cols-3">
              {Array.from({ length: 3 }, (_, i) => (
                <Skeleton className="h-[88px] w-full rounded-[14.4px]" key={i} />
              ))}
            </div>
            <div className="grid gap-8 xl:grid-cols-12">
              <Skeleton className="h-96 w-full rounded-[14.4px] xl:col-span-7" />
              <Skeleton className="h-96 w-full rounded-[14.4px] xl:col-span-5" />
            </div>
          </div>
        ) : loadError ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
              <span>{loadError}</span>
              <Button onClick={() => void loadData()} size="sm" type="button" variant="outline">
                Retry
              </Button>
            </AlertDescription>
          </Alert>
        ) : (
          <div className="flex flex-col gap-8">
            {/* Compact 3-metric overview strip */}
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Active subscribers</span>
                  <Pill tone={reach > 0 ? 'green' : 'gray'}>
                    {reach > 0 ? 'Opted in' : 'Empty list'}
                  </Pill>
                </div>
                <p className="text-heading font-medium text-foreground">{reach}</p>
              </div>

              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Release broadcasts</span>
                  <span className="text-caption text-muted-foreground">Atomic queue</span>
                </div>
                <p className="text-heading font-medium text-foreground">{announcements.length}</p>
              </div>

              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Deliverability guard</span>
                  <Pill tone="blue">1-click opt-out</Pill>
                </div>
                <p className="flex items-center gap-1.5 text-ui text-muted-foreground">
                  <VerifiedIcon
                    aria-hidden="true"
                    className="size-4 shrink-0 text-[var(--success)]"
                  />
                  <span>Unsubscribed addresses are never resurrected</span>
                </p>
              </div>
            </div>

            <div className="grid items-start gap-8 xl:grid-cols-12">
              {/* Left 7 cols: Newsletter-style Broadcast Composer + Recent Broadcasts */}
              <div className="flex min-w-0 flex-col gap-8 xl:col-span-7">
                <Section
                  description="Creates the backing release record and schedules delivery to every opted-in subscriber in one atomic transaction."
                  title="Compose release broadcast"
                >
                  <Group>
                    {/* Envelope metadata bar */}
                    <div className="flex flex-wrap items-center justify-between gap-2 bg-muted/20 px-4 py-2.5 text-caption">
                      <div className="flex items-center gap-2 text-muted-foreground">
                        <GroupIcon aria-hidden="true" className="size-3.5" />
                        <span>
                          To:{' '}
                          <strong className="font-medium text-foreground">
                            All {reach} opted-in {reach === 1 ? 'subscriber' : 'subscribers'}
                          </strong>
                        </span>
                      </div>
                      <div className="flex items-center gap-2">
                        <Button
                          onClick={() => setShowAiDesigner((current) => !current)}
                          size="sm"
                          type="button"
                          variant={showAiDesigner ? 'secondary' : 'outline'}
                        >
                          <SparkleIcon aria-hidden="true" className="size-3.5" />
                          {showAiDesigner ? 'Hide OpenUI Designer' : 'Design with OpenUI AI'}
                        </Button>
                        <Pill tone={reach > 0 ? 'green' : 'yellow'}>
                          {reach > 0 ? 'Ready to queue' : 'Add 1 subscriber first'}
                        </Pill>
                      </div>
                    </div>

                    {showAiDesigner ? (
                      <div className="border-b border-[var(--divider,var(--border))] bg-muted/10">
                        <EmailOpenUiDesigner
                          onApplyDraft={(draft) => {
                            updateSubject(draft.subject)
                            updateSummary(draft.bodyMarkdown)
                            if (draft.ctaUrl) updateCtaUrl(draft.ctaUrl)
                          }}
                        />
                      </div>
                    ) : null}

                    <form
                      className="flex flex-col divide-y divide-[var(--divider,var(--border))]"
                      onSubmit={sendBroadcast}
                    >
                      <div className="grid gap-1.5 px-4 py-3.5">
                        <Label
                          className="text-caption text-muted-foreground"
                          htmlFor="email-subject"
                        >
                          Subject / Release Headline
                        </Label>
                        <Input
                          id="email-subject"
                          maxLength={140}
                          onChange={(e) => updateSubject(e.target.value)}
                          placeholder="What we shipped this week in v2.4"
                          required
                          value={subject}
                        />
                      </div>

                      <div className="grid gap-1.5 px-4 py-3.5">
                        <div className="flex items-center justify-between gap-2">
                          <Label
                            className="text-caption text-muted-foreground"
                            htmlFor="email-body"
                          >
                            Update summary
                          </Label>
                          <span className="text-caption text-muted-foreground">
                            {summary.length} / 4,000
                          </span>
                        </div>
                        <Textarea
                          id="email-body"
                          maxLength={4_000}
                          onChange={(e) => updateSummary(e.target.value)}
                          placeholder="Share concrete improvements, benchmarks, screenshots, and why this release matters for your users…"
                          required
                          rows={7}
                          value={summary}
                        />
                      </div>

                      <div className="grid gap-1.5 px-4 py-3.5">
                        <Label
                          className="flex items-center gap-1.5 text-caption text-muted-foreground"
                          htmlFor="email-cta"
                        >
                          <LinkIcon aria-hidden="true" className="size-3.5" />
                          Changelog or CTA URL (optional)
                        </Label>
                        <Input
                          id="email-cta"
                          onChange={(e) => updateCtaUrl(e.target.value)}
                          placeholder="https://yourproduct.com/changelog"
                          type="url"
                          value={ctaUrl}
                        />
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-3 bg-muted/15 px-4 py-3.5">
                        <span className="text-caption text-muted-foreground">
                          Footer automatically includes a 1-click unsubscribe link.
                        </span>
                        <Button
                          disabled={sending || reach === 0 || !subject.trim() || !summary.trim()}
                          type="submit"
                        >
                          <PublishIcon aria-hidden="true" className="size-4" />
                          {sending
                            ? 'Queuing broadcast…'
                            : reach === 0
                              ? 'Add at least 1 subscriber first'
                              : `Send broadcast to ${reach} subscribers`}
                        </Button>
                      </div>
                    </form>
                  </Group>
                </Section>

                {announcements.length > 0 ? (
                  <Section
                    description="Recently queued and delivered release updates."
                    title="Recent broadcasts"
                  >
                    <Group>
                      <ul className="divide-y divide-[var(--divider,var(--border))]">
                        {announcements.map((item) => (
                          <li
                            className="flex items-center justify-between gap-4 px-4 py-3.5 transition-colors hover:bg-muted/25"
                            key={item.id}
                          >
                            <div className="min-w-0">
                              <p className="truncate text-ui-lg font-medium text-foreground">
                                {item.releaseDocument?.release?.title ?? item.id}
                              </p>
                              {item.scheduledFor ? (
                                <p className="mt-0.5 text-caption text-muted-foreground">
                                  Scheduled for {new Date(item.scheduledFor).toLocaleDateString()}
                                </p>
                              ) : null}
                            </div>
                            <Pill tone={broadcastStatusTone(item.status)}>{item.status}</Pill>
                          </li>
                        ))}
                      </ul>
                    </Group>
                  </Section>
                ) : null}
              </div>

              {/* Right 5 cols: Owned Subscribers */}
              <div className="flex min-w-0 flex-col gap-6 xl:col-span-5">
                <Section
                  description="Add opted-in readers manually or turn on Email Capture on your Public Profile hub."
                  title={`Subscribers (${reach})`}
                >
                  <Group>
                    <form className="grid gap-3 px-4 py-4" onSubmit={addSubscriber}>
                      <div className="grid gap-3 sm:grid-cols-5">
                        <div className="grid gap-1.5 sm:col-span-3">
                          <Label
                            className="text-caption text-muted-foreground"
                            htmlFor="sub-email"
                          >
                            Email
                          </Label>
                          <Input
                            id="sub-email"
                            onChange={(e) => setSubEmail(e.target.value)}
                            placeholder="founder@example.com"
                            required
                            type="email"
                            value={subEmail}
                          />
                        </div>
                        <div className="grid gap-1.5 sm:col-span-2">
                          <Label
                            className="text-caption text-muted-foreground"
                            htmlFor="sub-name"
                          >
                            Name
                          </Label>
                          <Input
                            id="sub-name"
                            onChange={(e) => setSubName(e.target.value)}
                            placeholder="Optional"
                            value={subName}
                          />
                        </div>
                      </div>
                      <div className="flex justify-end">
                        <Button
                          disabled={addingSub || !subEmail.trim()}
                          size="sm"
                          type="submit"
                          variant="outline"
                        >
                          <AddIcon aria-hidden="true" className="size-3.5" />
                          {addingSub ? 'Adding…' : 'Add subscriber'}
                        </Button>
                      </div>
                    </form>

                    {subscribers.length === 0 ? (
                      <div className="px-4 py-8 text-center">
                        <p className="text-ui-lg font-medium text-foreground">No subscribers yet</p>
                        <p className="mt-1 text-ui text-muted-foreground">
                          Enable Email Capture on your public profile or add your first reader
                          above.
                        </p>
                      </div>
                    ) : (
                      <ul className="max-h-[420px] divide-y divide-[var(--divider,var(--border))] overflow-y-auto">
                        {subscribers.map((sub) => {
                          const initial = initialFor(sub.name, sub.email)
                          return (
                            <li
                              className="flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/25"
                              key={sub.id}
                            >
                              <div className="flex min-w-0 items-center gap-3">
                                <span
                                  aria-hidden="true"
                                  className="grid size-7 shrink-0 place-items-center rounded-full border border-border bg-muted text-caption font-medium text-foreground"
                                >
                                  {initial}
                                </span>
                                <div className="min-w-0">
                                  <p className="truncate text-ui-lg font-medium text-foreground">
                                    {sub.email}
                                  </p>
                                  {sub.name ? (
                                    <p className="truncate text-caption text-muted-foreground">
                                      {sub.name}
                                    </p>
                                  ) : null}
                                </div>
                              </div>
                              <span className="shrink-0 text-caption text-muted-foreground">
                                {new Date(sub.createdAt).toLocaleDateString()}
                              </span>
                            </li>
                          )
                        })}
                      </ul>
                    )}
                  </Group>
                </Section>
              </div>
            </div>
          </div>
        )}
      </Page>
    </div>
  )
}
