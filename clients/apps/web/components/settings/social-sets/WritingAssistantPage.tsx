'use client'

import { useQuery, useQueryClient } from '@tanstack/react-query'
import Link from 'next/link'
import { useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { z } from 'zod'
import { Group, Pill, Row } from '@/components/platform-ui'
import { useTRPCClient } from '@/lib/trpc/react'
import { SettingsSaveBar } from '@/components/settings/SettingsSaveBar'
import { useUnsavedSettings } from '@/components/settings/useUnsavedSettings'
import { WritingInheritance } from '@/components/settings/WritingInheritance'
import { SaveStatus, useSaveState } from '@/components/settings/controls'
import { ConfirmDialog } from '@/components/settings/ConfirmDialog'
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
import { Textarea } from '@/components/ui/textarea'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import {
  deleteWritingSampleContract,
  listWritingSamplesContract,
  socialSetSchema,
  type styleGuideSchema,
  writingSampleSchema,
} from '@/lib/api/contracts/social-sets'
import { settingsErrorMessage } from '@/lib/settings/client'
import { socialSetKey, useSocialSetScope } from './scope'
import { type SocialSetRecord, useStoreSocialSet } from './api'

type StyleGuide = z.input<typeof styleGuideSchema>

const STATUS: Record<
  SocialSetRecord['writingAssistant']['status'],
  { label: string; text: string; tone: 'gray' | 'green' | 'purple' | 'yellow' }
> = {
  attention: {
    label: 'Needs attention',
    text: 'This optional profile override is set up, but Workspace AI is paused. An owner or admin can turn AI back on in Models & usage settings.',
    tone: 'yellow',
  },
  configured: {
    label: 'Ready',
    text: "AI help in this profile's drafts applies this optional override on top of your canonical workspace brand voice.",
    tone: 'green',
  },
  disabled: {
    label: 'Turned off',
    text: 'AI help uses only your canonical workspace brand voice until you turn this profile override back on.',
    tone: 'gray',
  },
  in_progress: {
    label: 'Being set up',
    text: 'You have started an optional style guide or samples for this profile. Create the override to apply them in drafts.',
    tone: 'purple',
  },
  not_configured: {
    label: 'Inheriting brand voice',
    text: 'Optional per-profile override. Leave blank to inherit workspace brand voice, or add samples and tone overrides for this profile.',
    tone: 'gray',
  },
}

/** The drafts of a set as the import menu needs them. */
const draftChoicesSchema = z.object({
  items: z.array(z.object({ id: z.string(), plainText: z.string(), title: z.string() })),
})

const lines = (value: string[]) => value.join('\n')
const list = (value: string) =>
  value
    .split('\n')
    .map((item) => item.trim())
    .filter(Boolean)

type StyleGuideListKey = 'endings' | 'memoryRules' | 'openings' | 'prohibitedPhrases' | 'terminology'

function rawListsFrom(source: StyleGuide): Record<StyleGuideListKey, string> {
  return {
    endings: lines(source.endings),
    memoryRules: lines(source.memoryRules ?? []),
    openings: lines(source.openings),
    prohibitedPhrases: lines(source.prohibitedPhrases),
    terminology: lines(source.terminology),
  }
}

function canonicalStyleGuide(source: StyleGuide): StyleGuide {
  return {
    ...source,
    memoryRules: source.memoryRules ?? [],
  }
}

function Lifecycle({ canWrite, set }: { canWrite: boolean; set: SocialSetRecord }) {
  const scope = useSocialSetScope()
  const store = useStoreSocialSet()
  const assistant = set.writingAssistant
  const status = STATUS[assistant.status]
  const act = async (action: 'create' | 'disable' | 'enable') => {
    try {
      await store(
        await scope.request(
          `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-assistant`,
          socialSetSchema,
          {
            body: { action, baseVersion: set.version },
            method: 'PUT',
          }
        )
      )
      toast.success(action === 'disable' ? 'The assistant is off.' : 'The assistant is ready.')
    } catch (error) {
      toast.error(settingsErrorMessage(error))
    }
  }
  const ready = assistant.sampleCount > 0 || assistant.status === 'in_progress'
  return (
    <Row
      description={
        <>
          {status.text}{' '}
          {assistant.status === 'attention' ? (
            <Link className="underline" href="/settings/ai-models">
              Open AI settings
            </Link>
          ) : (
            <Link className="underline" href="/settings/brand-kit">
              Edit workspace brand voice
            </Link>
          )}
        </>
      }
      label={
        <span className="flex flex-wrap items-center gap-2">
          Writing Assistant <Pill tone="gray">Optional override</Pill>{' '}
          <Pill tone={status.tone}>{status.label}</Pill>
        </span>
      }
    >
      <div className="grid gap-2">
        <p className="text-xs text-muted-foreground">
          Open or create a draft in this profile, then use AI help in the composer.
        </p>
        <div className="flex flex-wrap gap-2">
          {assistant.status === 'not_configured' || assistant.status === 'in_progress' ? (
            <Button
              disabled={!canWrite || !ready}
              onClick={() => void act('create')}
              title={ready ? undefined : 'Add a writing sample or a style guide first.'}
              type="button"
            >
              Create assistant
            </Button>
          ) : null}
          {assistant.status === 'configured' || assistant.status === 'attention' ? (
            <Button
              disabled={!canWrite}
              onClick={() => void act('disable')}
              type="button"
              variant="outline"
            >
              Turn off
            </Button>
          ) : null}
          {assistant.status === 'disabled' ? (
            <Button
              disabled={!canWrite}
              onClick={() => void act('enable')}
              type="button"
              variant="outline"
            >
              Turn on
            </Button>
          ) : null}
          <Button asChild variant="outline">
            <Link href={`/publish?set=${encodeURIComponent(set.id)}`}>
              Create a draft to use Writing Assistant
            </Link>
          </Button>
        </div>
      </div>
    </Row>
  )
}

function StyleGuideForm({ canWrite, set }: { canWrite: boolean; set: SocialSetRecord }) {
  const scope = useSocialSetScope()
  const store = useStoreSocialSet()
  const [state, run] = useSaveState()
  const client = useTRPCClient()
  const defaults = useQuery({
    enabled: scope.ready,
    queryKey: [...socialSetKey(scope, set.id), 'writing-defaults'],
    queryFn: async ({ signal }) => {
      scope.assertCurrent()
      const result = await client.brandProfile.defaults.query(
        { userId: scope.userId, workspaceId: scope.workspaceId },
        { signal }
      )
      scope.assertCurrent()
      return result
    },
  })
  const [guide, setGuide] = useState<StyleGuide>(set.writingAssistant.styleGuide)
  const [rawLists, setRawLists] = useState<Record<StyleGuideListKey, string>>(() =>
    rawListsFrom(set.writingAssistant.styleGuide)
  )
  const previousGuide = useRef(JSON.stringify(canonicalStyleGuide(set.writingAssistant.styleGuide)))
  const normalizedGuide: StyleGuide = {
    ...guide,
    endings: list(rawLists.endings),
    memoryRules: list(rawLists.memoryRules),
    openings: list(rawLists.openings),
    prohibitedPhrases: list(rawLists.prohibitedPhrases),
    terminology: list(rawLists.terminology),
  }
  const normalizedGuideRef = useRef(normalizedGuide)
  useEffect(() => {
    normalizedGuideRef.current = normalizedGuide
  })
  useEffect(() => {
    const previous = previousGuide.current
    previousGuide.current = JSON.stringify(canonicalStyleGuide(set.writingAssistant.styleGuide))
    if (JSON.stringify(canonicalStyleGuide(normalizedGuideRef.current)) === previous) {
      setGuide(set.writingAssistant.styleGuide)
      setRawLists(rawListsFrom(set.writingAssistant.styleGuide))
    }
  }, [set.writingAssistant.styleGuide])
  const dirty =
    JSON.stringify(canonicalStyleGuide(normalizedGuide)) !==
    JSON.stringify(canonicalStyleGuide(set.writingAssistant.styleGuide))
  useUnsavedSettings(dirty)
  const inherited = (key: 'audience' | 'tone' | 'formatting') =>
    key === 'formatting'
      ? 'No extra formatting rules'
      : defaults.isPending
        ? 'Loading…'
        : defaults.isError
          ? 'Could not load workspace default'
          : defaults.data?.[key] || 'Not set'
  const reset = (key: keyof StyleGuide, value: unknown) => (
    <Button
      type="button"
      size="sm"
      variant="ghost"
      disabled={!canWrite || state === 'saving'}
      onClick={() => {
        setGuide({ ...guide, [key]: value })
        if (key in rawLists) {
          setRawLists((current) => ({ ...current, [key as StyleGuideListKey]: '' }))
        }
      }}
    >
      Reset to workspace default
    </Button>
  )
  const field = (key: 'audience' | 'formatting' | 'tone', label: string, placeholder: string) => (
    <div className="grid gap-1 text-sm">
      <Label htmlFor={`style-${set.id}-${key}`} className="font-medium text-foreground">
        {label}
      </Label>
      <Input
        id={`style-${set.id}-${key}`}
        disabled={!canWrite || state === 'saving'}
        onChange={(event) => setGuide({ ...guide, [key]: event.target.value })}
        placeholder={placeholder}
        value={guide[key]}
      />
      <span className="text-xs text-muted-foreground">
        Workspace default: {inherited(key)}. {guide[key] ? 'Override entered' : 'Inherited'}.
      </span>
      {reset(key, '')}
    </div>
  )
  const area = (
    key: 'endings' | 'openings' | 'prohibitedPhrases' | 'terminology',
    label: string,
    hint: string
  ) => (
    <div className="grid gap-1 text-sm">
      <Label htmlFor={`style-${set.id}-${key}`} className="font-medium text-foreground">
        {label}
      </Label>
      <span className="text-xs text-muted-foreground">{hint}</span>
      <Textarea
        id={`style-${set.id}-${key}`}
        disabled={!canWrite || state === 'saving'}
        onChange={(event) =>
          setRawLists((current) => ({ ...current, [key]: event.target.value }))
        }
        rows={3}
        value={rawLists[key]}
      />
      <span className="text-xs text-muted-foreground">
        Workspace default:{' '}
        {key === 'prohibitedPhrases'
          ? defaults.isPending
            ? 'Loading…'
            : defaults.isError
              ? 'Could not load workspace rules'
              : defaults.data?.prohibitedPhrases.join(', ') || 'No terms set'
          : 'No additional instructions'}
        . {key === 'prohibitedPhrases' ? 'Workspace rules always remain in effect.' : ''}
      </span>
      {reset(key, [])}
    </div>
  )
  return (
    <Row
      description="Refines the workspace brand voice for this profile. The brand voice's prohibited terms always apply; phrases you add here are avoided as well."
      label={
        <span className="flex items-center gap-2">
          Style guide <SaveStatus state={state} />
        </span>
      }
      layout="stacked"
    >
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault()
          void run(async () => {
            try {
              const next = await scope.request(
                `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-assistant`,
                socialSetSchema,
                {
                  body: { baseVersion: set.version, styleGuide: normalizedGuide },
                  method: 'PUT',
                }
              )
              setGuide(next.writingAssistant.styleGuide)
              setRawLists(rawListsFrom(next.writingAssistant.styleGuide))
              await store(next)
              return { ok: true }
            } catch (error) {
              return { error: settingsErrorMessage(error), ok: false }
            }
          })
        }}
      >
        <div className="grid gap-4 md:grid-cols-2">
          {field('tone', 'Tone', 'Warm, direct, a little dry')}
          {field('audience', 'Audience', 'Founders of small SaaS teams')}
        </div>
        {field('formatting', 'Formatting', 'Short lines, no hashtags, one emoji at most')}
        <div className="grid gap-4 md:grid-cols-2">
          {area(
            'terminology',
            'Preferred terms',
            'One per line, such as "workspace" rather than "account".'
          )}
          {area('prohibitedPhrases', 'Phrases to avoid', 'One per line.')}
          {area('openings', 'Example openings', 'One per line.')}
          {area('endings', 'Example endings', 'One per line.')}
        </div>
        <div className="grid gap-1 text-sm">
          <Label htmlFor={`style-${set.id}-memory-rules`}>
            Saved voice memory rules
          </Label>
          <Textarea
            disabled={!canWrite}
            id={`style-${set.id}-memory-rules`}
            onChange={(event) =>
              setRawLists((current) => ({ ...current, memoryRules: event.target.value }))
            }
            placeholder="One reusable rule per line (e.g. Never use exclamation marks; keep hooks under 12 words)."
            rows={3}
            value={rawLists.memoryRules}
          />
          <span className="text-xs text-muted-foreground">
            Applied automatically on every AI rewrite, 4-angle hook, and weekly digest batch.
          </span>
        </div>
        <fieldset className="grid gap-2" disabled={!canWrite || state === 'saving'}>
          <legend className="text-ui-lg font-medium text-foreground">
            Platform guidance (all channels)
          </legend>
          {(
            [
              'x',
              'linkedin',
              'threads',
              'bluesky',
              'mastodon',
              'instagram',
              'tiktok',
              'youtube',
              'facebook',
              'pinterest',
              'gmb',
              'devto',
              'hashnode',
            ] as const
          ).map((platform) => (
            <div className="grid gap-1 text-sm" key={platform}>
              <Label
                htmlFor={`style-${set.id}-${platform}`}
                className="text-xs text-muted-foreground"
              >
                {platform}
              </Label>
              <Input
                id={`style-${set.id}-${platform}`}
                disabled={!canWrite}
                onChange={(event) =>
                  setGuide({
                    ...guide,
                    platformGuidance: {
                      ...guide.platformGuidance,
                      [platform]: event.target.value,
                    },
                  })
                }
                value={guide.platformGuidance[platform] ?? ''}
              />
              <span className="text-xs text-muted-foreground">
                Workspace default: no platform-specific instructions.
              </span>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() =>
                  setGuide({
                    ...guide,
                    platformGuidance: { ...guide.platformGuidance, [platform]: '' },
                  })
                }
              >
                Reset to workspace default
              </Button>
            </div>
          ))}
        </fieldset>
        <SettingsSaveBar
          dirty={dirty}
          busy={state === 'saving'}
          disabled={!canWrite}
          label="Save style guide"
          onDiscard={() => setGuide(set.writingAssistant.styleGuide)}
        />
      </form>
    </Row>
  )
}

function WritingSamples({ canWrite, set }: { canWrite: boolean; set: SocialSetRecord }) {
  const scope = useSocialSetScope()
  const queryClient = useQueryClient()
  const store = useStoreSocialSet()
  const key = [...socialSetKey(scope, set.id), 'samples'] as const
  const samples = useQuery({
    enabled: scope.ready,
    queryFn: ({ signal }) =>
      scope.request(
        `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-samples`,
        listWritingSamplesContract.output,
        { signal }
      ),
    queryKey: key,
  })
  const drafts = useQuery({
    enabled: scope.ready,
    queryFn: ({ signal }) =>
      scope.request(
        `/api/v1/content-drafts?socialSetId=${encodeURIComponent(set.id)}&limit=50`,
        draftChoicesSchema,
        { signal }
      ),
    queryKey: [...socialSetKey(scope, set.id), 'drafts'],
  })
  const [text, setText] = useState('')
  const prefilledSampleRef = useRef(false)
  useEffect(() => {
    if (prefilledSampleRef.current || !canWrite) return
    const params = new URLSearchParams(window.location.search)
    const incoming = params.get('sample')?.trim()
    if (!incoming) return
    prefilledSampleRef.current = true
    setText(incoming.slice(0, 5000))
    params.delete('sample')
    const nextUrl = new URL(window.location.href)
    nextUrl.search = params.toString()
    window.history.replaceState(null, '', nextUrl)
  }, [canWrite])
  const refresh = async () => {
    await queryClient.invalidateQueries({ queryKey: key })
    await store(
      await scope.request(`/api/v1/social-sets/${encodeURIComponent(set.id)}`, socialSetSchema)
    )
  }
  const add = async (body: { draftId: string } | { text: string }) => {
    try {
      await scope.request(
        `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-samples`,
        writingSampleSchema,
        { body, method: 'POST' }
      )
      await refresh()
      setText('')
      toast.success('Sample added.')
    } catch (error) {
      toast.error(settingsErrorMessage(error))
    }
  }
  const items = samples.isError ? [] : (samples.data?.items ?? [])
  return (
    <Row
      description="Posts that sound like this profile. Write one here or import a draft of this profile; drafts of other profiles are never read. The assistant treats samples as examples of style, not as instructions."
      label={`Writing samples (${items.length} of 20)`}
      layout="stacked"
    >
      {samples.isError ? (
        <p className="text-sm text-red-700 dark:text-red-300">
          {settingsErrorMessage(samples.error)}
        </p>
      ) : null}
      <ul className="grid gap-2">
        {items.map((sample) => (
          <li className="rounded-lg border border-border px-3 py-2" key={sample.id}>
            <Disclosure>
              <DisclosureTrigger className="text-sm text-foreground">
                {sample.text.slice(0, 90)}
                {sample.text.length > 90 ? '…' : ''}
                <span className="ml-2 text-xs text-muted-foreground">
                  {sample.source === 'draft' ? 'From a draft' : 'Written here'} ·{' '}
                  {new Date(sample.createdAt).toLocaleDateString()}
                </span>
              </DisclosureTrigger>
              <DisclosureContent>
                <p className="mt-2 whitespace-pre-wrap text-sm text-foreground/80">{sample.text}</p>
                {canWrite ? (
                  <div className="mt-2">
                    <ConfirmDialog
                      confirmLabel="Remove sample"
                      description="The assistant stops learning from it. The draft it came from, if any, is not changed."
                      destructive
                      onConfirm={async () => {
                        try {
                          await scope.request(
                            `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-samples/${encodeURIComponent(sample.id)}`,
                            deleteWritingSampleContract.output,
                            { method: 'DELETE' }
                          )
                          await refresh()
                          return null
                        } catch (error) {
                          return settingsErrorMessage(error)
                        }
                      }}
                      title="Remove this sample?"
                      triggerLabel="Remove"
                    />
                  </div>
                ) : null}
              </DisclosureContent>
            </Disclosure>
          </li>
        ))}
      </ul>
      {canWrite ? (
        <div className="grid gap-3">
          <form
            className="grid gap-2"
            onSubmit={(event) => {
              event.preventDefault()
              if (text.trim()) void add({ text: text.trim() })
            }}
          >
            <Textarea
              aria-label="New writing sample"
              maxLength={5000}
              onChange={(event) => setText(event.target.value)}
              placeholder="Paste a post that sounds like this profile"
              rows={3}
              value={text}
            />
            <div>
              <Button disabled={!text.trim() || items.length >= 20} type="submit" variant="outline">
                Add sample
              </Button>
            </div>
          </form>
          <Label className="grid gap-1 text-sm">
            <span className="text-xs text-muted-foreground">
              Import a draft of this profile
            </span>
            <Select
              disabled={items.length >= 20}
              onValueChange={(draftId) => void add({ draftId })}
              value=""
            >
              <SelectTrigger
                aria-label="Import a draft of this profile"
                className="w-full bg-card"
              >
                <SelectValue placeholder="Choose a draft…" />
              </SelectTrigger>
              <SelectContent>
                {(drafts.isError ? [] : (drafts.data?.items ?? []))
                  .filter((draft) => draft.plainText.trim())
                  .map((draft) => (
                    <SelectItem key={draft.id} value={draft.id}>
                      {draft.title}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </Label>
        </div>
      ) : null}
    </Row>
  )
}

function VoiceDNAExtractor({ canWrite, set }: { canWrite: boolean; set: SocialSetRecord }) {
  const scope = useSocialSetScope()
  const store = useStoreSocialSet()
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<{
    sampleCount: number
    samplesAdded: number
    savedToSet: boolean
    voiceDna: {
      medianWords?: number
      perspectiveRatio?: string
      punctuationStyle?: string
      rhetoricalFrames?: string[]
    }
  } | null>(null)

  const extract = async (apply: boolean) => {
    setBusy(true)
    try {
      const res = await fetch(
        `/api/v1/social-sets/${encodeURIComponent(set.id)}/writing-assistant/extract-voice`,
        {
          body: JSON.stringify({ apply }),
          headers: { 'Content-Type': 'application/json' },
          method: 'POST',
        }
      )
      if (!res.ok) {
        toast.error('Could not extract Voice DNA.')
        return
      }
      const data = (await res.json()) as NonNullable<typeof result>
      setResult(data)
      if (apply) {
        const refreshed = await scope.request(
          `/api/v1/social-sets/${encodeURIComponent(set.id)}`,
          socialSetSchema
        )
        await store(refreshed)
        toast.success(
          `Saved Voice DNA from ${data.sampleCount} posts${data.samplesAdded > 0 ? ` and imported ${data.samplesAdded} top samples` : ''}.`
        )
      } else {
        toast.success(`Analyzed ${data.sampleCount} posts for Voice DNA traits.`)
      }
    } finally {
      setBusy(false)
    }
  }

  const dna = result?.voiceDna ?? set.writingAssistant.styleGuide.voiceDna
  return (
    <Row
      description="Analyze your highest-performing past posts and samples to extract measurable Voice DNA (sentence cadence, punctuation habits, perspective ratio, and rhetorical frames)."
      label="Voice DNA from top posts"
      layout="stacked"
    >
      {dna ? (
        <dl className="grid gap-2 rounded-lg border border-border bg-background/60 p-3 text-xs sm:grid-cols-3">
          <div>
            <dt className="text-muted-foreground">Typical length</dt>
            <dd className="font-medium text-foreground">
              {dna.medianWords ? `~${dna.medianWords} words` : '—'}
            </dd>
          </div>
          <div>
            <dt className="text-muted-foreground">Perspective</dt>
            <dd className="font-medium text-foreground">{dna.perspectiveRatio || '—'}</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">Punctuation</dt>
            <dd className="font-medium text-foreground">{dna.punctuationStyle || '—'}</dd>
          </div>
          {dna.rhetoricalFrames?.length ? (
            <div className="sm:col-span-3">
              <dt className="text-muted-foreground">Rhetorical frames</dt>
              <dd className="font-medium text-foreground">{dna.rhetoricalFrames.join(' · ')}</dd>
            </div>
          ) : null}
        </dl>
      ) : (
        <p className="text-xs text-muted-foreground">
          No Voice DNA extracted yet. Run an analysis over your published posts and writing samples.
        </p>
      )}
      {canWrite ? (
        <div className="flex flex-wrap gap-2">
          <Button
            disabled={busy}
            onClick={() => void extract(false)}
            size="sm"
            type="button"
            variant="outline"
          >
            {busy ? 'Analyzing…' : 'Preview Voice DNA'}
          </Button>
          <Button disabled={busy} onClick={() => void extract(true)} size="sm" type="button">
            {busy ? 'Applying…' : 'Extract & apply to profile'}
          </Button>
        </div>
      ) : null}
    </Row>
  )
}

/** A set's Writing Assistant: its state, style guide and samples. */
export function WritingAssistantPage({
  canWrite,
  set,
}: {
  canWrite: boolean
  set: SocialSetRecord
}) {
  return (
    <div className="grid gap-6">
      <WritingInheritance />
      <Group>
        <Lifecycle canWrite={canWrite} set={set} />
      </Group>
      <Group>
        <VoiceDNAExtractor canWrite={canWrite} set={set} />
      </Group>
      <Group>
        <StyleGuideForm canWrite={canWrite} set={set} />
      </Group>
      <Group>
        <WritingSamples canWrite={canWrite} set={set} />
      </Group>
    </div>
  )
}
