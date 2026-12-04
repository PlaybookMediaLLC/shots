'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { useRouter } from 'next/navigation'
import { toast } from 'sonner'
import type {
  AttributionSummary,
  EvergreenWinner,
  GrowthBrief,
  ShortLink,
} from 'screenshot-studio-backend-sdk'
import {
  AiModelsIcon,
  CheckIcon,
  CodeIcon,
  CopyIcon,
  LinkIcon,
  RefreshIcon,
  VoiceIcon,
} from '@/components/platform-shell/icons'
import { Group, Pill, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { platformLabel } from '@/lib/content-drafts/serialize'

type Props = {
  canManage: boolean
  socialSetId: string
  socialSetName: string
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

/**
 * Combined Phase 2.4 + 3.2 + 3.3 growth intelligence panel rendered in Analyze:
 * - Inspectable Weekly Growth Brief (RFC 040) with 1-click "Apply to Voice Memory"
 * - Zero-Config Social Attribution (tracked /r/ short links + clicks + embeddable signup widget)
 * - Evergreen Winner Recycling (1-click "Remix & Re-Queue")
 */
export function GrowthBriefAndAttributionPanel({
  canManage,
  socialSetId,
  socialSetName,
}: Props) {
  const router = useRouter()
  const currentSetIdRef = useRef(socialSetId)
  currentSetIdRef.current = socialSetId

  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [briefs, setBriefs] = useState<GrowthBrief[]>([])
  const [attribution, setAttribution] = useState<AttributionSummary | null>(null)
  const [winners, setWinners] = useState<EvergreenWinner[]>([])
  const [generatingBrief, setGeneratingBrief] = useState(false)
  const [applyingId, setApplyingId] = useState<string | null>(null)
  const [remixingId, setRemixingId] = useState<string | null>(null)

  // Tracked short link creator
  const [destUrl, setDestUrl] = useState('')
  const [platform, setPlatform] = useState('x')
  const [campaign, setCampaign] = useState('')
  const [creatingLink, setCreatingLink] = useState(false)
  const [latestLink, setLatestLink] = useState<ShortLink | null>(null)

  const loadAttribution = useCallback(async (signal?: AbortSignal) => {
    try {
      const attrRes = await fetch('/api/v1/attribution/summary?days=30', { signal })
      if (signal?.aborted) return
      if (attrRes.ok) {
        setAttribution((await attrRes.json()) as AttributionSummary)
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
    }
  }, [])

  const loadAll = useCallback(
    async (signal?: AbortSignal) => {
      if (!socialSetId) {
        setLoading(false)
        return
      }
      const targetSetId = socialSetId
      setLoading(true)
      setLoadError(null)
      // Reset per-brand state immediately when switching social sets.
      setBriefs([])
      setWinners([])
      setLatestLink(null)
      try {
        const [briefsRes, attrRes, winnersRes] = await Promise.all([
          fetch(`/api/v1/social-sets/${encodeURIComponent(targetSetId)}/growth-briefs?limit=4`, {
            signal,
          }),
          fetch('/api/v1/attribution/summary?days=30', { signal }),
          fetch(
            `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/evergreen-winners?minAgeDays=30&limit=6`,
            { signal }
          ),
        ])
        if (signal?.aborted || currentSetIdRef.current !== targetSetId) return
        if (!briefsRes.ok || !attrRes.ok || !winnersRes.ok) {
          setLoadError('Could not load growth brief and attribution data.')
          return
        }
        const [briefsData, attrData, winnersData] = await Promise.all([
          briefsRes.json() as Promise<{ items: GrowthBrief[] }>,
          attrRes.json() as Promise<AttributionSummary>,
          winnersRes.json() as Promise<{ items: EvergreenWinner[] }>,
        ])
        if (signal?.aborted || currentSetIdRef.current !== targetSetId) return
        setBriefs(briefsData.items ?? [])
        setAttribution(attrData)
        setWinners(winnersData.items ?? [])
      } catch (error) {
        if (error instanceof DOMException && error.name === 'AbortError') return
        if (currentSetIdRef.current === targetSetId) {
          setLoadError('Could not load growth brief and attribution data.')
        }
      } finally {
        if (!signal?.aborted && currentSetIdRef.current === targetSetId) setLoading(false)
      }
    },
    [socialSetId]
  )

  useEffect(() => {
    const controller = new AbortController()
    void loadAll(controller.signal)
    return () => controller.abort()
  }, [loadAll])

  const generateBrief = async () => {
    const targetSetId = socialSetId
    if (!targetSetId || generatingBrief) return
    setGeneratingBrief(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/growth-briefs/generate`,
        {
          body: JSON.stringify({ days: 30 }),
          headers: { 'Content-Type': 'application/json' },
          method: 'POST',
        }
      )
      if (!res.ok) {
        toast.error('Could not generate weekly growth brief.')
        return
      }
      const created = (await res.json()) as GrowthBrief
      if (currentSetIdRef.current === targetSetId) {
        setBriefs((prev) => [created, ...prev])
      }
      toast.success('Weekly growth brief generated.')
    } catch {
      toast.error('Network error while generating growth brief.')
    } finally {
      setGeneratingBrief(false)
    }
  }

  const applyInsight = async (briefId: string, insightId: string) => {
    const targetSetId = socialSetId
    if (!canManage || !targetSetId || applyingId !== null) return
    setApplyingId(insightId)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/growth-briefs/${encodeURIComponent(briefId)}/insights/${encodeURIComponent(insightId)}/apply`,
        { method: 'POST' }
      )
      if (!res.ok) {
        toast.error('Could not apply insight to Voice Memory.')
        return
      }
      const updated = (await res.json()) as GrowthBrief
      if (currentSetIdRef.current === targetSetId) {
        setBriefs((prev) => prev.map((b) => (b.id === updated.id ? updated : b)))
      }
      toast.success('Rule added to Writing Assistant Voice Memory.')
    } catch {
      toast.error('Network error while saving Voice Memory rule.')
    } finally {
      setApplyingId(null)
    }
  }

  const createShortLink = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!canManage || creatingLink || !destUrl.trim()) return
    setCreatingLink(true)
    try {
      const res = await fetch('/api/v1/short-links', {
        body: JSON.stringify({
          destinationUrl: destUrl.trim(),
          platform,
          utmCampaign: campaign.trim() || null,
          utmMedium: 'social',
          utmSource: platform,
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Enter a valid http(s) URL to create a tracked link.')
        return
      }
      const link = (await res.json()) as ShortLink
      setLatestLink(link)
      setDestUrl('')
      setCampaign('')
      toast.success('Tracked short link created with UTM parameters.')
      void loadAttribution()
    } catch {
      toast.error('Network error while creating tracked short link.')
    } finally {
      setCreatingLink(false)
    }
  }

  const remixWinner = async (winner: EvergreenWinner) => {
    const targetSetId = socialSetId
    if (!canManage || !targetSetId || remixingId !== null) return
    setRemixingId(winner.id)
    try {
      const text = `${winner.caption}\n\n(Remixed from top-performing ${platformLabel(winner.platform)} post)`
      const res = await fetch('/api/v1/content-drafts', {
        body: JSON.stringify({
          body: [{ children: [{ text }], type: 'p' }],
          plainText: text,
          socialSetId: targetSetId,
          title: `Remix: ${winner.caption.slice(0, 50)}`,
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Could not create remix draft.')
        return
      }
      const created = (await res.json()) as { id: string }
      toast.success('Created remix draft — opening in Write Composer.')
      router.push(`/publish/${encodeURIComponent(created.id)}`)
    } catch {
      toast.error('Network error while creating remix draft.')
    } finally {
      setRemixingId(null)
    }
  }

  const origin = typeof window === 'undefined' ? '' : window.location.origin
  const activeBrief = briefs[0] ?? null
  const widgetSnippet = attribution
    ? `<form onsubmit="event.preventDefault();fetch('${origin}/api/public/attribution/${attribution.organizationId}',{method:'POST',credentials:'omit',headers:{'Content-Type':'application/json'},body:JSON.stringify({source:this.source.value})})">\n  <label>Where did you hear about us?</label>\n  <select name="source"><option value="x">X</option><option value="linkedin">LinkedIn</option><option value="hn">Hacker News</option><option value="bluesky">Bluesky</option><option value="newsletter">Newsletter</option></select>\n  <button type="submit">Submit</button>\n</form>`
    : ''

  if (loading) {
    return (
      <div aria-label="Loading growth insights" className="grid gap-8" role="status">
        <div className="grid gap-8 xl:grid-cols-12">
          <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-6" />
          <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-6" />
        </div>
        <Skeleton className="h-32 w-full rounded-[14.4px]" />
      </div>
    )
  }

  if (loadError) {
    return (
      <Alert variant="destructive">
        <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
          <span>{loadError}</span>
          <Button onClick={() => void loadAll()} size="sm" type="button" variant="outline">
            Retry
          </Button>
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <div className="flex flex-col gap-8">
      <div className="grid items-start gap-8 xl:grid-cols-12">
        {/* Left 6 cols: Inspectable Weekly Growth Brief (RFC 040) */}
        <div className="min-w-0 xl:col-span-6">
          <Section
            actions={
              canManage ? (
                <Button
                  disabled={generatingBrief}
                  onClick={() => void generateBrief()}
                  size="sm"
                  type="button"
                >
                  <AiModelsIcon aria-hidden="true" className="size-3.5" />
                  {generatingBrief ? 'Analyzing…' : 'Generate Growth Brief'}
                </Button>
              ) : null
            }
            description={`Evidence-backed format, hook, and link insights for ${socialSetName}. Apply any recommendation directly to your Writing Assistant Voice Memory.`}
            title="Weekly Growth Brief"
          >
            <Group>
              {!activeBrief ? (
                <div className="flex flex-col items-start gap-2 px-4 py-7">
                  <p className="text-ui-lg font-medium text-foreground">
                    No growth brief generated yet
                  </p>
                  <p className="max-w-md text-ui leading-relaxed text-muted-foreground">
                    {canManage
                      ? 'Click "Generate Growth Brief" to synthesize your past 30 days of posts, clicks, and attributed signups into inspectable writing rules.'
                      : 'Once a workspace manager generates a Weekly Growth Brief, evidence-backed writing insights appear here.'}
                  </p>
                </div>
              ) : (
                <>
                  <div className="grid grid-cols-3 divide-x divide-[var(--divider,var(--border))]">
                    <div className="min-w-0 px-4 py-3.5">
                      <p className="platform-eyebrow">Posts analyzed</p>
                      <p className="mt-1 text-heading font-medium text-foreground">
                        {activeBrief.postsAnalyzed}
                      </p>
                    </div>
                    <div className="min-w-0 px-4 py-3.5">
                      <p className="platform-eyebrow">Top format</p>
                      <p className="mt-1 truncate text-heading font-medium capitalize text-foreground">
                        {activeBrief.topFormat || '—'}
                      </p>
                    </div>
                    <div className="min-w-0 px-4 py-3.5">
                      <p className="platform-eyebrow">Clicks / Signups</p>
                      <p className="mt-1 text-heading font-medium text-foreground">
                        {activeBrief.totalClicks} / {activeBrief.attributedSignups}
                      </p>
                    </div>
                  </div>

                  {activeBrief.insights.map((insight) => (
                    <div className="flex flex-col gap-2.5 px-4 py-4" key={insight.id}>
                      <div className="min-w-0">
                        <h3 className="text-ui-lg font-medium text-foreground [overflow-wrap:anywhere]">
                          {insight.title}
                        </h3>
                        <p className="mt-1 text-ui leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                          {insight.evidence}
                        </p>
                      </div>
                      {insight.suggestedRule ? (
                        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-muted/25 px-3.5 py-2.5">
                          <div className="flex min-w-0 flex-1 items-start gap-2 text-ui text-foreground/90">
                            <VoiceIcon
                              aria-hidden="true"
                              className="mt-0.5 size-4 shrink-0 text-muted-foreground"
                            />
                            <span className="min-w-0 [overflow-wrap:anywhere]">
                              &ldquo;{insight.suggestedRule}&rdquo;
                            </span>
                          </div>
                          {insight.applied ? (
                            <Pill tone="green">Applied to Voice Memory</Pill>
                          ) : canManage ? (
                            <Button
                              disabled={applyingId !== null}
                              onClick={() => void applyInsight(activeBrief.id, insight.id)}
                              size="sm"
                              type="button"
                              variant="outline"
                            >
                              <CheckIcon aria-hidden="true" className="size-3.5" />
                              {applyingId === insight.id
                                ? 'Applying…'
                                : 'Apply to Voice Memory'}
                            </Button>
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  ))}
                </>
              )}
            </Group>
          </Section>
        </div>

        {/* Right 6 cols: Zero-Config Social Attribution & Tracked Short Links */}
        <div className="min-w-0 xl:col-span-6">
          <Section
            description="Connect social posts directly to clicks and signups via auto-UTM /r/ short links and a CORS-safe embeddable attribution widget."
            title="Social attribution & tracked /r/ links"
          >
            <Group>
              <div className="grid grid-cols-3 divide-x divide-[var(--divider,var(--border))]">
                <div className="min-w-0 px-4 py-3.5">
                  <p className="platform-eyebrow">Tracked links</p>
                  <p className="mt-1 text-heading font-medium text-foreground">
                    {attribution ? attribution.totalShortLinks : '—'}
                  </p>
                </div>
                <div className="min-w-0 px-4 py-3.5">
                  <p className="platform-eyebrow">Link clicks</p>
                  <p className="mt-1 text-heading font-medium text-foreground">
                    {attribution ? attribution.totalClicks : '—'}
                  </p>
                </div>
                <div className="min-w-0 px-4 py-3.5">
                  <p className="platform-eyebrow">Attributed signups</p>
                  <p className="mt-1 text-heading font-medium text-foreground">
                    {attribution ? attribution.attributedSignups : '—'}
                  </p>
                </div>
              </div>

              {canManage ? (
                <form className="flex flex-col gap-3.5 px-4 py-4" onSubmit={createShortLink}>
                  <div className="grid gap-1.5">
                    <Label
                      className="text-caption text-muted-foreground"
                      htmlFor="short-link-url"
                    >
                      Destination URL
                    </Label>
                    <Input
                      id="short-link-url"
                      onChange={(e) => setDestUrl(e.target.value)}
                      placeholder="https://yourproduct.com/launch"
                      required
                      type="url"
                      value={destUrl}
                    />
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1.5">
                      <Label
                        className="text-caption text-muted-foreground"
                        htmlFor="short-link-platform"
                      >
                        Source channel
                      </Label>
                      <Select onValueChange={setPlatform} value={platform}>
                        <SelectTrigger className="w-full" id="short-link-platform">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="x">X</SelectItem>
                          <SelectItem value="linkedin">LinkedIn</SelectItem>
                          <SelectItem value="bluesky">Bluesky</SelectItem>
                          <SelectItem value="threads">Threads</SelectItem>
                          <SelectItem value="mastodon">Mastodon</SelectItem>
                          <SelectItem value="devto">Dev.to</SelectItem>
                          <SelectItem value="hashnode">Hashnode</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className="grid gap-1.5">
                      <Label
                        className="text-caption text-muted-foreground"
                        htmlFor="short-link-campaign"
                      >
                        Campaign tag (optional)
                      </Label>
                      <Input
                        id="short-link-campaign"
                        maxLength={80}
                        onChange={(e) => setCampaign(e.target.value)}
                        placeholder="v2-launch"
                        value={campaign}
                      />
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 pt-0.5">
                    <Button
                      disabled={creatingLink || !destUrl.trim()}
                      size="sm"
                      type="submit"
                      variant="outline"
                    >
                      <LinkIcon aria-hidden="true" className="size-3.5" />
                      {creatingLink ? 'Creating…' : 'Create tracked /r/ link'}
                    </Button>
                    {latestLink ? (
                      <Button
                        className="max-w-full font-mono"
                        onClick={() =>
                          void copyText(`${origin}/r/${latestLink.code}`, 'Short link copied.')
                        }
                        size="sm"
                        type="button"
                        variant="ghost"
                      >
                        <CopyIcon aria-hidden="true" className="size-3.5 shrink-0" />
                        <span className="truncate">
                          Copy {origin}/r/{latestLink.code}
                        </span>
                      </Button>
                    ) : null}
                  </div>
                </form>
              ) : null}

              {attribution && attribution.topLinks.length > 0 ? (
                <ul className="divide-y divide-[var(--divider,var(--border))]">
                  {attribution.topLinks.slice(0, 5).map((link) => (
                    <li
                      className="flex items-center justify-between gap-3 px-4 py-3 text-ui transition-colors hover:bg-muted/25"
                      key={link.id}
                    >
                      <div className="flex min-w-0 items-center gap-2.5">
                        <span className="shrink-0 rounded-md border border-border bg-muted/50 px-2 py-0.5 font-mono text-caption text-foreground">
                          /r/{link.code}
                        </span>
                        <span className="truncate text-caption text-muted-foreground">
                          {link.destinationUrl}
                        </span>
                      </div>
                      <Pill tone="gray">
                        {link.clickCount} {link.clickCount === 1 ? 'click' : 'clicks'}
                      </Pill>
                    </li>
                  ))}
                </ul>
              ) : null}

              {widgetSnippet ? (
                <div className="px-4 py-3.5">
                  <Disclosure>
                    <div className="flex items-center justify-between gap-2">
                      <DisclosureTrigger className="w-auto min-w-0 flex-1 text-ui font-medium text-foreground">
                        <span className="inline-flex items-center gap-2">
                          <CodeIcon
                            aria-hidden="true"
                            className="size-4 shrink-0 text-muted-foreground"
                          />
                          <span className="truncate">
                            Embeddable &ldquo;Where did you hear about us?&rdquo; snippet
                          </span>
                        </span>
                      </DisclosureTrigger>
                      <Button
                        className="shrink-0"
                        onClick={() =>
                          void copyText(widgetSnippet, 'Attribution widget snippet copied.')
                        }
                        size="sm"
                        type="button"
                        variant="ghost"
                      >
                        <CopyIcon aria-hidden="true" className="size-3.5" />
                        Copy HTML
                      </Button>
                    </div>
                    <DisclosureContent className="pt-3">
                      <pre className="max-w-full overflow-x-auto rounded-lg border border-border bg-muted/40 p-3 font-mono text-[11px] leading-relaxed text-muted-foreground">
                        {widgetSnippet}
                      </pre>
                    </DisclosureContent>
                  </Disclosure>
                </div>
              ) : null}
            </Group>
          </Section>
        </div>
      </div>

      {/* Evergreen Winner Recycling (Phase 2.4) */}
      <Section
        description="Your highest-performing posts from 30+ days ago. Remix any proven angle into a fresh draft with an updated hook or visual in one click."
        title="Evergreen winner recycling"
      >
        <Group>
          {winners.length === 0 ? (
            <div className="flex items-center justify-between gap-4 px-4 py-5">
              <p className="text-ui text-muted-foreground">
                No posts older than 30 days with recorded engagement yet. Once your published posts
                mature, top winners appear here automatically.
              </p>
              <Pill tone="gray">30+ days</Pill>
            </div>
          ) : (
            <div className="grid gap-px bg-[var(--divider,var(--border))] md:grid-cols-2 lg:grid-cols-3">
              {winners.map((winner) => (
                <article
                  className="flex min-w-0 flex-col justify-between gap-4 bg-[var(--platform-group,var(--card))] p-4 transition-colors hover:bg-muted/20"
                  key={winner.id}
                >
                  <div className="flex min-w-0 flex-col gap-2">
                    <div className="flex items-center justify-between gap-2">
                      <Pill tone="blue">{platformLabel(winner.platform)}</Pill>
                      <Pill tone="green">Score {Math.round(winner.score)}</Pill>
                    </div>
                    <p className="line-clamp-4 whitespace-pre-wrap text-ui leading-relaxed text-foreground/90 [overflow-wrap:anywhere]">
                      {winner.caption}
                    </p>
                  </div>
                  <div className="flex items-center justify-between gap-2 border-t border-[var(--divider,var(--border))] pt-3">
                    <span className="text-caption text-muted-foreground">
                      {new Date(winner.publishedAt).toLocaleDateString()}
                    </span>
                    {canManage ? (
                      <Button
                        disabled={remixingId !== null}
                        onClick={() => void remixWinner(winner)}
                        size="sm"
                        type="button"
                        variant="outline"
                      >
                        <RefreshIcon aria-hidden="true" className="size-3.5" />
                        {remixingId === winner.id ? 'Creating…' : 'Remix & Re-Queue'}
                      </Button>
                    ) : null}
                  </div>
                </article>
              ))}
            </div>
          )}
        </Group>
      </Section>
    </div>
  )
}
