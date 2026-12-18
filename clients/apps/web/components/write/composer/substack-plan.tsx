import Link from 'next/link'
import * as React from 'react'
import { Button } from '@/components/ui/button'
import { TimeFields } from '@/components/plan/TimeFields'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { addDays } from '@/lib/settings/zoned-time'
import { contentDraftSchema } from '@/lib/api/contracts/content-drafts'
import { calendarResultSchema } from '@/lib/api/contracts/plan-analyze'
import { call, draftsApi, type DraftWire } from '@/lib/content-drafts/client'
import type { SerializedMedia } from '@/lib/content-drafts/serialize'
import { selectedInstant } from '@/lib/plan/calendar'
import { readWire } from '@/lib/plan/wire'
import { draftHref } from '@/lib/write/library'
import { noteDraft } from '@/lib/write/substack-note'
import { localDateTimeSchema, resolveLocalTime, wallTime } from '@/lib/write/zoned-time'

/** A calendar placement, never a queue or provider commitment. */
export function SubstackPlan({
  draft,
  text,
  media,
  quote,
  disabled,
  zone,
  onPlanned,
}: {
  draft: DraftWire
  text: string
  media: SerializedMedia[]
  quote: string
  disabled: boolean
  zone: string
  onPlanned: (saved: DraftWire) => void
}) {
  const existing = draft.kind === 'substack'
  const [when, setWhen] = React.useState(() =>
    existing && draft.plannedFor
      ? wallTime(new Date(draft.plannedFor), zone)
      : addDays(wallTime(new Date(), zone).slice(0, 10), 1) + 'T12:00'
  )
  const [choice, setChoice] = React.useState<'reject' | 'earlier' | 'later'>('reject')
  const ambiguous =
    localDateTimeSchema.safeParse(when).success && resolveLocalTime(when, zone).kind === 'ambiguous'
  const [valid, setValid] = React.useState(true)
  const [busy, setBusy] = React.useState(false)
  const [error, setError] = React.useState('')
  const [result, setResult] = React.useState<DraftWire | null>(null)
  // Keep both identifiers and the generated Plate block IDs stable across lost responses.
  const creation = React.useRef<{
    signature: string
    input: Parameters<typeof draftsApi.create>[0]
    saved?: DraftWire
  } | null>(null)
  const placement = React.useRef<{ signature: string; key: string } | null>(null)
  async function plan() {
    if (disabled || busy) return
    setBusy(true)
    setError('')
    try {
      const at = selectedInstant(when, zone, choice).toISOString()
      let note = draft
      if (!existing) {
        const signature = JSON.stringify([draft.id, draft.socialSetId, text, media, quote])
        if (creation.current?.signature !== signature) {
          creation.current = {
            signature,
            input: {
              ...noteDraft(text, media, quote),
              requestKey: crypto.randomUUID(),
              socialSetId: draft.socialSetId ?? undefined,
            },
          }
        }
        const attempt = creation.current
        attempt.saved ??= readWire(contentDraftSchema, await draftsApi.create(attempt.input))
        note = attempt.saved
      }
      const item = {
        draftId: note.id,
        version: note.version,
        calendarVersion: note.calendarVersion,
        at,
        timeZone: zone,
      }
      const signature = JSON.stringify(item)
      if (placement.current?.signature !== signature)
        placement.current = { signature, key: crypto.randomUUID() }
      const { drafts } = readWire(
        calendarResultSchema,
        await call<unknown>('/api/v1/calendar/mutations', {
          method: 'POST',
          body: { key: placement.current.key, action: 'move', items: [item] },
        })
      )
      const saved = drafts.find((d) => d.id === note.id && d.kind === 'substack')
      if (!saved?.plannedFor)
        throw new Error('Check the Note in your calendar before trying again.')
      if (existing) onPlanned(saved)
      setResult(saved)
    } catch (e) {
      const copy = !existing && creation.current?.saved
      setError(
        (copy ? 'Your Note was saved to Drafts. ' : '') +
          (e instanceof Error ? e.message : 'Could not plan this Note.')
      )
    } finally {
      setBusy(false)
    }
  }

  if (result)
    return (
      <div className="rounded-lg bg-muted/50 p-3 text-sm" role="status">
        Note planned. Finish publishing it on Substack.{' '}
        {!existing ? (
          <Link className="underline" href={draftHref(result.id, result.socialSetId)}>
            Open saved Note
          </Link>
        ) : null}
      </div>
    )
  return (
    <Disclosure className="rounded-lg border px-3 py-2 text-sm">
      <DisclosureTrigger className="cursor-pointer font-medium">
        Plan on the Shots calendar
      </DisclosureTrigger>
      <DisclosureContent className="mt-3 grid gap-2">
        <p className="text-xs text-muted-foreground">
          {existing
            ? 'Move the saved Note.'
            : 'Save a separate Note with the text and files selected above.'}{' '}
          You’ll publish it manually.
        </p>
        <fieldset disabled={busy}>
          <TimeFields
            local={when}
            zone={zone}
            choice={choice}
            onChoice={setChoice}
            onValidityChange={setValid}
            onLocal={(next) => {
              setWhen(next)
              setChoice('reject')
              setError('')
            }}
          />
        </fieldset>
        {error ? (
          <p role="alert" className="text-destructive">
            {error}
          </p>
        ) : null}
        <Button
          variant="secondary"
          disabled={busy || !valid || !when || disabled || (ambiguous && choice === 'reject')}
          onClick={() => void plan()}
        >
          {busy ? 'Saving…' : 'Plan Note'}
        </Button>
      </DisclosureContent>
    </Disclosure>
  )
}
