'use client'

import { useCallback, useEffect, useState } from 'react'
import Link from 'next/link'
import { toast } from 'sonner'
import type {
  ContentPillar,
  SocialSet,
  WeeklyDigestConfig,
  WeeklyDigestRun,
} from 'screenshot-studio-backend-sdk'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { TimePicker } from '@/components/ui/time-picker'

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

type WeeklyDigestWorkspaceProps = {
  canEdit: boolean
  sets: SocialSet[]
}

/**
 * 5-Minute Weekly Proof Digest & Content Pillars workspace (Phase 1.2 & 1.3).
 * Lets founders define balanced content pillars and generate 3-5 proof-grounded
 * review-ready drafts from real weekly releases, voice notes, and visuals.
 */
export function WeeklyDigestWorkspace({ canEdit, sets }: WeeklyDigestWorkspaceProps) {
  const [availableSets, setAvailableSets] = useState<SocialSet[]>(sets)
  const [selectedSetId, setSelectedSetId] = useState(sets[0]?.id ?? '')
  const [creatingProfile, setCreatingProfile] = useState(false)
  const [pillars, setPillars] = useState<ContentPillar[]>([])
  const [config, setConfig] = useState<WeeklyDigestConfig | null>(null)
  const [runs, setRuns] = useState<WeeklyDigestRun[]>([])
  const [loading, setLoading] = useState(false)
  const [seeding, setSeeding] = useState(false)
  const [runningDigest, setRunningDigest] = useState(false)
  const [savingConfig, setSavingConfig] = useState(false)

  // New pillar form
  const [newName, setNewName] = useState('')
  const [newDesc, setNewDesc] = useState('')
  const [newShare, setNewShare] = useState('25')
  const [newProof, setNewProof] = useState(true)

  const createFirstProfile = async () => {
    if (creatingProfile) return
    setCreatingProfile(true)
    try {
      const res = await fetch('/api/v1/social-sets', {
        body: JSON.stringify({ name: 'Primary Brand' }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        const body = (await res.json().catch(() => null)) as { message?: string } | null
        toast.error(body?.message ?? 'Could not create profile.')
        return
      }
      const created = (await res.json()) as SocialSet
      setAvailableSets((prev) => [...prev, created])
      setSelectedSetId(created.id)
      toast.success('Created your Primary Brand profile.')
    } finally {
      setCreatingProfile(false)
    }
  }

  const loadSetData = useCallback(async (setId: string, signal?: AbortSignal) => {
    if (!setId) return
    setLoading(true)
    try {
      const [pillarsRes, cfgRes, runsRes] = await Promise.all([
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/pillars`, { signal }),
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/weekly-digest`, { signal }),
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/weekly-digest/runs`, { signal }),
      ])
      if (signal?.aborted) return
      if (pillarsRes.ok) {
        const data = (await pillarsRes.json()) as { items: ContentPillar[] }
        setPillars(data.items ?? [])
      }
      if (cfgRes.ok) {
        setConfig((await cfgRes.json()) as WeeklyDigestConfig)
      }
      if (runsRes.ok) {
        const data = (await runsRes.json()) as { items: WeeklyDigestRun[] }
        setRuns(data.items ?? [])
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
      toast.error('Could not load weekly digest settings.')
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void loadSetData(selectedSetId, controller.signal)
    return () => controller.abort()
  }, [loadSetData, selectedSetId])

  const seedDefaults = async () => {
    if (!selectedSetId || seeding) return
    setSeeding(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/pillars/seed`,
        { method: 'POST' }
      )
      if (!res.ok) {
        toast.error('Could not seed default pillars.')
        return
      }
      const data = (await res.json()) as { items: ContentPillar[] }
      setPillars(data.items)
      toast.success('Added 4 builder-focused content pillars.')
    } finally {
      setSeeding(false)
    }
  }

  const addPillar = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!selectedSetId || !newName.trim()) return
    const res = await fetch(`/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/pillars`, {
      body: JSON.stringify({
        description: newDesc.trim(),
        name: newName.trim(),
        requiresProof: newProof,
        targetSharePct: Math.max(0, Math.min(100, Number.parseInt(newShare, 10) || 25)),
      }),
      headers: { 'Content-Type': 'application/json' },
      method: 'POST',
    })
    if (!res.ok) {
      toast.error('Could not add content pillar.')
      return
    }
    const created = (await res.json()) as ContentPillar
    setPillars((prev) => [...prev, created])
    setNewName('')
    setNewDesc('')
    toast.success(`Added pillar "${created.name}".`)
  }

  const removePillar = async (pillarId: string) => {
    if (!selectedSetId) return
    const res = await fetch(
      `/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/pillars/${encodeURIComponent(pillarId)}`,
      { method: 'DELETE' }
    )
    if (!res.ok) {
      toast.error('Could not delete content pillar.')
      return
    }
    setPillars((prev) => prev.filter((p) => p.id !== pillarId))
    toast.success('Pillar removed.')
  }

  const saveDigestConfig = async () => {
    if (!selectedSetId || !config) return
    setSavingConfig(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/weekly-digest`,
        {
          body: JSON.stringify({
            dayOfWeek: config.dayOfWeek,
            enabled: config.enabled,
            includeGithubPrs: config.includeGithubPrs,
            includeReleases: config.includeReleases,
            includeVoiceNotes: config.includeVoiceNotes,
            localTime: config.localTime,
            postsPerWeek: config.postsPerWeek,
            timeZone: config.timeZone,
          }),
          headers: { 'Content-Type': 'application/json' },
          method: 'PUT',
        }
      )
      if (!res.ok) {
        toast.error('Could not save weekly digest schedule.')
        return
      }
      setConfig((await res.json()) as WeeklyDigestConfig)
      toast.success('Weekly proof digest schedule saved.')
    } finally {
      setSavingConfig(false)
    }
  }

  const runDigestNow = async () => {
    if (!selectedSetId) return
    setRunningDigest(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/weekly-digest/run-now`,
        {
          body: JSON.stringify({ force: true }),
          headers: { 'Content-Type': 'application/json' },
          method: 'POST',
        }
      )
      if (!res.ok) {
        toast.error('Could not generate weekly proof digest.')
        return
      }
      const created = (await res.json()) as WeeklyDigestRun
      setRuns((prev) => [created, ...prev.filter((r) => r.id !== created.id)])
      if (pillars.length === 0) {
        const pillarsRes = await fetch(
          `/api/v1/social-sets/${encodeURIComponent(selectedSetId)}/pillars`
        )
        if (pillarsRes.ok) {
          const data = (await pillarsRes.json()) as { items: ContentPillar[] }
          setPillars(data.items ?? [])
        }
      }
      toast.success(
        `Prepared ${created.draftIds.length} review-ready drafts from ${created.signalCount} weekly signals.`
      )
    } finally {
      setRunningDigest(false)
    }
  }

  const scope = selectedSetId ? `?set=${encodeURIComponent(selectedSetId)}` : ''

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 px-6 py-6">
      <WorkspaceNav active="digest" scope={scope} />
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">
            Weekly Proof Digest &amp; Content Pillars
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Turn shipped releases, voice takeaways, and visuals into 3–5 review-ready drafts once a
            week. Drafts always wait for your approval — nothing publishes automatically.
          </p>
        </div>
        <div className="flex items-center gap-3">
          {availableSets.length > 0 ? (
            <Select onValueChange={setSelectedSetId} value={selectedSetId}>
              <SelectTrigger aria-label="Select social profile" className="w-52 bg-card">
                <SelectValue placeholder="Choose profile" />
              </SelectTrigger>
              <SelectContent>
                {availableSets.map((s) => (
                  <SelectItem key={s.id} value={s.id}>
                    {s.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}
          {canEdit && selectedSetId ? (
            <Button
              disabled={runningDigest || loading}
              onClick={() => void runDigestNow()}
              type="button"
            >
              {runningDigest ? 'Generating drafts…' : 'Generate weekly batch now'}
            </Button>
          ) : null}
        </div>
      </header>

      {availableSets.length === 0 ? (
        <section className="grid justify-items-start gap-3 rounded-xl border border-dashed border-border bg-card p-6">
          <h2 className="text-base font-semibold text-foreground">Create your first social profile</h2>
          <p className="max-w-xl text-sm text-muted-foreground">
            Content pillars and Weekly Proof Digest drafts belong to a profile so each brand or
            founder voice stays consistent.
          </p>
          {canEdit ? (
            <Button disabled={creatingProfile} onClick={() => void createFirstProfile()} type="button">
              {creatingProfile ? 'Creating profile…' : 'Create your first profile'}
            </Button>
          ) : null}
        </section>
      ) : loading ? (
        <p className="text-sm text-muted-foreground">Loading weekly digest settings…</p>
      ) : (
        <div className="grid gap-6 lg:grid-cols-2">
          <section className="grid gap-4 rounded-xl border border-border bg-card p-5">
            <div className="flex items-center justify-between gap-3">
              <div>
                <h2 className="text-base font-semibold text-foreground">Content Pillars</h2>
                <p className="text-xs text-muted-foreground">
                  Balance build-in-public updates, tactical playbooks, and customer proof so your
                  feed never turns repetitive.
                </p>
              </div>
              {canEdit && pillars.length === 0 ? (
                <Button
                  disabled={seeding}
                  onClick={() => void seedDefaults()}
                  size="sm"
                  type="button"
                  variant="outline"
                >
                  {seeding ? 'Loading…' : 'Load 4 starter pillars'}
                </Button>
              ) : null}
            </div>

            {pillars.length === 0 ? (
              <p className="rounded-lg border border-dashed border-border p-4 text-sm text-muted-foreground">
                No content pillars configured yet. Load the 4 starter pillars or add your own below.
              </p>
            ) : (
              <ul className="grid gap-2.5">
                {pillars.map((pillar) => (
                  <li
                    className="flex items-start justify-between gap-3 rounded-lg border border-border bg-background/60 p-3"
                    key={pillar.id}
                  >
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium text-foreground">{pillar.name}</span>
                        <span className="rounded-full bg-muted px-2 py-0.5 text-xs text-muted-foreground">
                          {pillar.targetSharePct}% share
                        </span>
                        {pillar.requiresProof ? (
                          <span className="rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs text-emerald-700 dark:text-emerald-300">
                            Proof required
                          </span>
                        ) : null}
                      </div>
                      {pillar.description ? (
                        <p className="mt-1 text-xs text-muted-foreground">{pillar.description}</p>
                      ) : null}
                    </div>
                    {canEdit ? (
                      <Button
                        onClick={() => void removePillar(pillar.id)}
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
            )}

            {canEdit ? (
              <form className="grid gap-3 border-t border-border pt-4" onSubmit={addPillar}>
                <p className="text-xs font-medium text-muted-foreground">Add a pillar</p>
                <div className="grid gap-3 sm:grid-cols-3">
                  <div className="grid gap-1 sm:col-span-2">
                    <Label htmlFor="pillar-name">Pillar name</Label>
                    <Input
                      id="pillar-name"
                      maxLength={80}
                      onChange={(e) => setNewName(e.target.value)}
                      placeholder="e.g. Architecture Teardowns"
                      value={newName}
                    />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="pillar-share">Target %</Label>
                    <Input
                      id="pillar-share"
                      max={100}
                      min={0}
                      onChange={(e) => setNewShare(e.target.value)}
                      type="number"
                      value={newShare}
                    />
                  </div>
                </div>
                <div className="grid gap-1">
                  <Label htmlFor="pillar-desc">What belongs here</Label>
                  <Textarea
                    id="pillar-desc"
                    maxLength={300}
                    onChange={(e) => setNewDesc(e.target.value)}
                    placeholder="Concrete engineering tradeoffs, diffs, and benchmarks from this week."
                    rows={2}
                    value={newDesc}
                  />
                </div>
                <div className="flex items-center justify-between">
                  <Label className="flex items-center gap-2 text-xs text-muted-foreground">
                    <Checkbox
                      checked={newProof}
                      onCheckedChange={(checked) => setNewProof(checked === true)}
                    />
                    Require real product proof (screenshot, diff, or metric)
                  </Label>
                  <Button disabled={!newName.trim()} size="sm" type="submit" variant="outline">
                    Add pillar
                  </Button>
                </div>
              </form>
            ) : null}
          </section>

          <section className="grid content-start gap-4 rounded-xl border border-border bg-card p-5">
            <div>
              <h2 className="text-base font-semibold text-foreground">
                5-Minute Weekly Review Cadence
              </h2>
              <p className="text-xs text-muted-foreground">
                Automatically assemble next week&apos;s drafts on your chosen day. Pauses
                automatically if last week&apos;s batch is still unreviewed so drafts never pile up.
              </p>
            </div>

            {config ? (
              <div className="grid gap-4">
                <div className="flex items-center justify-between rounded-lg border border-border px-3 py-2.5">
                  <div>
                    <p className="text-sm font-medium text-foreground">Enable weekly digest</p>
                    <p className="text-xs text-muted-foreground">
                      Drafts stay in Draft status until you approve and queue them.
                    </p>
                  </div>
                  <Switch
                    aria-label="Enable weekly digest"
                    checked={config.enabled}
                    disabled={!canEdit}
                    onCheckedChange={(enabled) => setConfig({ ...config, enabled })}
                  />
                </div>

                <div className="grid gap-3 sm:grid-cols-3">
                  <div className="grid gap-1">
                    <Label>Digest day</Label>
                    <Select
                      disabled={!canEdit}
                      onValueChange={(v) => setConfig({ ...config, dayOfWeek: Number(v) })}
                      value={String(config.dayOfWeek)}
                    >
                      <SelectTrigger className="bg-background">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {DAYS.map((day, idx) => (
                          <SelectItem key={day} value={String(idx)}>
                            {day}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="digest-time">Time</Label>
                    <TimePicker
                      disabled={!canEdit}
                      id="digest-time"
                      onChange={(localTime) =>
                        setConfig({ ...config, localTime: localTime || '18:00' })
                      }
                      value={config.localTime}
                    />
                  </div>
                  <div className="grid gap-1">
                    <Label htmlFor="digest-count">Drafts / week</Label>
                    <Input
                      disabled={!canEdit}
                      id="digest-count"
                      max={7}
                      min={1}
                      onChange={(e) =>
                        setConfig({
                          ...config,
                          postsPerWeek: Math.max(1, Math.min(7, Number(e.target.value) || 5)),
                        })
                      }
                      type="number"
                      value={config.postsPerWeek}
                    />
                  </div>
                </div>

                <div className="grid gap-2 text-sm">
                  <p className="text-xs font-medium text-muted-foreground">Proof sources</p>
                  <Label className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={config.includeReleases}
                      disabled={!canEdit}
                      onCheckedChange={(v) => setConfig({ ...config, includeReleases: v === true })}
                    />
                    Shipped Releases &amp; Changelogs
                  </Label>
                  <Label className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={config.includeGithubPrs}
                      disabled={!canEdit}
                      onCheckedChange={(v) =>
                        setConfig({ ...config, includeGithubPrs: v === true })
                      }
                    />
                    Connected GitHub PRs &amp; Commits
                  </Label>
                  <Label className="flex items-center gap-2 text-xs">
                    <Checkbox
                      checked={config.includeVoiceNotes}
                      disabled={!canEdit}
                      onCheckedChange={(v) =>
                        setConfig({ ...config, includeVoiceNotes: v === true })
                      }
                    />
                    Your own unredacted Voice Notes (never shares other members&apos; notes)
                  </Label>
                </div>

                {canEdit ? (
                  <div>
                    <Button
                      disabled={savingConfig}
                      onClick={() => void saveDigestConfig()}
                      type="button"
                      variant="outline"
                    >
                      {savingConfig ? 'Saving…' : 'Save weekly schedule'}
                    </Button>
                  </div>
                ) : null}
              </div>
            ) : null}

            <div className="grid gap-2 border-t border-border pt-4">
              <h3 className="text-sm font-semibold text-foreground">Recent Digest Batches</h3>
              {runs.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  No weekly batches yet. Click &ldquo;Generate weekly batch now&rdquo; above to
                  create your first review-ready batch.
                </p>
              ) : (
                <ul className="grid gap-2">
                  {runs.map((run) => (
                    <li
                      className="grid gap-2 rounded-lg border border-border bg-background/60 p-3 text-xs"
                      key={run.id}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-medium text-foreground">
                          Week {run.isoWeek}, {run.isoYear} · {run.status.replaceAll('_', ' ')}
                        </span>
                        <span className="text-muted-foreground">
                          {new Date(run.createdAt).toLocaleDateString()}
                        </span>
                      </div>
                      <p className="text-muted-foreground">{run.summary}</p>
                      {run.draftIds.length > 0 ? (
                        <div className="flex flex-wrap gap-2">
                          {run.draftIds.map((draftId, idx) => (
                            <Button asChild key={draftId} size="sm" variant="outline">
                              <Link href={`/publish/${encodeURIComponent(draftId)}`}>
                                Review Draft #{idx + 1}
                              </Link>
                            </Button>
                          ))}
                        </div>
                      ) : null}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </section>
        </div>
      )}
    </div>
  )
}
