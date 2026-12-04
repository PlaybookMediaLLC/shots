'use client'

import { useCallback, useEffect, useState } from 'react'
import { useRouter } from 'next/navigation'
import { toast } from 'sonner'
import type {
  AttributionSummary,
  EvergreenWinner,
  GrowthBrief,
  ShortLink,
} from 'screenshot-studio-backend-sdk'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

type Props = {
  canManage: boolean
  socialSetId: string
  socialSetName: string
}

/**
 * Combined Phase 2.4 + 3.2 + 3.3 panel rendered in Analyze:
 * - Inspectable Weekly Growth Brief (RFC 040) with 1-click "Apply to Voice Memory"
 * - Zero-Config Social Attribution (tracked short links + clicks + embeddable signup widget)
 * - Evergreen Winner Recycling (1-click "Remix & Re-Queue")
 */
export function GrowthBriefAndAttributionPanel({
  canManage,
  socialSetId,
  socialSetName,
}: Props) {
  const router = useRouter()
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
    const attrRes = await fetch('/api/v1/attribution/summary?days=30', { signal })
    if (signal?.aborted) return
    if (attrRes.ok) {
      setAttribution((await attrRes.json()) as AttributionSummary)
    }
  }, [])

  const loadAll = useCallback(
    async (signal?: AbortSignal) => {
      if (!socialSetId) return
      try {
        const [briefsRes, attrRes, winnersRes] = await Promise.all([
          fetch(`/api/v1/social-sets/${encodeURIComponent(socialSetId)}/growth-briefs?limit=4`, {
            signal,
          }),
          fetch('/api/v1/attribution/summary?days=30', { signal }),
          fetch(
            `/api/v1/social-sets/${encodeURIComponent(socialSetId)}/evergreen-winners?minAgeDays=30&limit=6`,
            { signal }
          ),
        ])
        if (signal?.aborted) return
        if (briefsRes.ok) {
          const data = (await briefsRes.json()) as { items: GrowthBrief[] }
          setBriefs(data.items ?? [])
        }
        if (attrRes.ok) {
          setAttribution((await attrRes.json()) as AttributionSummary)
        }
        if (winnersRes.ok) {
          const data = (await winnersRes.json()) as { items: EvergreenWinner[] }
          setWinners(data.items ?? [])
        }
      } catch (error) {
        if (error instanceof DOMException && error.name === 'AbortError') return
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
    setGeneratingBrief(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(socialSetId)}/growth-briefs/generate`,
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
      setBriefs((prev) => [created, ...prev])
      toast.success('Weekly growth brief generated.')
    } finally {
      setGeneratingBrief(false)
    }
  }

  const applyInsight = async (briefId: string, insightId: string) => {
    setApplyingId(insightId)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(socialSetId)}/growth-briefs/${encodeURIComponent(briefId)}/insights/${encodeURIComponent(insightId)}/apply`,
        { method: 'POST' }
      )
      if (!res.ok) {
        toast.error('Could not apply insight to Voice Memory.')
        return
      }
      const updated = (await res.json()) as GrowthBrief
      setBriefs((prev) => prev.map((b) => (b.id === updated.id ? updated : b)))
      toast.success('Rule added to Writing Assistant Voice Memory.')
    } finally {
      setApplyingId(null)
    }
  }

  const createShortLink = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!canManage || !destUrl.trim()) return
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
      await loadAttribution()
      toast.success('Tracked short link created with UTM parameters.')
    } finally {
      setCreatingLink(false)
    }
  }

  const remixWinner = async (winner: EvergreenWinner) => {
    if (!canManage) return
    setRemixingId(winner.id)
    try {
      const text = `${winner.caption}\n\n(Remixed from top-performing ${winner.platform} post)`
      const res = await fetch('/api/v1/content-drafts', {
        body: JSON.stringify({
          body: [{ children: [{ text }], type: 'p' }],
          plainText: text,
          socialSetId,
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
    } finally {
      setRemixingId(null)
    }
  }

  const origin = typeof window === 'undefined' ? '' : window.location.origin
  const activeBrief = briefs[0] ?? null
  const widgetSnippet = attribution
    ? `<form onsubmit="event.preventDefault();fetch('${origin}/api/public/attribution/${attribution.organizationId}',{method:'POST',credentials:'omit',headers:{'Content-Type':'application/json'},body:JSON.stringify({source:this.source.value})})">\n  <label>Where did you hear about us?</label>\n  <select name="source"><option value="x">X</option><option value="linkedin">LinkedIn</option><option value="hn">Hacker News</option><option value="bluesky">Bluesky</option><option value="newsletter">Newsletter</option></select>\n  <button type="submit">Submit</button>\n</form>`
    : ''

  return (
    <div className="grid gap-6 border-t border-border pt-6">
      <div className="grid gap-6 lg:grid-cols-2">
        {/* Inspectable Weekly Growth Brief (RFC 040) */}
        <section className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 className="text-base font-semibold text-foreground">
                Weekly Growth Brief ({socialSetName})
              </h2>
              <p className="text-xs text-muted-foreground">
                Evidence-backed format, hook, and link insights. Apply any rule directly to your
                Writing Assistant Voice Memory.
              </p>
            </div>
            {canManage ? (
              <Button
                disabled={generatingBrief}
                onClick={() => void generateBrief()}
                size="sm"
                type="button"
              >
                {generatingBrief ? 'Analyzing…' : 'Generate Growth Brief'}
              </Button>
            ) : null}
          </div>

          {!activeBrief ? (
            <p className="rounded-lg border border-dashed border-border p-4 text-xs text-muted-foreground">
              No growth brief generated yet. Click &ldquo;Generate Growth Brief&rdquo; to synthesize
              your past 30 days of posts, clicks, and signups.
            </p>
          ) : (
            <div className="grid gap-3">
              <div className="grid grid-cols-3 gap-2 text-center text-xs">
                <div className="rounded-lg border border-border bg-background/60 p-2.5">
                  <p className="text-muted-foreground">Posts analyzed</p>
                  <p className="text-base font-semibold text-foreground">
                    {activeBrief.postsAnalyzed}
                  </p>
                </div>
                <div className="rounded-lg border border-border bg-background/60 p-2.5">
                  <p className="text-muted-foreground">Top format</p>
                  <p className="text-base font-semibold capitalize text-foreground">
                    {activeBrief.topFormat || '—'}
                  </p>
                </div>
                <div className="rounded-lg border border-border bg-background/60 p-2.5">
                  <p className="text-muted-foreground">Clicks / Signups</p>
                  <p className="text-base font-semibold text-foreground">
                    {activeBrief.totalClicks} / {activeBrief.attributedSignups}
                  </p>
                </div>
              </div>
              <ul className="grid gap-2.5">
                {activeBrief.insights.map((insight) => (
                  <li
                    className="grid gap-1.5 rounded-lg border border-border bg-background/60 p-3 text-xs"
                    key={insight.id}
                  >
                    <p className="font-semibold text-foreground">{insight.title}</p>
                    <p className="text-muted-foreground">{insight.evidence}</p>
                    {insight.suggestedRule ? (
                      <div className="mt-1 flex flex-wrap items-center justify-between gap-2 rounded-md bg-muted/50 px-2.5 py-2">
                        <span className="text-foreground/90">
                          Rule: &ldquo;{insight.suggestedRule}&rdquo;
                        </span>
                        {canManage ? (
                          <Button
                            disabled={insight.applied || applyingId === insight.id}
                            onClick={() => void applyInsight(activeBrief.id, insight.id)}
                            size="sm"
                            type="button"
                            variant={insight.applied ? 'ghost' : 'outline'}
                          >
                            {insight.applied
                              ? 'Applied to Voice Memory'
                              : applyingId === insight.id
                                ? 'Applying…'
                                : 'Apply to Voice Memory'}
                          </Button>
                        ) : null}
                      </div>
                    ) : null}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </section>

        {/* Zero-Config Social Attribution (Phase 3.2) */}
        <section className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
          <div>
            <h2 className="text-base font-semibold text-foreground">
              Social Attribution &amp; Tracked Short Links
            </h2>
            <p className="text-xs text-muted-foreground">
              Connect social posts directly to clicks and signups via auto-UTM `/r/` short links and
              an embeddable &ldquo;Where did you hear about us?&rdquo; snippet.
            </p>
          </div>

          {attribution ? (
            <div className="grid grid-cols-3 gap-2 text-center text-xs">
              <div className="rounded-lg border border-border bg-background/60 p-2.5">
                <p className="text-muted-foreground">Tracked links</p>
                <p className="text-base font-semibold text-foreground">
                  {attribution.totalShortLinks}
                </p>
              </div>
              <div className="rounded-lg border border-border bg-background/60 p-2.5">
                <p className="text-muted-foreground">Link clicks</p>
                <p className="text-base font-semibold text-foreground">
                  {attribution.totalClicks}
                </p>
              </div>
              <div className="rounded-lg border border-border bg-background/60 p-2.5">
                <p className="text-muted-foreground">Attributed signups</p>
                <p className="text-base font-semibold text-foreground">
                  {attribution.attributedSignups}
                </p>
              </div>
            </div>
          ) : null}

          {canManage ? (
            <form className="grid gap-2.5" onSubmit={createShortLink}>
              <div className="grid gap-1">
                <Label htmlFor="short-link-url">Destination URL</Label>
                <Input
                  id="short-link-url"
                  onChange={(e) => setDestUrl(e.target.value)}
                  placeholder="https://yourproduct.com/launch"
                  required
                  type="url"
                  value={destUrl}
                />
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                <div className="grid gap-1">
                  <Label>Source channel</Label>
                  <Select onValueChange={setPlatform} value={platform}>
                    <SelectTrigger className="bg-background">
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
                <div className="grid gap-1">
                  <Label htmlFor="short-link-campaign">Campaign tag (optional)</Label>
                  <Input
                    id="short-link-campaign"
                    maxLength={80}
                    onChange={(e) => setCampaign(e.target.value)}
                    placeholder="v2-launch"
                    value={campaign}
                  />
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  disabled={creatingLink || !destUrl.trim()}
                  size="sm"
                  type="submit"
                  variant="outline"
                >
                  {creatingLink ? 'Creating…' : 'Create tracked /r/ link'}
                </Button>
                {latestLink ? (
                  <Button
                    onClick={async () => {
                      await navigator.clipboard.writeText(`${origin}/r/${latestLink.code}`)
                      toast.success('Short link copied.')
                    }}
                    size="sm"
                    type="button"
                    variant="ghost"
                  >
                    Copy {origin}/r/{latestLink.code}
                  </Button>
                ) : null}
              </div>
            </form>
          ) : null}

          {attribution && attribution.topLinks.length > 0 ? (
            <ul className="grid gap-1.5 text-xs">
              {attribution.topLinks.slice(0, 5).map((link) => (
                <li
                  className="flex items-center justify-between gap-2 rounded-lg border border-border px-3 py-1.5"
                  key={link.id}
                >
                  <span className="truncate text-foreground">
                    /r/{link.code} → {link.destinationUrl}
                  </span>
                  <span className="shrink-0 font-medium text-muted-foreground">
                    {link.clickCount} clicks
                  </span>
                </li>
              ))}
            </ul>
          ) : null}

          {widgetSnippet ? (
            <div className="grid gap-1.5 border-t border-border pt-3 text-xs">
              <div className="flex items-center justify-between">
                <span className="font-medium text-foreground">
                  Embeddable &ldquo;Where did you hear about us?&rdquo; snippet
                </span>
                <Button
                  onClick={async () => {
                    await navigator.clipboard.writeText(widgetSnippet)
                    toast.success('Attribution widget snippet copied.')
                  }}
                  size="sm"
                  type="button"
                  variant="ghost"
                >
                  Copy HTML
                </Button>
              </div>
              <pre className="overflow-x-auto rounded-lg bg-muted/60 p-2.5 text-[11px] text-muted-foreground">
                {widgetSnippet}
              </pre>
            </div>
          ) : null}
        </section>
      </div>

      {/* Evergreen Winner Recycling (Phase 2.4) */}
      <section className="grid gap-3 rounded-xl border border-border bg-card p-5">
        <div>
          <h2 className="text-base font-semibold text-foreground">Evergreen Winner Recycling</h2>
          <p className="text-xs text-muted-foreground">
            Your top-performing posts from 30+ days ago. Remix any winner into a fresh draft with a
            new hook or updated visual in one click.
          </p>
        </div>
        {winners.length === 0 ? (
          <p className="text-xs text-muted-foreground">
            No posts older than 30 days with recorded engagement yet. Once your published posts
            mature, top winners appear here automatically.
          </p>
        ) : (
          <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
            {winners.map((winner) => (
              <article
                className="flex flex-col justify-between gap-3 rounded-lg border border-border bg-background/60 p-3 text-xs"
                key={winner.id}
              >
                <div className="grid gap-1.5">
                  <div className="flex items-center justify-between text-muted-foreground">
                    <span className="font-medium uppercase text-foreground">{winner.platform}</span>
                    <span>Score {Math.round(winner.score)}</span>
                  </div>
                  <p className="line-clamp-4 whitespace-pre-wrap text-foreground/90">
                    {winner.caption}
                  </p>
                </div>
                <div className="flex items-center justify-between gap-2 pt-1">
                  <span className="text-muted-foreground">
                    {new Date(winner.publishedAt).toLocaleDateString()}
                  </span>
                  {canManage ? (
                    <Button
                      disabled={remixingId === winner.id}
                      onClick={() => void remixWinner(winner)}
                      size="sm"
                      type="button"
                      variant="outline"
                    >
                      {remixingId === winner.id ? 'Creating…' : 'Remix & Re-Queue'}
                    </Button>
                  ) : null}
                </div>
              </article>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}
