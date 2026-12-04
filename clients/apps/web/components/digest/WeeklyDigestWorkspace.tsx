'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import Link from 'next/link'
import { toast } from 'sonner'
import type {
  ContentPillar,
  SocialSet,
  WeeklyDigestConfig,
  WeeklyDigestRun,
} from 'screenshot-studio-backend-sdk'
import { WorkspaceNav } from '@/components/plan/WorkspaceNav'
import {
  AddIcon,
  AiModelsIcon,
  CalendarIcon,
  CodeIcon,
  DeleteIcon,
  OutwardIcon,
  PostIcon,
  RocketIcon,
  VerifiedIcon,
  VoiceIcon,
} from '@/components/platform-shell/icons'
import { EmptyState, Group, Page, Pill, type PillTone, Row, Section } from '@/components/platform-ui'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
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
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { TimePicker } from '@/components/ui/time-picker'
import { cn } from '@/lib/utils'

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

const PILLAR_SWATCHES = [
  'bg-emerald-500',
  'bg-sky-500',
  'bg-amber-500',
  'bg-violet-500',
  'bg-rose-500',
  'bg-teal-500',
]

function runStatusTone(status: WeeklyDigestRun['status']): PillTone {
  switch (status) {
    case 'READY_FOR_REVIEW':
      return 'green'
    case 'RUNNING':
      return 'blue'
    case 'SKIPPED':
      return 'yellow'
    case 'FAILED':
      return 'red'
    default:
      return 'gray'
  }
}

function formatRunStatus(status: WeeklyDigestRun['status']): string {
  switch (status) {
    case 'READY_FOR_REVIEW':
      return 'Ready for review'
    case 'RUNNING':
      return 'Generating'
    case 'SKIPPED':
      return 'Paused (unreviewed batch)'
    case 'FAILED':
      return 'Failed'
    default:
      return String(status).replaceAll('_', ' ')
  }
}

function safeShare(value: number): number {
  return Number.isFinite(value) ? Math.max(0, value) : 0
}

type WeeklyDigestWorkspaceProps = {
  canCreateProfile?: boolean
  canEdit: boolean
  sets: SocialSet[]
}

/**
 * 5-Minute Weekly Proof Digest & Content Pillars workspace (Phase 1.2 & 1.3).
 * Uses Shots' Polar/console platform-ui framing: proportional pillar mix bar,
 * clean cadence settings rows, and tactile review-ready draft batches.
 */
export function WeeklyDigestWorkspace({
  canCreateProfile,
  canEdit,
  sets,
}: WeeklyDigestWorkspaceProps) {
  const [availableSets, setAvailableSets] = useState<SocialSet[]>(sets)
  const [selectedSetId, setSelectedSetId] = useState(sets[0]?.id ?? '')
  const currentSetIdRef = useRef(selectedSetId)
  currentSetIdRef.current = selectedSetId

  const [creatingProfile, setCreatingProfile] = useState(false)
  const [pillars, setPillars] = useState<ContentPillar[]>([])
  const [config, setConfig] = useState<WeeklyDigestConfig | null>(null)
  const [runs, setRuns] = useState<WeeklyDigestRun[]>([])
  const [loading, setLoading] = useState(() => Boolean(sets[0]?.id))
  const [loadError, setLoadError] = useState<string | null>(null)
  const [seeding, setSeeding] = useState(false)
  const [addingPillar, setAddingPillar] = useState(false)
  const [runningDigest, setRunningDigest] = useState(false)
  const [savingConfig, setSavingConfig] = useState(false)
  const [addPillarOpen, setAddPillarOpen] = useState(false)

  // New pillar modal state
  const [newName, setNewName] = useState('')
  const [newDesc, setNewDesc] = useState('')
  const [newShare, setNewShare] = useState('25')
  const [newProof, setNewProof] = useState(true)

  const allowCreateProfile = canCreateProfile ?? false

  const createFirstProfile = async () => {
    if (!allowCreateProfile || creatingProfile) return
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
    } catch {
      toast.error('Network error while creating your profile.')
    } finally {
      setCreatingProfile(false)
    }
  }

  const loadSetData = useCallback(async (setId: string, signal?: AbortSignal) => {
    if (!setId) {
      setLoading(false)
      return
    }
    setLoading(true)
    setLoadError(null)
    // Clear previous profile's state immediately so switching profiles never displays or saves stale settings.
    setPillars([])
    setConfig(null)
    setRuns([])
    try {
      const [pillarsRes, cfgRes, runsRes] = await Promise.all([
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/pillars`, { signal }),
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/weekly-digest`, { signal }),
        fetch(`/api/v1/social-sets/${encodeURIComponent(setId)}/weekly-digest/runs`, { signal }),
      ])
      if (signal?.aborted || currentSetIdRef.current !== setId) return
      if (!pillarsRes.ok || !cfgRes.ok || !runsRes.ok) {
        setLoadError('Could not load weekly digest settings for this profile.')
        return
      }
      const [pillarsData, cfgData, runsData] = await Promise.all([
        pillarsRes.json() as Promise<{ items: ContentPillar[] }>,
        cfgRes.json() as Promise<WeeklyDigestConfig>,
        runsRes.json() as Promise<{ items: WeeklyDigestRun[] }>,
      ])
      if (signal?.aborted || currentSetIdRef.current !== setId) return
      setPillars(pillarsData.items ?? [])
      setConfig(cfgData)
      setRuns(runsData.items ?? [])
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') return
      if (currentSetIdRef.current === setId) {
        setLoadError('Could not load weekly digest settings.')
      }
    } finally {
      if (!signal?.aborted && currentSetIdRef.current === setId) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void loadSetData(selectedSetId, controller.signal)
    return () => controller.abort()
  }, [loadSetData, selectedSetId])

  const seedDefaults = async () => {
    const targetSetId = selectedSetId
    if (!targetSetId || seeding) return
    setSeeding(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/pillars/seed`,
        { method: 'POST' }
      )
      if (!res.ok) {
        toast.error('Could not seed default pillars.')
        return
      }
      const data = (await res.json()) as { items: ContentPillar[] }
      if (currentSetIdRef.current === targetSetId) {
        setPillars(data.items ?? [])
      }
      toast.success('Added 4 builder-focused content pillars.')
    } catch {
      toast.error('Network error while loading starter pillars.')
    } finally {
      setSeeding(false)
    }
  }

  const addPillar = async (event: React.FormEvent) => {
    event.preventDefault()
    const targetSetId = selectedSetId
    if (!targetSetId || !newName.trim() || addingPillar) return
    setAddingPillar(true)
    try {
      const parsedShare = Number.parseInt(newShare, 10)
      const targetSharePct = Number.isNaN(parsedShare)
        ? 25
        : Math.max(0, Math.min(100, parsedShare))
      const res = await fetch(`/api/v1/social-sets/${encodeURIComponent(targetSetId)}/pillars`, {
        body: JSON.stringify({
          description: newDesc.trim(),
          name: newName.trim(),
          requiresProof: newProof,
          targetSharePct,
        }),
        headers: { 'Content-Type': 'application/json' },
        method: 'POST',
      })
      if (!res.ok) {
        toast.error('Could not add content pillar.')
        return
      }
      const created = (await res.json()) as ContentPillar
      if (currentSetIdRef.current === targetSetId) {
        setPillars((prev) => [...prev, created])
      }
      setNewName('')
      setNewDesc('')
      setNewShare('25')
      setNewProof(true)
      setAddPillarOpen(false)
      toast.success(`Added pillar "${created.name}".`)
    } catch {
      toast.error('Network error while adding content pillar.')
    } finally {
      setAddingPillar(false)
    }
  }

  const removePillar = async (pillarId: string) => {
    const targetSetId = selectedSetId
    if (!targetSetId) return
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/pillars/${encodeURIComponent(pillarId)}`,
        { method: 'DELETE' }
      )
      if (!res.ok) {
        toast.error('Could not delete content pillar.')
        return
      }
      if (currentSetIdRef.current === targetSetId) {
        setPillars((prev) => prev.filter((p) => p.id !== pillarId))
      }
      toast.success('Pillar removed.')
    } catch {
      toast.error('Network error while deleting content pillar.')
    }
  }

  const saveDigestConfig = async () => {
    const targetSetId = selectedSetId
    if (!targetSetId || !config || savingConfig) return
    setSavingConfig(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/weekly-digest`,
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
      const saved = (await res.json()) as WeeklyDigestConfig
      if (currentSetIdRef.current === targetSetId) {
        setConfig(saved)
      }
      toast.success('Weekly proof digest schedule saved.')
    } catch {
      toast.error('Network error while saving weekly digest schedule.')
    } finally {
      setSavingConfig(false)
    }
  }

  const runDigestNow = async () => {
    const targetSetId = selectedSetId
    if (!targetSetId || runningDigest) return
    setRunningDigest(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/weekly-digest/run-now`,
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
      if (currentSetIdRef.current === targetSetId) {
        setRuns((prev) => [created, ...prev.filter((r) => r.id !== created.id)])
        if (pillars.length === 0) {
          const pillarsRes = await fetch(
            `/api/v1/social-sets/${encodeURIComponent(targetSetId)}/pillars`
          )
          if (pillarsRes.ok && currentSetIdRef.current === targetSetId) {
            const data = (await pillarsRes.json()) as { items: ContentPillar[] }
            setPillars(data.items ?? [])
          }
        }
      }
      if (created.status === 'READY_FOR_REVIEW') {
        toast.success(
          `Prepared ${created.draftIds.length} review-ready drafts from ${created.signalCount} weekly signals.`
        )
      } else if (created.status === 'RUNNING') {
        toast.info('A weekly digest batch is already running for this profile.')
      } else if (created.status === 'SKIPPED') {
        toast.info('Digest paused because the previous batch still has unreviewed drafts.')
      } else {
        toast.error(created.summary || 'Weekly proof digest run failed.')
      }
    } catch {
      toast.error('Network error while generating weekly proof digest.')
    } finally {
      setRunningDigest(false)
    }
  }

  const scope = selectedSetId ? `?set=${encodeURIComponent(selectedSetId)}` : ''
  const totalShare = pillars.reduce((sum, p) => sum + safeShare(p.targetSharePct), 0)
  const latestRun = runs[0] ?? null
  const readyDraftCount = runs.reduce((sum, run) => sum + run.draftIds.length, 0)
  const proofSources: Array<{
    checked: boolean
    icon: typeof RocketIcon
    label: string
    onChange: (value: boolean) => void
  }> = config
    ? [
        {
          checked: config.includeReleases,
          icon: RocketIcon,
          label: 'Shipped releases & changelogs',
          onChange: (value) => setConfig({ ...config, includeReleases: value }),
        },
        {
          checked: config.includeGithubPrs,
          icon: CodeIcon,
          label: 'Connected GitHub PRs & commits',
          onChange: (value) => setConfig({ ...config, includeGithubPrs: value }),
        },
        {
          checked: config.includeVoiceNotes,
          icon: VoiceIcon,
          label: "Your own voice notes (never shares teammates')",
          onChange: (value) => setConfig({ ...config, includeVoiceNotes: value }),
        },
      ]
    : []

  return (
    <div className="flex min-h-full flex-col">
      <WorkspaceNav active="digest" scope={scope} />
      <Page
        actions={
          <>
            {availableSets.length > 0 ? (
              <Select onValueChange={setSelectedSetId} value={selectedSetId}>
                <SelectTrigger aria-label="Select social profile" className="w-48">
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
                disabled={runningDigest || loading || Boolean(loadError)}
                onClick={() => void runDigestNow()}
                type="button"
              >
                <AiModelsIcon aria-hidden="true" className="size-4" />
                {runningDigest ? 'Generating drafts…' : 'Generate weekly batch now'}
              </Button>
            ) : null}
          </>
        }
        description="Turn shipped releases, pull requests, and private voice notes into a calm weekly batch of review-ready drafts. Nothing ever publishes without your approval."
        title="Weekly Proof Digest"
      >
        {availableSets.length === 0 ? (
          <EmptyState
            action={
              allowCreateProfile ? (
                <Button
                  disabled={creatingProfile}
                  onClick={() => void createFirstProfile()}
                  type="button"
                >
                  <AddIcon aria-hidden="true" className="size-4" />
                  {creatingProfile ? 'Creating profile…' : 'Create your first profile'}
                </Button>
              ) : null
            }
            description={
              allowCreateProfile
                ? 'Content pillars and Weekly Proof Digest drafts belong to a profile so each brand or founder voice stays sharp and consistent.'
                : 'No social profile has been set up yet. Ask a workspace admin to create a publishing profile before configuring weekly digests.'
            }
            icon={RocketIcon}
            title={
              allowCreateProfile ? 'Create your first social profile' : 'No social profile yet'
            }
          />
        ) : loading ? (
          <div aria-label="Loading weekly digest" className="grid gap-6" role="status">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {Array.from({ length: 4 }, (_, i) => (
                <Skeleton className="h-[88px] w-full rounded-[14.4px]" key={i} />
              ))}
            </div>
            <div className="grid gap-6 xl:grid-cols-12">
              <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-7" />
              <Skeleton className="h-80 w-full rounded-[14.4px] xl:col-span-5" />
            </div>
          </div>
        ) : loadError ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
              <span>{loadError}</span>
              <Button
                onClick={() => void loadSetData(selectedSetId)}
                size="sm"
                type="button"
                variant="outline"
              >
                Retry
              </Button>
            </AlertDescription>
          </Alert>
        ) : (
          <div className="flex flex-col gap-8">
            {/* Compact 4-stat hairline overview strip */}
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Weekly cadence</span>
                  <Pill tone={config?.enabled ? 'green' : 'gray'}>
                    {config?.enabled ? 'Active' : 'Manual'}
                  </Pill>
                </div>
                <p className="text-heading font-medium text-foreground">
                  {config
                    ? `${DAYS[config.dayOfWeek] ?? 'Sunday'} · ${config.localTime}`
                    : 'Not scheduled'}
                </p>
              </div>

              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Content mix</span>
                  <Pill
                    tone={totalShare === 100 ? 'green' : pillars.length > 0 ? 'yellow' : 'gray'}
                  >
                    {totalShare}% allocated
                  </Pill>
                </div>
                <p className="text-heading font-medium text-foreground">
                  {pillars.length} {pillars.length === 1 ? 'pillar' : 'pillars'}
                </p>
              </div>

              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Drafts assembled</span>
                  <span className="text-caption text-muted-foreground">
                    {config ? `${config.postsPerWeek}/wk target` : ''}
                  </span>
                </div>
                <p className="text-heading font-medium text-foreground">
                  {readyDraftCount} across {runs.length} {runs.length === 1 ? 'batch' : 'batches'}
                </p>
              </div>

              <div className="flex flex-col justify-between gap-2 rounded-[14.4px] border border-border bg-[var(--platform-group,var(--card))] px-4 py-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="platform-eyebrow">Publishing safety</span>
                  <Pill tone="green">Review-only</Pill>
                </div>
                <p className="flex items-center gap-1.5 text-ui text-muted-foreground">
                  <VerifiedIcon
                    aria-hidden="true"
                    className="size-4 shrink-0 text-[var(--success)]"
                  />
                  <span>
                    {latestRun
                      ? `Last batch: W${latestRun.isoWeek}`
                      : 'Pauses if prior batch unreviewed'}
                  </span>
                </p>
              </div>
            </div>

            <div className="grid items-start gap-8 xl:grid-cols-12">
              {/* Left primary column: Content Pillars + Recent Digest Batches */}
              <div className="flex min-w-0 flex-col gap-8 xl:col-span-7">
                <Section
                  actions={
                    canEdit ? (
                      <>
                        {pillars.length === 0 ? (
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
                        <Button
                          onClick={() => setAddPillarOpen(true)}
                          size="sm"
                          type="button"
                          variant="outline"
                        >
                          <AddIcon aria-hidden="true" className="size-3.5" />
                          Add pillar
                        </Button>
                      </>
                    ) : null
                  }
                  description="Balance build-in-public updates, customer proof, tactical playbooks, and contrarian POV so your feed compounds instead of repeating."
                  title="Content pillars"
                >
                  <Group>
                    {pillars.length > 0 ? (
                      <div className="flex flex-col gap-2.5 px-4 py-3.5">
                        <div className="flex items-center justify-between text-caption text-muted-foreground">
                          <span>Target mix allocation</span>
                          <span className="font-medium text-foreground">{totalShare}%</span>
                        </div>
                        <div
                          aria-hidden="true"
                          className="flex h-2 w-full overflow-hidden rounded-full bg-muted"
                        >
                          {totalShare > 0
                            ? pillars.map((pillar, idx) => {
                                const share = safeShare(pillar.targetSharePct)
                                if (share <= 0) return null
                                return (
                                  <div
                                    className={cn(
                                      'h-full transition-[width] duration-300 motion-reduce:transition-none',
                                      PILLAR_SWATCHES[idx % PILLAR_SWATCHES.length]
                                    )}
                                    key={pillar.id}
                                    style={{ width: `${(share / totalShare) * 100}%` }}
                                    title={`${pillar.name}: ${share}%`}
                                  />
                                )
                              })
                            : null}
                        </div>
                      </div>
                    ) : null}

                    {pillars.length === 0 ? (
                      <div className="flex flex-col items-start gap-3 px-4 py-6">
                        <p className="text-ui text-muted-foreground">
                          No content pillars configured yet. Load the 4 builder-focused starter
                          pillars or define your own editorial mix.
                        </p>
                      </div>
                    ) : (
                      pillars.map((pillar, idx) => (
                        <div
                          className="group flex items-start justify-between gap-4 px-4 py-3.5 transition-colors hover:bg-muted/30"
                          key={pillar.id}
                        >
                          <div className="flex min-w-0 items-start gap-3">
                            <span
                              aria-hidden="true"
                              className={cn(
                                'mt-1.5 size-2 shrink-0 rounded-full',
                                PILLAR_SWATCHES[idx % PILLAR_SWATCHES.length]
                              )}
                            />
                            <div className="min-w-0">
                              <div className="flex flex-wrap items-center gap-2">
                                <h3 className="text-ui-lg font-medium text-foreground [overflow-wrap:anywhere]">
                                  {pillar.name}
                                </h3>
                                <Pill tone="gray">{safeShare(pillar.targetSharePct)}% share</Pill>
                                {pillar.requiresProof ? (
                                  <Pill tone="green">Proof required</Pill>
                                ) : null}
                              </div>
                              {pillar.description ? (
                                <p className="mt-1 text-ui leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                                  {pillar.description}
                                </p>
                              ) : null}
                            </div>
                          </div>
                          {canEdit ? (
                            <Button
                              aria-label={`Remove ${pillar.name}`}
                              className="shrink-0 text-muted-foreground opacity-70 transition-opacity hover:text-destructive focus-visible:opacity-100 group-hover:opacity-100"
                              onClick={() => void removePillar(pillar.id)}
                              size="icon"
                              type="button"
                              variant="ghost"
                            >
                              <DeleteIcon aria-hidden="true" className="size-4" />
                            </Button>
                          ) : null}
                        </div>
                      ))
                    )}
                  </Group>
                </Section>

                <Section
                  description="Each batch lands in Draft status so you can sharpen hooks, pair visuals, and pick posting slots in five minutes."
                  title="Recent digest batches"
                >
                  <Group>
                    {runs.length === 0 ? (
                      <div className="flex flex-wrap items-center justify-between gap-4 px-4 py-6">
                        <div className="max-w-md">
                          <p className="text-ui-lg font-medium text-foreground">
                            No weekly batches generated yet
                          </p>
                          <p className="mt-1 text-ui text-muted-foreground">
                            Generate a batch now to turn your workspace signals and content pillars
                            into review-ready drafts.
                          </p>
                        </div>
                        {canEdit ? (
                          <Button
                            disabled={runningDigest}
                            onClick={() => void runDigestNow()}
                            size="sm"
                            type="button"
                            variant="outline"
                          >
                            Generate first batch
                          </Button>
                        ) : null}
                      </div>
                    ) : (
                      runs.map((run) => (
                        <div className="flex flex-col gap-3 px-4 py-4" key={run.id}>
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex flex-wrap items-center gap-2">
                              <CalendarIcon
                                aria-hidden="true"
                                className="size-4 text-muted-foreground"
                              />
                              <span className="text-ui-lg font-medium text-foreground">
                                Week {run.isoWeek}, {run.isoYear}
                              </span>
                              <Pill tone={runStatusTone(run.status)}>
                                {formatRunStatus(run.status)}
                              </Pill>
                            </div>
                            <span className="text-caption text-muted-foreground">
                              {new Date(run.createdAt).toLocaleDateString()}
                            </span>
                          </div>
                          {run.summary ? (
                            <p className="text-ui leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                              {run.summary}
                            </p>
                          ) : null}
                          {run.draftIds.length > 0 ? (
                            <div className="flex flex-wrap gap-2 pt-0.5">
                              {run.draftIds.map((draftId, idx) => (
                                <Button asChild key={draftId} size="sm" variant="outline">
                                  <Link href={`/publish/${encodeURIComponent(draftId)}`}>
                                    <PostIcon aria-hidden="true" className="size-3.5" />
                                    <span>Review Draft #{idx + 1}</span>
                                    <OutwardIcon
                                      aria-hidden="true"
                                      className="size-3 text-muted-foreground"
                                    />
                                  </Link>
                                </Button>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      ))
                    )}
                  </Group>
                </Section>
              </div>

              {/* Right secondary rail: Cadence & Proof Sources */}
              <div className="flex min-w-0 flex-col gap-6 xl:col-span-5">
                <Section
                  description="Choose when Shots compiles your next batch and which real engineering artifacts it draws from."
                  title="5-Minute review cadence"
                >
                  {config ? (
                    <Group>
                      <Row
                        description="Automatically prepare drafts each week. Pauses if last week's batch is still unreviewed."
                        label="Weekly digest schedule"
                        layout="inline"
                      >
                        <Switch
                          aria-label="Enable weekly digest"
                          checked={config.enabled}
                          disabled={!canEdit}
                          onCheckedChange={(enabled) => setConfig({ ...config, enabled })}
                        />
                      </Row>

                      <Row
                        description={`Runs in ${config.timeZone || 'UTC'}.`}
                        label="Delivery window"
                        layout="stacked"
                      >
                        <div className="grid w-full gap-3 sm:grid-cols-3">
                          <div className="grid gap-1.5">
                            <Label
                              className="text-caption text-muted-foreground"
                              htmlFor="digest-day"
                            >
                              Digest day
                            </Label>
                            <Select
                              disabled={!canEdit}
                              onValueChange={(v) => setConfig({ ...config, dayOfWeek: Number(v) })}
                              value={String(config.dayOfWeek)}
                            >
                              <SelectTrigger className="w-full" id="digest-day">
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
                          <div className="grid gap-1.5">
                            <Label
                              className="text-caption text-muted-foreground"
                              htmlFor="digest-time"
                            >
                              Time
                            </Label>
                            <TimePicker
                              disabled={!canEdit}
                              id="digest-time"
                              onChange={(localTime) =>
                                setConfig({ ...config, localTime: localTime || '18:00' })
                              }
                              value={config.localTime}
                            />
                          </div>
                          <div className="grid gap-1.5">
                            <Label
                              className="text-caption text-muted-foreground"
                              htmlFor="digest-count"
                            >
                              Drafts / week
                            </Label>
                            <Input
                              disabled={!canEdit}
                              id="digest-count"
                              max={7}
                              min={1}
                              onChange={(e) => {
                                const parsed = Number.parseInt(e.target.value, 10)
                                if (Number.isNaN(parsed)) return
                                setConfig({
                                  ...config,
                                  postsPerWeek: Math.max(1, Math.min(7, parsed)),
                                })
                              }}
                              type="number"
                              value={config.postsPerWeek}
                            />
                          </div>
                        </div>
                      </Row>

                      {proofSources.map(({ checked, icon: SourceIcon, label, onChange }) => (
                        <Row
                          key={label}
                          label={
                            <span className="flex items-center gap-2">
                              <SourceIcon
                                aria-hidden="true"
                                className="size-4 shrink-0 text-muted-foreground"
                              />
                              <span>{label}</span>
                            </span>
                          }
                          layout="inline"
                        >
                          <Checkbox
                            aria-label={label}
                            checked={checked}
                            disabled={!canEdit}
                            onCheckedChange={(v) => onChange(v === true)}
                          />
                        </Row>
                      ))}

                      {canEdit ? (
                        <div className="flex items-center justify-between gap-3 px-4 py-3">
                          <span className="text-caption text-muted-foreground">
                            Changes apply to the next digest run.
                          </span>
                          <Button
                            disabled={savingConfig}
                            onClick={() => void saveDigestConfig()}
                            size="sm"
                            type="button"
                          >
                            {savingConfig ? 'Saving…' : 'Save weekly schedule'}
                          </Button>
                        </div>
                      ) : null}
                    </Group>
                  ) : null}
                </Section>
              </div>
            </div>
          </div>
        )}
      </Page>

      <Dialog onOpenChange={setAddPillarOpen} open={addPillarOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>Add content pillar</DialogTitle>
            <DialogDescription>
              Define a recurring theme and target percentage for your weekly proof digest.
            </DialogDescription>
          </DialogHeader>
          <form className="grid gap-4" onSubmit={addPillar}>
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="grid gap-1.5 sm:col-span-2">
                <Label htmlFor="pillar-name">Pillar name</Label>
                <Input
                  id="pillar-name"
                  maxLength={80}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="e.g. Architecture Teardowns"
                  required
                  value={newName}
                />
              </div>
              <div className="grid gap-1.5">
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
            <div className="grid gap-1.5">
              <Label htmlFor="pillar-desc">What belongs here</Label>
              <Textarea
                id="pillar-desc"
                maxLength={300}
                onChange={(e) => setNewDesc(e.target.value)}
                placeholder="Concrete engineering tradeoffs, diffs, and benchmarks from this week."
                rows={3}
                value={newDesc}
              />
            </div>
            <Label className="flex cursor-pointer items-center gap-2.5 text-ui text-muted-foreground">
              <Checkbox
                checked={newProof}
                onCheckedChange={(checked) => setNewProof(checked === true)}
              />
              Require real product proof (screenshot, diff, or metric)
            </Label>
            <DialogFooter>
              <Button onClick={() => setAddPillarOpen(false)} type="button" variant="outline">
                Cancel
              </Button>
              <Button disabled={addingPillar || !newName.trim()} type="submit">
                {addingPillar ? 'Adding…' : 'Add pillar'}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  )
}
