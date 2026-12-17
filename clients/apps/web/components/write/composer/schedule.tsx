'use client'

import { cn } from '@/lib/utils'
import { useIsMobile } from '@/hooks/use-mobile'
import { MediaThumb } from './media-thumb'
import { openBrandSettings } from '@/components/drafts/DraftSettingsDrawer'
import * as React from 'react'
import { trackFirstValueReached, trackFunnelEvent } from '@/lib/analytics'
import { preparePublication, publicationGuidance } from '@/lib/write/publication'
import { useQueryClient } from '@tanstack/react-query'
import {
  socialSetKey,
  useSocialSetScope,
  type SocialSetRecord,
} from '@/components/settings/social-sets/api'
import { CalendarBlankIcon } from '@phosphor-icons/react/dist/ssr/CalendarBlank'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DatePicker } from '@/components/ui/date-picker'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { TimePicker } from '@/components/ui/time-picker'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { SegmentedControl } from '@/components/ui/segmented-control'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Disclosure, DisclosureContent, DisclosureTrigger } from '@/components/ui/disclosure'
import { CHANNEL_META, ChannelIcon } from '@/components/drafts/channel-meta'
import { LocalTime, useWhen } from '@/components/drafts/local-time'
import {
  call,
  DraftRequestError,
  type DraftPostWire,
  type DraftWire,
  draftsApi,
  duplicatePosts,
  type DuplicatePost,
} from '@/lib/content-drafts/client'
import { type BlockImages, channelForPlatform } from '@/lib/content-drafts/serialize'
import { followUpLines } from '@/lib/write/automation'
import { upcomingSlots } from '@/lib/write/calendar'
import { writeApi } from '@/lib/write/client'
import type { AutoDm, Automation, Community, DraftChannel } from '@/lib/write/document'
import type { DraftKind } from '@/lib/write/document'
import { mediaProblems } from '@/lib/write/media-rules'
import { platformRefusal } from '@/lib/write/platform-rules'
import { readComposing, rememberScheduled } from '@/lib/write/composing-session'
import { nextSeriesTime } from '@/lib/write/series-time'
import { addDays } from '@/lib/settings/zoned-time'
import {
  atNineInZone,
  committedMessage,
  offsetLabel,
  readWhen,
  resolveLocalTime,
  wallTime,
} from '@/lib/write/zoned-time'
import { browserTimeZone } from '@/lib/time-zones'
import { AutomationControls } from './automation'
import { AutoDmDraft } from './auto-dm-draft'
import type { PreviewItem } from './preview'
import { useLauncherFocus } from '../launcher-focus'
import { healthLabel, SetDot } from '../sets'
import { useWrite } from '../write-context'
import type { SaveState } from './useDraftDocument'

/** Refresh an open review when the selected minute expires, even if nobody is typing. */
function useElapsed(instant: Date | null): boolean {
  const at = instant?.getTime()
  const [tick, refresh] = React.useReducer((value: number) => value + 1, 0)
  React.useEffect(() => {
    if (at === undefined || !Number.isFinite(at)) return
    const remaining = at - Date.now()
    if (remaining <= 0) return
    const timeout = window.setTimeout(refresh, Math.min(remaining + 1, 2_147_483_647))
    return () => window.clearTimeout(timeout)
  }, [at, tick])
  return at !== undefined && !(at > Date.now())
}

/** A date's YYYY-MM-DD in a zone. */
function dayIn(at: Date, zone: string): string {
  return wallTime(at, zone).slice(0, 10)
}

/** What scheduling needs from the composer. */
export type ScheduleContext = {
  kind: DraftKind
  /** Every destination with its publication, to check before anything is queued. */
  items: PreviewItem[]
  approved: boolean
  canPublish: boolean
  /** An unsaved edit a newer version replaced, waiting for the writer's choice. */
  conflict: boolean
  draft: DraftWire
  flush: () => Promise<void>
  /** Try the failed save again. */
  retrySave: () => void
  /** Whether the latest edits are saved: review never sends content that is not. */
  saveState: SaveState
  onDone: (result: { draft: DraftWire; newDraft?: boolean }) => void
  onToggle: (accountId: string, on: boolean) => void
  requireApproval: boolean
  /** The draft's queued posts: a new schedule or Publish now replaces every one. */
  scheduled?: DraftPostWire[]
  setTimeZone: string | null
  versionRef: React.MutableRefObject<number>
  /** Render the draft's tables and math as uploaded images, in body order. */
  renderBlocks: () => Promise<BlockImages>
  /** The X version's follow-ups, and how to change them on the draft. */
  automation: Automation | undefined
  onAutomation?: (automation: Automation | undefined) => void
  community?: Community
  onCommunity?: (community: Community) => void
  autoDm?: AutoDm
  onAutoDm?: (config: AutoDm | undefined) => void
  /** Undo a schedule just confirmed: cancel its posts and put back the draft's plan as it was. */
  undoSchedule?: (before: DraftWire, postId: string) => Promise<void>
}

/**
 * One thing that blocks scheduling, the platform it belongs to, if any, and
 * where it is fixed: the platform's post options, its account, the save, the
 * edit conflict, the review, or restoring the draft. Without one, the text.
 */
export type ScheduleBlocker = {
  channel?: DraftChannel
  fix?: 'account' | 'conflict' | 'restore' | 'review' | 'save' | 'write'
  options?: boolean
  text: string
}

/**
 * What blocks scheduling every destination, checked live as the draft
 * changes: the header shows these beside Schedule, and the dialogs list them.
 */
export function scheduleBlockers(
  context: Pick<
    ScheduleContext,
    'approved' | 'canPublish' | 'conflict' | 'draft' | 'items' | 'requireApproval' | 'saveState'
  >
): ScheduleBlocker[] {
  const problems: ScheduleBlocker[] = []
  if (context.saveState === 'saving' || context.saveState === 'unsaved')
    problems.push({ text: 'Waiting for the latest changes to save.' })
  // Nothing written says so once, and what each platform will need, not one error per platform.
  const empty =
    context.items.length > 0 &&
    context.items.every((item) => item.publication.serialized.posts.length === 0)
  if (empty) problems.push({ fix: 'write', text: 'Write something to post.' })
  if (context.conflict)
    problems.push({
      fix: 'conflict',
      text: 'Your unsaved edit conflicts with a newer version. Choose what to do with it above the editor first.',
    })
  if (context.saveState === 'error' || context.saveState === 'offline')
    problems.push({
      fix: 'save',
      text: 'Your latest edits are not saved. Retry saving before you schedule or publish.',
    })
  if (context.draft.status === 'archived')
    problems.push({ fix: 'restore', text: 'Restore this draft before scheduling or publishing.' })
  if (context.items.length === 0)
    problems.push({
      fix: 'account',
      text: 'Connect or turn on at least one account in this profile.',
    })
  for (const item of context.items) {
    const channel = item.account.channel
    if (item.account.health !== 'connected') {
      problems.push({
        channel,
        fix: 'account',
        text: `${CHANNEL_META[channel].label}: reconnect the account first.`,
      })
      continue
    }
    if (item.publication.accountProblems.length) {
      for (const text of item.publication.accountProblems)
        problems.push({ channel, fix: 'account', text })
      continue
    }
    if (empty)
      for (const text of mediaProblems(channel, []))
        problems.push({ channel, text: text.replace(' Add one to the post.', '') })
    else
      for (const problem of publicationGuidance(channel, item.publication)) {
        problems.push({
          channel,
          options: item.publication.optionProblems.includes(problem),
          // Some problems already start with the platform's name.
          text: problem.startsWith(CHANNEL_META[channel].label)
            ? problem
            : `${CHANNEL_META[channel].label}: ${problem}`,
        })
      }
  }
  if (context.requireApproval && !context.approved) {
    problems.push({
      fix: 'review',
      text: 'This workspace approves drafts before they publish. Ask for review first.',
    })
  }
  if (!context.canPublish)
    problems.push({ text: 'Your role needs publishing permission to schedule or publish.' })
  return problems
}

/** Queue the draft and confirm it, with an Undo unless this replaced earlier posts. */
async function commitSchedule(
  context: ScheduleContext,
  timing:
    | { disambiguation?: 'earlier' | 'later'; localTime: string; timeZone: string }
    | {
        expectedQueueSlot?: string
        queue: true
      },
  options: {
    naturalPostingTime: boolean | undefined
    newDraft: boolean
    /** The brand this run belongs to, resolved the same way everywhere its memory is read. */
    setId: string | null
    zone: string
    /** The member confirmed repeating an account's post from the last day. */
    confirmDuplicate?: boolean
  }
): Promise<void> {
  const prepared = await preparePublication(context)
  if ('localTime' in timing) {
    const result = resolveLocalTime(timing.localTime, timing.timeZone)
    const at =
      result.kind === 'exact'
        ? result.at
        : result.kind === 'ambiguous' && timing.disambiguation
          ? result[timing.disambiguation]
          : null
    if (!at || at.getTime() <= Date.now()) throw new Error('Choose a future time.')
  } else if (!timing.expectedQueueSlot || !(Date.parse(timing.expectedQueueSlot) > Date.now())) {
    throw new Error('Choose a future queue slot.')
  }
  const queued = 'queue' in timing
  const rescheduling = (context.scheduled ?? []).length > 0
  const result = await draftsApi.schedule(context.draft.id, {
    ...prepared,
    channelConnectionIds: context.items.map((item) => item.account.id),
    ...timing,
    naturalPostingTime: options.naturalPostingTime,
    baseCalendarVersion: context.draft.calendarVersion,
    confirmDuplicate: options.confirmDuplicate,
  })
  // What the next draft in this run opens on: these accounts, a gap after this time.
  const committed = result.posts
    .map((post) => new Date(post.scheduledFor).getTime())
    .filter((time) => Number.isFinite(time))
  if (committed.length)
    rememberScheduled(
      options.setId,
      new Date(Math.min(...committed)),
      context.items.map((item) => item.account.id)
    )
  context.onDone({ ...result, newDraft: options.newDraft })
  if (result.created && context.items.length > 0) {
    trackFunnelEvent('post_scheduled_or_published', {
      channel_count: context.items.length,
      mode: queued ? 'queued' : 'scheduled',
    })
    trackFirstValueReached('post_scheduled')
  }
  // Undo cancels what this schedule queued. A reschedule replaced earlier posts,
  // which Undo cannot bring back, so it offers none.
  const undo = rescheduling ? undefined : context.undoSchedule
  const [first] = result.posts
  const before = context.draft
  toast.success(
    result.created
      ? committedMessage(result.posts, options.zone, queued)
      : 'Already scheduled: nothing new was queued.',
    result.created && undo && first
      ? { action: { label: 'Undo', onClick: () => void undo(before, first.id) } }
      : undefined
  )
}

/**
 * Choosing a time right below the post, without a separate step. Anything that
 * needs more than a time (a reschedule replacing posts, a clock change, the
 * queue) goes to the full dialog through `onMore`.
 *
 * Writing a run of posts, the dock opens a gap after the one just scheduled
 * rather than on a fixed hour tomorrow, takes a typed time like "today 5pm"
 * or "+1h" beside the pickers, and can schedule and open the next draft on
 * the same accounts in one press.
 */
export type DockChoice = { day: string; time: string; zone: string; invalid: boolean }

export function ScheduleDock({
  onChoice,
  blocked,
  context,
  initialDay,
  initialTime,
  onMore,
  onPublishNow,
}: {
  /** Something in the fix list stops this draft from scheduling. */
  blocked: boolean
  context: ScheduleContext
  /** The queue slot this draft was started from, if any. */
  initialDay?: string
  initialTime?: string
  onChoice: (choice: DockChoice) => void
  onMore: () => void
  /** Inline publish-now trigger for solo workspaces (avoids a stacked modal). */
  onPublishNow?: () => void
}) {
  const { data } = useWrite()
  const formatWhen = useWhen()
  const scope = useSocialSetScope()
  const setId =
    context.draft.socialSetId ?? data.sets.find((item) => item.visibility === 'WORKSPACE')?.id
  const cachedSet = useQueryClient().getQueryData<SocialSetRecord>(socialSetKey(scope, setId ?? ''))
  const zone =
    (cachedSet ?? data.sets.find((item) => item.id === setId))?.timeZone ??
    context.setTimeZone ??
    'UTC'
  // A slot the draft was started from wins, and is known on the server too.
  const fromSlot =
    initialDay && /^\d{4}-\d{2}-\d{2}$/.test(initialDay)
      ? {
          day: initialDay,
          time:
            initialTime && /^([01]\d|2[0-3]):[0-5]\d$/.test(initialTime) ? initialTime : '09:00',
        }
      : null
  const [day, setDay] = React.useState(fromSlot?.day ?? addDays(dayIn(new Date(), zone), 1))
  const [time, setTime] = React.useState(fromSlot?.time ?? '09:00')
  const [typed, setTyped] = React.useState('')
  const [timeValid, setTimeValid] = React.useState(true)
  // Otherwise a run of posts continues from the last one, and a brand with
  // weekly slots offers its next free one. That answer depends on the clock
  // and on this session's memory, neither of which the server has, so it is
  // read once after hydration rather than rendered on both sides.
  const touched = React.useRef(false)
  React.useEffect(() => {
    if (fromSlot || touched.current) return
    const memory = readComposing(setId ?? null)
    const set = data.sets.find((item) => item.id === setId)
    const at = nextSeriesTime({
      gapMinutes: memory.gapMinutes,
      now: new Date(),
      queued: [
        ...data.queue.map((item) => item.at),
        ...(memory.lastScheduledAt ? [memory.lastScheduledAt] : []),
      ],
      slots: upcomingSlots(
        set?.postingSlots ?? [],
        zone,
        data.queue.map((item) => item.at)
      )
        .filter((slot) => !slot.busy)
        .map((slot) => slot.at),
    })
    if (!at) return
    const wall = wallTime(at, zone)
    setDay(wall.slice(0, 10))
    setTime(wall.slice(11, 16))
    // Once, when the draft opens: a suggestion must not move under the writer.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  const [busy, setBusy] = React.useState<'schedule' | 'next' | null>(null)
  const resolution = resolveLocalTime(`${day}T${time}`, zone)
  const instant = resolution.kind === 'exact' ? resolution.at : null
  const rescheduling = (context.scheduled ?? []).length > 0
  const past = useElapsed(instant)
  const invalidPhrase = Boolean(typed.trim() && !readWhen(typed, zone))
  const invalid = invalidPhrase || !timeValid || past
  React.useLayoutEffect(() => {
    onChoice({ day, time, zone, invalid })
  }, [day, time, zone, invalid, onChoice])
  const timingKey = JSON.stringify([
    context.draft.version,
    context.items.map(({ account }) => account.id),
    day,
    time,
    zone,
    typed,
    timeValid,
  ])
  const [repeat, setRepeat] = React.useState<{ key: string; next: boolean } | null>(null)
  React.useEffect(() => {
    if (repeat && (repeat.key !== timingKey || blocked)) setRepeat(null)
  }, [repeat, timingKey, blocked])
  const schedule = async (andNext: boolean, confirmDuplicate = false) => {
    if (confirmDuplicate && (repeat?.key !== timingKey || repeat.next !== andNext)) return
    if (invalid || blocked || busy || !instant || instant.getTime() <= Date.now()) return
    setRepeat(null)
    setBusy(andNext ? 'next' : 'schedule')
    try {
      await commitSchedule(
        context,
        { localTime: `${day}T${time}`, timeZone: zone },
        {
          naturalPostingTime: Boolean(context.draft.naturalPostingTime && data.advancedScheduling),
          newDraft: andNext,
          setId: setId ?? null,
          zone,
          confirmDuplicate,
        }
      )
    } catch (error) {
      if (duplicatePosts(error)) setRepeat({ key: timingKey, next: andNext })
      else toast.error(error instanceof Error ? error.message : 'The draft could not be scheduled.')
    } finally {
      setBusy(null)
    }
  }
  // One typed field for both controls: "today 5pm", "fri 2:30pm", "+1h".
  const readTyped = (value: string) => {
    touched.current = true
    setTyped(value)
    const wall = readWhen(value, zone)
    if (!wall) return
    setDay(wall.slice(0, 10))
    setTime(wall.slice(11, 16))
  }
  return (
    <section
      aria-label="Schedule this post"
      className={cn('mb-3 flex-wrap items-end gap-2', invalid ? 'flex' : 'hidden lg:flex')}
      data-testid="schedule-dock"
    >
      <Label className="grid gap-1 text-xs text-muted-foreground">
        Day
        <DatePicker
          aria-label="Schedule day"
          min={dayIn(new Date(), zone)}
          onChange={(value) => {
            touched.current = true
            setDay(value)
            setTyped('')
          }}
          value={day}
        />
      </Label>
      <Label className="grid gap-1 text-xs text-muted-foreground">
        Time
        <TimePicker
          required
          onValidityChange={setTimeValid}
          aria-label="Schedule time"
          onChange={(value) => {
            touched.current = true
            setTime(value)
            setTyped('')
          }}
          value={time}
        />
      </Label>
      <Label className="grid gap-1 text-xs text-muted-foreground">
        Or type it
        <Input
          aria-label="Schedule time in words"
          className="h-9 w-40"
          data-testid="dock-when"
          aria-invalid={invalidPhrase || past}
          aria-describedby={invalidPhrase || past ? 'dock-time-error' : undefined}
          onChange={(event) => readTyped(event.target.value)}
          // Typed, then confirmed from the keyboard: Enter schedules, Shift+Enter
          // schedules and opens the next draft. (The composer's own ⌘Enter makes a
          // new post in a thread, so it cannot also mean "schedule".)
          onKeyDown={(event) => {
            if (event.key !== 'Enter') return
            event.preventDefault()
            if (invalid || blocked || busy !== null || !instant) return
            if (rescheduling) return
            void schedule(event.shiftKey)
          }}
          placeholder="today 5pm, +1h"
          title="Enter schedules this post; Shift+Enter schedules it and opens the next draft"
          value={typed}
        />
      </Label>
      {invalidPhrase || past ? (
        <div className="flex items-center gap-2 text-xs" id="dock-time-error" role="alert">
          {invalidPhrase ? 'Could not read that time.' : 'Choose a future time.'}
          <Button
            size="sm"
            type="button"
            variant="outline"
            onClick={() => {
              setTyped('')
              if (!invalidPhrase) {
                const wall = wallTime(nextQuarter(new Date(Date.now() + 900000)), zone)
                setDay(wall.slice(0, 10))
                setTime(wall.slice(11, 16))
              }
            }}
          >
            {invalidPhrase ? 'Clear' : 'Use next available time'}
          </Button>
        </div>
      ) : null}
      {repeat?.key === timingKey && !invalid && !blocked ? (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-xs">
          {duplicateMessage}
          <Button
            size="sm"
            disabled={Boolean(busy)}
            onClick={() => void schedule(repeat.next, true)}
          >
            {repeat.next ? 'Schedule anyway & next' : 'Schedule anyway'}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setRepeat(null)}>
            Cancel
          </Button>
        </div>
      ) : null}
      {rescheduling || !instant ? (
        <Button disabled={invalid || busy !== null} onClick={onMore} size="sm" type="button">
          {rescheduling ? 'Reschedule…' : 'Choose a time…'}
        </Button>
      ) : (
        <>
          <Button
            data-testid="dock-schedule-button"
            disabled={invalid || blocked || busy !== null}
            onClick={() => void schedule(false)}
            size="sm"
            type="button"
          >
            {busy === 'schedule'
              ? 'Scheduling…'
              : `Schedule for ${formatWhen(instant, zone, { dateStyle: 'medium', timeStyle: 'short' })}`}
          </Button>
          {/* The whole point of a run: queue this one and start the next on the same
              accounts, a gap later, without going back to the library. */}
          <Button
            data-testid="dock-schedule-next-button"
            disabled={invalid || blocked || busy !== null}
            onClick={() => void schedule(true)}
            size="sm"
            title="Schedule this post, then open a new draft on the same platforms at the next time"
            type="button"
            variant="outline"
          >
            {busy === 'next' ? 'Scheduling…' : 'Schedule & next'}
          </Button>
          {onPublishNow ? (
            <Button
              data-testid="dock-publish-now-button"
              disabled={blocked || busy !== null}
              onClick={onPublishNow}
              size="sm"
              type="button"
              variant="outline"
            >
              Publish now…
            </Button>
          ) : null}
        </>
      )}
      <Button
        disabled={invalid || busy !== null}
        onClick={onMore}
        size="sm"
        type="button"
        variant="ghost"
      >
        More options
      </Button>
      <span className="pb-1.5 text-xs text-muted-foreground">{zone}</span>
    </section>
  )
}

/** Where a blocker takes you, as its button says it. */
export function blockerFixLabel(blocker: ScheduleBlocker): string {
  const platform = blocker.channel ? CHANNEL_META[blocker.channel].label : ''
  if (blocker.fix === 'account') return 'Open platforms'
  if (blocker.fix === 'conflict') return 'Go to the conflict'
  if (blocker.fix === 'restore') return 'Restore the draft'
  if (blocker.fix === 'review') return 'Open review'
  if (blocker.fix === 'save') return 'Retry saving'
  if (blocker.fix === 'write') return 'Go to the post'
  if (blocker.options) return `Open ${platform} settings`
  return blocker.channel ? `Go to the ${platform} post` : ''
}

/** Problems that block every destination, collected for the dialogs. */
function blocking(context: ScheduleContext): string[] {
  return scheduleBlockers(context).map((problem) => problem.text)
}

/**
 * Schedule or plan a draft (RFC 025). A planned time only puts the draft on
 * the calendar; Confirm makes it publish. Times are chosen in the set's zone
 * and resolved by the backend, which refuses a time the clocks skip and asks
 * which of two a repeated time means.
 */
export function ScheduleDialog({
  initialZone,
  context,
  initialQueue,
  initialDay,
  initialTime,
  onClose,
  onPreview,
}: {
  context: ScheduleContext
  initialZone?: string
  initialQueue?: boolean
  initialDay?: string
  initialTime?: string
  onClose: () => void
  onPreview?: () => void
}) {
  const { data } = useWrite()
  const launcher = useLauncherFocus()
  const formatWhen = useWhen()
  const scope = useSocialSetScope()
  // The draft's set owns the queue: its weekly slots in its zone (RFC 024).
  const setId =
    context.draft.socialSetId ?? data.sets.find((item) => item.visibility === 'WORKSPACE')?.id
  const cachedSet = useQueryClient().getQueryData<SocialSetRecord>(socialSetKey(scope, setId ?? ''))
  const set = cachedSet ?? data.sets.find((item) => item.id === setId)
  const mobile = useIsMobile()
  const zone = initialZone ?? set?.timeZone ?? context.setTimeZone ?? 'UTC'
  const [localZone, setLocalZone] = React.useState<string | null>(null)
  React.useEffect(() => setLocalZone(browserTimeZone()), [])
  const now = new Date()
  const [day, setDay] = React.useState(() =>
    initialDay && /^\d{4}-\d{2}-\d{2}$/.test(initialDay) ? initialDay : addDays(dayIn(now, zone), 1)
  )
  const [time, setTime] = React.useState(
    initialTime && /^([01]\d|2[0-3]):[0-5]\d$/.test(initialTime) ? initialTime : '09:00'
  )
  const [timeValid, setTimeValid] = React.useState(true)
  const [queue, setQueue] = React.useState(Boolean(initialQueue && data.advancedScheduling))
  const [continueWriting, setContinueWriting] = React.useState(false)
  // The draft's own choice, copied from its set when it was created (RFC 024).
  const [natural, setNatural] = React.useState(
    context.draft.naturalPostingTime && data.advancedScheduling
  )
  const [when, setWhen] = React.useState('')
  const [disambiguation, setDisambiguation] = React.useState<'earlier' | 'later' | null>(null)
  const [bestTimes, setBestTimes] = React.useState<{ at: string; reason: string }[]>([])
  // The queue slot the backend offers; scheduling reserves exactly this one.
  const [queueSlot, setQueueSlot] = React.useState<string | null>(null)
  const [slotLoading, setSlotLoading] = React.useState(false)
  const [slotNotice, setSlotNotice] = React.useState('')
  const [slotRequest, setSlotRequest] = React.useState(0)
  const [browsing, setBrowsing] = React.useState(false)
  // Which button is working, so only that one says so.
  const [action, setAction] = React.useState<'clear' | 'plan' | 'schedule' | null>(null)
  const [error, setError] = React.useState('')
  // A repeat the backend found, kept with the timing it was found for: a new time asks again.
  const [repeat, setRepeat] = React.useState<{ key: string; posts: DuplicatePost[] } | null>(null)
  const busy = action !== null
  React.useEffect(() => {
    if (!data.advancedScheduling) return
    void draftsApi
      .bestTimes(setId)
      .then(({ items }) => setBestTimes(items))
      .catch(() => setBestTimes([]))
  }, [setId, data.advancedScheduling])
  React.useEffect(() => {
    if (!data.advancedScheduling || !setId) return
    let active = true
    setSlotLoading(true)
    void call<{ times: string[] }>('/api/v1/content-draft-batch/times', {
      body: { count: 1, mode: 'queue', seed: crypto.randomUUID(), socialSetId: setId },
      method: 'POST',
    })
      .then(({ times }) => {
        if (active) setQueueSlot(times[0] ?? null)
      })
      .catch((error) => {
        if (active) {
          setQueueSlot(null)
          setSlotNotice(error instanceof Error ? error.message : 'The queue could not be read.')
        }
      })
      .finally(() => {
        if (active) setSlotLoading(false)
      })
    return () => {
      active = false
    }
  }, [setId, data.advancedScheduling, slotRequest])
  const local = `${day}T${time}`
  const invalidPhrase = Boolean(when.trim() && !readWhen(when, zone))
  const timingKey = JSON.stringify([
    context.draft.version,
    queue ? queueSlot : local,
    zone,
    disambiguation,
    natural,
  ])
  const duplicates = repeat?.key === timingKey ? repeat.posts : null
  const resolution = resolveLocalTime(local, zone)
  const instant =
    resolution.kind === 'exact'
      ? resolution.at
      : resolution.kind === 'ambiguous' && disambiguation
        ? resolution[disambiguation]
        : null
  const past = useElapsed(instant)
  const problems = blocking(context)
  // The backend plans only drafts whose destinations are still active (not
  // removed or revoked); say so before a round trip.
  const planBlocked =
    context.items.length === 0
      ? 'To save as planned, choose a connected account for this draft first.'
      : context.items.some((item) => ['removed', 'revoked'].includes(item.account.health))
        ? 'To save as planned, reconnect the selected accounts first.'
        : null
  const today = dayIn(now, zone)
  const setInstant = (at: Date) => {
    const wall = wallTime(at, zone)
    setWhen('')
    setDay(wall.slice(0, 10))
    setTime(wall.slice(11))
    setQueue(false)
    setDisambiguation(null)
  }
  const slots = upcomingSlots(
    set?.postingSlots ?? [],
    zone,
    data.queue.map((item) => item.at)
  )
  const freeSlots = slots.filter((slot) => !slot.busy).slice(0, 3)
  const schedule = async () => {
    if (!confirmable || !chosen || chosen.getTime() <= Date.now()) return
    setAction('schedule')
    setError('')
    try {
      await commitSchedule(
        context,
        queue
          ? { queue: true, expectedQueueSlot: queueSlot ?? undefined }
          : { disambiguation: disambiguation ?? undefined, localTime: local, timeZone: zone },
        {
          naturalPostingTime: natural,
          newDraft: continueWriting,
          setId: setId ?? null,
          zone,
          confirmDuplicate: duplicates !== null,
        }
      )
      onClose()
    } catch (error) {
      const next = error instanceof DraftRequestError ? error.details.nextQueueSlot : undefined
      const repeats = duplicatePosts(error)
      if (repeats) {
        setRepeat({ key: timingKey, posts: repeats })
      } else if (queue && typeof next === 'string') {
        // Another schedule took the reviewed slot: show the next one; never move silently.
        setQueueSlot(next)
        setSlotNotice('That slot was just taken. Review the next free slot and confirm again.')
      } else {
        setError(error instanceof Error ? error.message : 'The draft could not be scheduled.')
      }
    } finally {
      setAction(null)
    }
  }
  const plan = async (clear = false) => {
    if (
      busy ||
      context.saveState !== 'saved' ||
      (!clear && (invalidPhrase || !timeValid || !instant || instant.getTime() <= Date.now()))
    )
      return
    setAction(clear ? 'clear' : 'plan')
    setError('')
    try {
      await context.flush()
      if (context.versionRef.current !== context.draft.version)
        throw new Error(
          'The draft changed since review. Check the latest version before continuing.'
        )
      if (!clear && (!instant || instant.getTime() <= Date.now()))
        throw new Error('Choose a future time.')
      const saved = await writeApi.plan(context.draft.id, {
        baseCalendarVersion: context.draft.calendarVersion,
        plannedFor: clear || !instant ? null : instant.toISOString(),
        timeZone: zone,
      })
      context.onDone({ draft: saved })
      toast.success(
        clear ? 'Plan cleared.' : 'Planned. It is on the calendar and will not publish by itself.'
      )
      onClose()
    } catch (error) {
      setError(error instanceof Error ? error.message : 'The draft could not be planned.')
    } finally {
      setAction(null)
    }
  }
  const reviewedSlot = queueSlot ? new Date(queueSlot) : null
  const slotExpired = useElapsed(reviewedSlot)
  const confirmable = !(
    busy ||
    problems.length > 0 ||
    invalidPhrase ||
    (queue ? !reviewedSlot || slotExpired : !timeValid || !instant || past)
  )
  // A draft with queued posts is rescheduled: confirming replaces them (listed below).
  const rescheduling = (context.scheduled ?? []).length > 0
  const chosen = queue ? reviewedSlot : instant
  const headline = chosen
    ? formatWhen(chosen, zone, { dateStyle: 'full', timeStyle: 'short' })
    : queue
      ? slotLoading
        ? 'Finding the next free slot…'
        : 'No free slot available'
      : resolution.kind === 'gap'
        ? 'That time does not exist here: the clocks skip it.'
        : 'Choose which of the two times you mean.'
  const summary = chosen
    ? `${queue ? 'Next free slot: ' : ''}${headline} · ${zone} (${offsetLabel(chosen, zone)})`
    : headline
  const quickPicks = [
    { at: nextQuarter(new Date(Date.now() + 15 * 60_000)), label: 'Today' },
    { at: atNine(1, zone), label: 'Tomorrow 9:00' },
    { at: atNine(nextMondayOffset(zone), zone), label: 'Monday 9:00' },
  ]
  return (
    <Sheet onOpenChange={(open) => !open && !busy && onClose()} open>
      <SheetContent
        className="w-full gap-0 p-0 max-lg:h-[90dvh] max-lg:rounded-t-xl sm:max-w-none lg:w-[60vw] lg:min-w-[min(44rem,100vw)]"
        data-testid="schedule-dialog"
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          launcher.restore()
        }}
        onOpenAutoFocus={launcher.remember}
        side={mobile ? 'bottom' : 'right'}
        onKeyDown={(event) => {
          // ⌘↵ alone confirms, so the next free slot is a keyboard-only path. ⌘⇧↵ and
          // ⌘⌥↵ are the composer's publish-review and queue shortcuts: never a schedule.
          // React passes keys from a dialog opened over this one (Auto-DM settings)
          // up to here: only a key pressed in this dialog confirms it.
          if (
            event.currentTarget.contains(event.target as Node) &&
            event.key === 'Enter' &&
            (event.metaKey || event.ctrlKey) &&
            !event.shiftKey &&
            !event.altKey &&
            confirmable
          ) {
            event.preventDefault()
            void schedule()
          }
        }}
      >
        <SheetHeader className="gap-1 border-b border-border px-6 py-5 pr-14">
          <SheetTitle className="text-lg tracking-tight">
            {rescheduling ? 'Reschedule' : 'Schedule'}
          </SheetTitle>
          <SheetDescription className="text-ui">
            Times are in {zone} ({offsetLabel(chosen ?? now, zone)}).{' '}
            <Button
              className="h-auto p-0 text-ui text-muted-foreground underline underline-offset-2 hover:text-foreground"
              size={null}
              variant="custom"
              onClick={() => {
                onClose()
                openBrandSettings('scheduling', setId)
              }}
            >
              Change
            </Button>
          </SheetDescription>
        </SheetHeader>

        <div className="@container min-h-0 flex-1 overflow-y-auto">
          <div className="grid grid-cols-[minmax(0,1fr)] gap-x-8 gap-y-8 px-6 py-6 @min-[46rem]:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
            <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-6">
              <section aria-label="When" className="grid gap-5">
                {data.advancedScheduling ? (
                  <SegmentedControl
                    ariaLabel="How to schedule"
                    className="h-9 max-lg:h-9 [&_button]:text-xs"
                    onChange={(value) => setQueue(value === 'queue')}
                    options={[
                      { id: 'time', label: 'At a time' },
                      { id: 'queue', label: 'Next free slot' },
                    ]}
                    value={queue ? 'queue' : 'time'}
                  />
                ) : null}
                {queue ? null : (
                  <div className="grid gap-4">
                    <div className="flex flex-wrap gap-2">
                      {quickPicks.map((option) => (
                        <Button
                          aria-pressed={instant?.getTime() === option.at.getTime()}
                          className="h-8 rounded-md px-3 text-ui aria-pressed:border-foreground/40 aria-pressed:bg-foreground/[0.06]"
                          key={option.label}
                          onClick={() => setInstant(option.at)}
                          size={null}
                          type="button"
                          variant="outline"
                        >
                          {option.label}
                        </Button>
                      ))}
                    </div>
                    <TimeChips
                      chosen={instant}
                      heading="Next free slots"
                      onPick={setInstant}
                      testId="free-slot-picks"
                      times={freeSlots.map((slot) => ({ at: slot.at }))}
                      zone={zone}
                    />
                    <div className="grid grid-cols-2 gap-3">
                      <Label className="grid content-start gap-1.5 text-xs text-muted-foreground">
                        Day
                        <DatePicker
                          aria-label="Day"
                          min={today}
                          onChange={(value) => {
                            if (value >= today) {
                              setWhen('')
                              setDay(value)
                              setDisambiguation(null)
                            }
                          }}
                          value={day}
                        />
                      </Label>
                      <Label className="grid content-start gap-1.5 text-xs text-muted-foreground">
                        Time
                        <TimePicker
                          required
                          onValidityChange={setTimeValid}
                          aria-label="Time"
                          className="w-full"
                          onChange={(next) => {
                            setWhen('')
                            setTime(next)
                            setDisambiguation(null)
                          }}
                          value={time}
                        />
                      </Label>
                    </div>
                    {resolution.kind === 'ambiguous' ? (
                      <fieldset className="grid gap-2 text-xs" data-testid="ambiguous-time">
                        <legend className="mb-2 text-amber-700 dark:text-amber-300">
                          {time} happens twice that day. Which one?
                        </legend>
                        <RadioGroup
                          className="flex flex-wrap gap-4"
                          onValueChange={(value) =>
                            setDisambiguation(value === 'later' ? 'later' : 'earlier')
                          }
                          value={disambiguation ?? ''}
                        >
                          {(['earlier', 'later'] as const).map((option) => (
                            <Label className="flex items-center gap-2" key={option}>
                              <RadioGroupItem value={option} />
                              {option === 'earlier' ? 'The first' : 'The second'} (
                              {formatWhen(resolution[option], zone, {
                                hour: 'numeric',
                                minute: '2-digit',
                                timeZoneName: 'short',
                              })}
                              )
                            </Label>
                          ))}
                        </RadioGroup>
                      </fieldset>
                    ) : null}
                    {resolution.kind === 'gap' ? (
                      <p className="text-xs text-red-700 dark:text-red-300" role="alert">
                        {time} does not exist on that day in {zone}: the clocks skip it. Pick
                        another time.
                      </p>
                    ) : null}
                  </div>
                )}
                {past && !queue ? (
                  <div className="text-xs text-red-700 dark:text-red-300" role="alert">
                    Choose a future time.
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setInstant(nextQuarter(new Date(Date.now() + 900000)))}
                    >
                      Use next quarter hour
                    </Button>
                  </div>
                ) : null}
                {slotNotice ? (
                  <p
                    className="flex flex-wrap items-center gap-2 text-xs text-amber-700 dark:text-amber-300"
                    data-testid="queue-slot-notice"
                    role="alert"
                  >
                    {slotNotice}
                    {!reviewedSlot ? (
                      <Button
                        onClick={() => {
                          setSlotNotice('')
                          setSlotRequest((value) => value + 1)
                        }}
                        size="sm"
                        type="button"
                        variant="outline"
                      >
                        Check again
                      </Button>
                    ) : null}
                  </p>
                ) : null}
              </section>
              <MoreOptions>
                {data.advancedScheduling ? (
                  <>
                    <div className="grid gap-2">
                      <Input
                        aria-label="When, in words"
                        aria-invalid={invalidPhrase}
                        onChange={(event) => {
                          setWhen(event.target.value)
                          const wall = readWhen(event.target.value, zone)
                          if (wall) {
                            setDay(wall.slice(0, 10))
                            setTime(wall.slice(11))
                            setQueue(false)
                            setDisambiguation(null)
                          }
                        }}
                        placeholder='Type a time, like "fri 2pm"'
                        value={when}
                      />
                      {when ? (
                        <p
                          className="text-xs text-muted-foreground"
                          role="status"
                          data-testid="when-reading"
                        >
                          {readWhen(when, zone) ? (
                            `→ ${summary}`
                          ) : (
                            <>
                              Could not read that time.{' '}
                              <Button type="button" size="sm" onClick={() => setWhen('')}>
                                Clear
                              </Button>
                            </>
                          )}
                        </p>
                      ) : null}
                    </div>
                    <TimeChips
                      chosen={instant}
                      heading="Suggested times"
                      onPick={setInstant}
                      times={bestTimes.map((best) => ({
                        at: new Date(best.at),
                        title: best.reason,
                      }))}
                      zone={zone}
                    />
                    <div className="grid gap-2">
                      <Button
                        className="h-7 w-fit px-0 text-xs text-muted-foreground hover:text-foreground"
                        onClick={() => setBrowsing(!browsing)}
                        size={null}
                        type="button"
                        variant="custom"
                      >
                        {browsing ? 'Hide queue' : 'Browse queue'}
                      </Button>
                      {browsing ? (
                        <ul
                          className="grid max-h-48 overflow-y-auto rounded-md border border-border text-xs"
                          data-testid="queue-slots"
                        >
                          {slots.length === 0 ? (
                            <li className="px-3 py-2 text-muted-foreground">
                              No weekly slots: add them in the set’s scheduling settings.
                            </li>
                          ) : null}
                          {slots.map((slot) => (
                            <li
                              className="flex min-h-9 items-center justify-between gap-3 border-b border-border px-3 last:border-b-0"
                              key={slot.at.toISOString()}
                            >
                              <LocalTime
                                options={{
                                  day: 'numeric',
                                  hour: 'numeric',
                                  minute: '2-digit',
                                  month: 'short',
                                  timeZone: zone,
                                  weekday: 'short',
                                }}
                                value={slot.at.toISOString()}
                              />
                              {slot.busy ? (
                                <span className="text-muted-foreground">taken</span>
                              ) : (
                                <Button
                                  className="h-7 px-2 text-xs"
                                  onClick={() => setInstant(slot.at)}
                                  size={null}
                                  type="button"
                                  variant="ghost"
                                >
                                  Schedule here
                                </Button>
                              )}
                            </li>
                          ))}
                        </ul>
                      ) : null}
                    </div>
                    <Label className="flex items-center justify-between gap-4 text-sm font-normal">
                      <span className="grid gap-0.5">
                        Randomize posting time
                        <span className="text-xs text-muted-foreground">
                          Moves it up to {set?.naturalPostingWindowMinutes ?? 10} minute
                          {(set?.naturalPostingWindowMinutes ?? 10) === 1 ? '' : 's'} off the round
                          minute.
                        </span>
                      </span>
                      <Switch
                        aria-label="Randomize posting time"
                        checked={natural}
                        onCheckedChange={(checked) => setNatural(checked === true)}
                      />
                    </Label>
                  </>
                ) : (
                  <p className="text-xs text-muted-foreground">
                    <a href="/pricing" className="underline underline-offset-2">
                      Upgrade to Pro
                    </a>{' '}
                    for queue slots, suggested times and automatic follow-ups.
                  </p>
                )}
                <FollowUps context={context} publishAt={chosen ?? now} timeZone={zone} />
              </MoreOptions>
            </div>

            {/* What confirming does: the time, anything in the way, and where it goes. */}
            <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-6 @min-[46rem]:border-l @min-[46rem]:border-border @min-[46rem]:pl-8">
              <div
                className="grid gap-1 rounded-xl border border-border bg-gradient-to-b from-foreground/[0.04] to-transparent p-4"
                data-testid="schedule-summary"
              >
                {chosen ? (
                  <p className="flex items-center gap-1.5 text-caption text-muted-foreground">
                    <CalendarBlankIcon aria-hidden="true" className="size-3.5" />
                    {queue ? 'Next free slot' : 'Posts at'}
                  </p>
                ) : null}
                <p className="text-ui-lg font-medium text-pretty text-foreground">{headline}</p>
                {chosen ? (
                  <p className="text-caption text-muted-foreground">
                    {zone} · {offsetLabel(chosen, zone)}
                    {natural
                      ? ` · ± up to ${set?.naturalPostingWindowMinutes ?? 10} minute${(set?.naturalPostingWindowMinutes ?? 10) === 1 ? '' : 's'}`
                      : ''}
                  </p>
                ) : null}
                {chosen && localZone && localZone !== zone ? (
                  <p className="text-caption text-muted-foreground">
                    Your time: {formatWhen(chosen, localZone)} · {localZone.replaceAll('_', ' ')}
                  </p>
                ) : null}
              </div>
              <Destinations context={context} />
              <ReplacedPosts context={context} timeZone={zone} />
            </div>
          </div>
        </div>

        <SheetFooter className="mt-0 gap-3 border-t border-border px-6 py-4">
          {/* What blocks or changes the confirm stays beside it, however far the body scrolls. */}
          {problems.length > 0 || duplicates || error || planBlocked ? (
            <div className="grid max-h-[40dvh] gap-3 overflow-y-auto">
              <Problems context={context} problems={problems} />
              <DuplicateWarning context={context} duplicates={duplicates} timeZone={zone} />
              <ActionError message={error} />
              {planBlocked ? (
                <p className="text-caption text-muted-foreground" role="status">
                  {planBlocked}
                </p>
              ) : null}
            </div>
          ) : null}
          <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center">
            <Label className="mr-auto flex w-fit items-center gap-2 text-xs font-normal text-muted-foreground">
              <Checkbox
                checked={continueWriting}
                onCheckedChange={(checked) => setContinueWriting(checked === true)}
              />
              Open a new draft after scheduling
            </Label>
            <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
              {context.draft.plannedFor ? (
                <Button
                  disabled={busy}
                  onClick={() => void plan(true)}
                  type="button"
                  variant="ghost"
                >
                  Clear planned time
                </Button>
              ) : null}
              {onPreview ? (
                <Button disabled={busy} onClick={onPreview} type="button" variant="ghost">
                  Preview
                </Button>
              ) : null}
              <Button
                disabled={
                  busy ||
                  !timeValid ||
                  invalidPhrase ||
                  context.saveState !== 'saved' ||
                  context.draft.status === 'archived' ||
                  queue ||
                  !instant ||
                  past ||
                  Boolean(planBlocked)
                }
                onClick={() => void plan()}
                title="Keeps it on the calendar without publishing"
                type="button"
                variant="outline"
              >
                {action === 'plan' ? 'Saving…' : 'Save as planned'}
              </Button>
              <Button
                className="w-full sm:w-auto"
                disabled={!confirmable}
                onClick={() => void schedule()}
                title="Confirm (⌘↵)"
                type="button"
              >
                {action === 'schedule'
                  ? 'Scheduling…'
                  : duplicates
                    ? 'Schedule anyway'
                    : queue
                      ? rescheduling
                        ? 'Reschedule to next free slot'
                        : 'Add to queue'
                      : rescheduling
                        ? 'Confirm reschedule'
                        : 'Confirm schedule'}
              </Button>
            </div>
          </div>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}

/** Settings most schedules never touch, folded away so the dialog stays short. */
function MoreOptions({ children }: { children: React.ReactNode }) {
  return (
    <Disclosure className="rounded-lg border border-border">
      <DisclosureTrigger className="rounded-lg px-4 py-3 text-sm text-foreground select-none hover:bg-foreground/[0.03]">
        More options
      </DisclosureTrigger>
      <DisclosureContent className="grid gap-5 border-t border-border p-4">
        {children}
      </DisclosureContent>
    </Disclosure>
  )
}

/** The X version's follow-ups: Auto-DM, and on Pro, Auto-RT and Auto-Plug. */
function FollowUps({
  context,
  publishAt,
  timeZone,
}: {
  context: ScheduleContext
  publishAt: Date
  timeZone: string
}) {
  const { data } = useWrite()
  if (!context.items.some((item) => item.account.channel === 'x')) return null
  return (
    <div className="grid gap-3">
      <div className="flex items-center justify-between gap-3">
        <p className="text-xs text-muted-foreground">X follow-ups</p>
        <AutoDmDraft
          value={context.autoDm}
          onChange={(next) => context.onAutoDm?.(next)}
          readOnly={!context.onAutoDm}
        />
      </div>
      {data.advancedScheduling ? (
        <AutomationControls
          automation={context.automation}
          onChange={(next) => context.onAutomation?.(next)}
          publishAt={publishAt}
          readOnly={!context.onAutomation}
          setId={
            context.draft.socialSetId ??
            data.sets.find((set) => set.visibility === 'WORKSPACE')?.id ??
            null
          }
          timeZone={timeZone}
        />
      ) : null}
    </div>
  )
}

/** The next quarter hour at or after an instant. */
function nextQuarter(at: Date): Date {
  const next = new Date(at)
  next.setSeconds(0, 0)
  next.setMinutes(Math.ceil(next.getMinutes() / 15) * 15)
  return next
}

/** 9:00 in a zone, some days from today. */
function atNine(days: number, zone: string): Date {
  return atNineInZone(days, zone)
}

/** Days until next Monday in a zone (7 on a Monday). */
function nextMondayOffset(zone: string): number {
  const weekday = new Date(`${dayIn(new Date(), zone)}T12:00:00Z`).getUTCDay()
  return (8 - weekday) % 7 || 7
}

/** One persisted audience choice shared by scheduling and immediate-publish review. */
function CommunityTimeline({ context }: { context: ScheduleContext }) {
  if (!context.community || !context.items.some((item) => item.account.channel === 'x')) return null
  return (
    <Label className="flex items-center justify-between gap-3 py-2 text-sm">
      <span>
        Share to timeline
        <span className="block text-xs text-muted-foreground">
          Also share this community post with your followers. It remains public when off.
        </span>
      </span>
      <Switch
        aria-label="Share to timeline"
        checked={context.community.shareWithFollowers ?? true}
        disabled={!context.onCommunity}
        onCheckedChange={(shareWithFollowers) =>
          context.onCommunity?.({ ...context.community!, shareWithFollowers })
        }
      />
    </Label>
  )
}

/** The destinations with their switches, accounts and health. */
function Destinations({ context }: { context: ScheduleContext }) {
  const { data } = useWrite()
  const setId =
    context.draft.socialSetId ?? data.sets.find((set) => set.visibility === 'WORKSPACE')?.id
  const set = data.sets.find((item) => item.id === setId)
  if (!set) return null
  const on = new Set(context.items.map((item) => item.account.id))
  return (
    <fieldset className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3" data-testid="destinations">
      <legend className="mb-3 flex items-center gap-1.5 text-xs text-muted-foreground">
        Post to <SetDot color={set.color} /> {set.name}
      </legend>
      <div className="grid grid-cols-[minmax(0,1fr)] divide-y divide-border rounded-lg border border-border">
        {set.accounts.map((account) => (
          <Label
            className="flex min-h-11 items-center gap-3 px-4 py-2 text-sm font-normal"
            key={account.id}
          >
            <ChannelIcon channel={account.channel} className="size-4 text-muted-foreground" />
            <span className="min-w-0 flex-1 truncate">
              {account.displayName ?? account.handle ?? CHANNEL_META[account.channel].label}
              {account.handle ? (
                <span className="ml-1.5 text-xs text-muted-foreground">@{account.handle}</span>
              ) : null}
              {account.health !== 'connected' ? (
                <span className="ml-1.5 text-xs text-amber-700 dark:text-amber-300">
                  {healthLabel(account.health).toLowerCase()}
                </span>
              ) : null}
            </span>
            <Switch
              aria-label={`Publish to ${CHANNEL_META[account.channel].label}`}
              checked={on.has(account.id)}
              disabled={
                platformRefusal(account.channel, context.kind, on.has(account.id), on.size) !== null
              }
              onCheckedChange={(checked) => context.onToggle(account.id, checked === true)}
            />
          </Label>
        ))}
      </div>
      <CommunityTimeline context={context} />
    </fieldset>
  )
}

/**
 * The draft's queued posts that confirming replaces, one line per
 * destination: a schedule replaces them all, so a destination switched off
 * here is cancelled rather than left at its old time.
 */
function ReplacedPosts({
  context,
  publishNow = false,
  timeZone,
}: {
  context: ScheduleContext
  /** Publish now sends the replacement at once instead of at a new time. */
  publishNow?: boolean
  timeZone: string
}) {
  const { data } = useWrite()
  const scheduled = context.scheduled ?? []
  if (scheduled.length === 0) return null
  const selected = new Set(context.items.map((item) => item.account.id))
  const accounts = new Map(
    data.sets.flatMap((set) => set.accounts.map((account) => [account.id, account] as const))
  )
  return (
    <div
      className="grid gap-2 rounded-lg border border-amber-400/40 bg-amber-500/[0.04] px-4 py-3 text-xs"
      data-testid="replaced-posts"
    >
      <p className="text-foreground">
        Confirming replaces{' '}
        {scheduled.length === 1 ? 'the queued post' : `all ${scheduled.length} queued posts`} of
        this draft:
      </p>
      <ul className="grid gap-1">
        {scheduled.map((post) => {
          const channel = channelForPlatform(post.platform)
          const account = accounts.get(post.channelConnectionId)
          return (
            <li className="flex flex-wrap items-center gap-1.5" key={post.id}>
              {channel ? <ChannelIcon channel={channel} className="size-3.5" /> : null}
              {account?.displayName ??
                account?.handle ??
                (channel ? CHANNEL_META[channel].label : post.platform)}
              <span className="text-muted-foreground">
                · <LocalTime value={post.scheduledFor} zone={timeZone} />
              </span>
              {selected.has(post.channelConnectionId) ? (
                <span className="text-muted-foreground">
                  {publishNow ? '→ publishes now instead' : '→ moves to the new time'}
                </span>
              ) : (
                <span className="text-amber-700 dark:text-amber-300">
                  → cancelled: not selected
                </span>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

const duplicateMessage =
  'This repeats a post an account has queued or published within a day. Platforms can treat repeats as spam.'

/**
 * The account posts this schedule would repeat within a day. Nothing is
 * queued until the writer confirms again ("Schedule anyway").
 */
function DuplicateWarning({
  context,
  duplicates,
  timeZone,
}: {
  context: ScheduleContext
  duplicates: DuplicatePost[] | null
  timeZone: string
}) {
  if (!duplicates) return null
  const accounts = new Map(context.items.map((item) => [item.account.id, item.account] as const))
  return (
    <div
      className="grid gap-2 rounded-lg border border-amber-400/40 bg-amber-500/[0.04] px-4 py-3 text-xs"
      data-testid="duplicate-warning"
      role="alert"
    >
      <p className="text-foreground">{duplicateMessage}</p>
      <ul className="grid gap-1">
        {duplicates.map((post) => {
          const account = accounts.get(post.channelConnectionId)
          return (
            <li className="flex flex-wrap items-center gap-1.5" key={post.postId}>
              {account ? <ChannelIcon channel={account.channel} className="size-3.5" /> : null}
              {account
                ? (account.displayName ?? CHANNEL_META[account.channel].label)
                : 'An account'}
              <span className="text-muted-foreground">
                ·{' '}
                {post.status === 'PUBLISHED'
                  ? 'published'
                  : post.status === 'SENT_TO_APP'
                    ? 'sent to the app'
                    : 'queued'}{' '}
                <LocalTime value={post.at} zone={timeZone} />
              </span>
            </li>
          )
        })}
      </ul>
      <p className="text-muted-foreground">Confirm again to post it anyway.</p>
    </div>
  )
}

/** A list of blocking problems, or nothing; a failed save can be retried from here. */
function Problems({ context, problems }: { context: ScheduleContext; problems: string[] }) {
  if (problems.length === 0) return null
  return (
    <div
      className="grid gap-2 rounded-lg border border-red-500/30 bg-red-500/[0.04] px-4 py-3"
      data-testid="blocking-problems"
      role="alert"
    >
      <ul className="grid gap-1">
        {problems.map((problem) => (
          <li className="text-xs text-red-700 dark:text-red-300" key={problem}>
            {problem}
          </li>
        ))}
      </ul>
      {context.saveState === 'error' || context.saveState === 'offline' ? (
        <Button
          className="w-fit"
          onClick={context.retrySave}
          size="sm"
          type="button"
          variant="outline"
        >
          Retry save
        </Button>
      ) : null}
    </div>
  )
}

/** Why the last action failed, kept in the dialog with the draft untouched. */
function ActionError({ message }: { message: string }) {
  if (!message) return null
  return (
    <p
      className="rounded-lg border border-red-500/30 bg-red-500/[0.04] px-4 py-3 text-xs text-red-700 dark:text-red-300"
      data-testid="action-error"
      role="alert"
    >
      {message} Your draft and its text are kept.
    </p>
  )
}

/**
 * The final review before publishing now (RFC 025): the set, each exact
 * account, what each will post, how many posts, media, audience and labels,
 * follow-ups, who may publish and the approval state. Only Publish now
 * publishes, once: the same version and accounts replay rather than repeat.
 */
export function PublishReview({
  context,
  onClose,
  onPreview,
}: {
  context: ScheduleContext
  onClose: () => void
  onPreview: () => void
}) {
  const { data } = useWrite()
  const launcher = useLauncherFocus()
  const [busy, setBusy] = React.useState(false)
  const [error, setError] = React.useState('')
  const [repeat, setRepeat] = React.useState<{ version: number; posts: DuplicatePost[] } | null>(
    null
  )
  const duplicates = repeat?.version === context.draft.version ? repeat.posts : null
  const issues = scheduleBlockers(context)
  const problems = issues.map((issue) => issue.text)
  const set = data.sets.find(
    (item) =>
      item.id ===
      (context.draft.socialSetId ?? data.sets.find((entry) => entry.visibility === 'WORKSPACE')?.id)
  )
  const followUps = context.items.flatMap(({ account, publication }) =>
    followUpLines(
      publication.target.autoActions,
      publication.target.options?.firstComment,
      CHANNEL_META[account.channel].label
    )
  )
  const publish = async () => {
    if (busy || problems.length) return
    setBusy(true)
    setError('')
    try {
      const prepared = await preparePublication(context)
      const result = await draftsApi.schedule(context.draft.id, {
        ...prepared,
        channelConnectionIds: context.items.map((item) => item.account.id),
        publishNow: true,
        confirmDuplicate: duplicates !== null,
      })
      context.onDone(result)
      if (result.created && context.items.length > 0) {
        trackFunnelEvent('post_scheduled_or_published', {
          channel_count: context.items.length,
          inline_confirm: false,
          mode: 'published_now',
        })
        trackFirstValueReached('post_published')
      }
      toast.success(
        result.created
          ? 'Publishing now. Each destination reports its own result below.'
          : 'Already published at this version: nothing new was sent.'
      )
      onClose()
    } catch (error) {
      const repeats = duplicatePosts(error)
      if (repeats) setRepeat({ version: context.draft.version, posts: repeats })
      else setError(error instanceof Error ? error.message : 'The draft could not be published.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog onOpenChange={(open) => !open && !busy && onClose()} open>
      <DialogContent
        className="max-h-[92dvh] max-w-[calc(100%-1rem)] gap-6 overflow-y-auto p-5 sm:max-w-lg sm:p-6"
        data-testid="publish-review"
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          launcher.restore()
        }}
        onOpenAutoFocus={launcher.remember}
      >
        <DialogHeader className="gap-1.5 text-left">
          <DialogTitle>Publish now</DialogTitle>
          <DialogDescription className="text-xs">
            Check what goes where. Nothing is sent until you confirm.
          </DialogDescription>
        </DialogHeader>
        <section aria-label="Destinations" className="grid gap-3">
          {set ? (
            <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
              Publishing as <SetDot color={set.color} />
              <span className="text-foreground">{set.name}</span>
            </p>
          ) : null}
          <ul className="grid gap-3">
            {context.items.map(({ account, publication }) => {
              const posts = publication.serialized.posts
              const media = posts.reduce((total, post) => total + post.media.length, 0)
              const first = publication.target.options
              return (
                <li
                  className="grid min-w-0 gap-2 rounded-lg border border-border px-4 py-3 text-sm"
                  data-testid="review-destination"
                  key={account.id}
                >
                  <p className="flex items-center gap-2 text-foreground">
                    <ChannelIcon
                      channel={account.channel}
                      className="size-4 text-muted-foreground"
                    />
                    {CHANNEL_META[account.channel].label}
                    {account.displayName ? ` · ${account.displayName}` : ''}
                    {account.handle ? (
                      <span className="text-xs text-muted-foreground">@{account.handle}</span>
                    ) : null}
                  </p>
                  <p className="text-xs text-muted-foreground">
                    {posts.length > 1 ? `A thread of ${posts.length} posts` : 'One post'}
                    {media > 0 ? ` · ${media} media` : ''}
                    {publication.target.poll ? ' · a poll' : ''}
                    {first?.documentAssetId ? ' · a PDF document' : ''}
                    {first?.communityId ? ` · to community ${first.communityId}` : ''}
                    {first?.visibility === 'CONNECTIONS' ? ' · connections only' : ''}
                    {first?.replySettings ? ` · replies: ${first.replySettings}` : ''}
                    {first?.madeWithAi ? ' · labelled made with AI' : ''}
                    {first?.paidPartnership ? ' · labelled paid partnership' : ''}
                    {publication.target.replyTo ? ' · a reply' : ''}
                    {first?.quoteRemoteId ? ' · a quote' : ''}
                  </p>
                  <ol className="grid min-w-0 gap-3">
                    {posts.map((post, index) => {
                      const caption =
                        index === 0
                          ? publication.target.caption
                          : publication.target.replies?.[index - 1]?.caption
                      const parts =
                        post.joinedCaptions?.join('\n\n') === caption
                          ? post.joinedCaptions
                          : undefined
                      const copy = (
                        <div className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">
                          {(parts ?? [caption ?? '']).map((part, i) => (
                            <React.Fragment key={i}>
                              {i > 0 ? (
                                <span className="block border-y border-dashed py-1 text-xs text-muted-foreground">
                                  Joined with a blank line
                                </span>
                              ) : null}
                              {part.split(/(https?:\/\/[^\s<>"]+)/gu).map((piece, j) =>
                                j % 2 ? (
                                  <a
                                    key={j}
                                    className="underline"
                                    href={piece}
                                    rel="noreferrer"
                                    target="_blank"
                                  >
                                    {piece}
                                  </a>
                                ) : (
                                  piece
                                )
                              )}
                            </React.Fragment>
                          ))}
                        </div>
                      )
                      return (
                        <li className="grid min-w-0 gap-2" key={post.group}>
                          {posts.length > 1 ? (
                            <strong>
                              Post {index + 1} of {posts.length}
                            </strong>
                          ) : null}
                          {caption && caption.length > 500 ? (
                            <Disclosure defaultOpen>
                              <DisclosureTrigger className="text-xs underline">
                                Full text of post {index + 1}
                              </DisclosureTrigger>
                              <DisclosureContent>{copy}</DisclosureContent>
                            </Disclosure>
                          ) : (
                            copy
                          )}
                          {post.media.map((asset, order) => (
                            <figure className="flex items-center gap-2 text-xs" key={asset.id}>
                              <MediaThumb
                                assetId={asset.assetId}
                                alt={asset.alt}
                                video={asset.kind === 'video'}
                                className="size-20 rounded object-contain"
                              />
                              <figcaption>
                                Media {order + 1} · {asset.kind} ·{' '}
                                {asset.alt || asset.assetId.slice(-8)}
                              </figcaption>
                            </figure>
                          ))}
                        </li>
                      )
                    })}
                  </ol>
                  {issues
                    .filter((issue) => issue.channel === account.channel)
                    .map(({ text: problem }) => (
                      <p className="text-xs text-red-700 dark:text-red-300" key={problem}>
                        {problem}
                      </p>
                    ))}
                </li>
              )
            })}
          </ul>
          <CommunityTimeline context={context} />
        </section>
        {followUps.length > 0 ? (
          <div className="grid gap-1 text-xs text-muted-foreground">
            <p className="text-foreground">After it is live</p>
            <ul className="grid gap-0.5">
              {followUps.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          </div>
        ) : null}
        {context.items.some((item) => item.account.channel === 'x') ? (
          <MoreOptions>
            <FollowUps
              context={context}
              publishAt={new Date()}
              timeZone={context.setTimeZone ?? 'UTC'}
            />
          </MoreOptions>
        ) : null}
        <ReplacedPosts context={context} publishNow timeZone={context.setTimeZone ?? 'UTC'} />
        <Problems context={context} problems={problems} />
        <DuplicateWarning
          context={context}
          duplicates={duplicates}
          timeZone={context.setTimeZone ?? 'UTC'}
        />
        <ActionError message={error} />
        <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border pt-5">
          <p className="mr-auto text-xs text-muted-foreground">
            {context.requireApproval
              ? context.approved
                ? 'Approved at this version.'
                : 'Not approved at this version.'
              : 'No approval needed.'}
            {context.canPublish ? '' : ' You cannot publish.'}
          </p>
          <Button disabled={busy} onClick={onPreview} type="button" variant="ghost">
            Preview
          </Button>
          <Button disabled={busy} onClick={onClose} type="button" variant="outline">
            Cancel
          </Button>
          <Button
            className="w-full sm:w-auto"
            disabled={busy || problems.length > 0}
            onClick={() => void publish()}
            type="button"
          >
            {busy
              ? 'Publishing…'
              : `Publish${duplicates ? ' anyway' : ''} to ${context.items.length} account${context.items.length === 1 ? '' : 's'}`}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** A row of times to pick from, each read in the brand's zone. */
function TimeChips({
  chosen,
  heading,
  onPick,
  testId,
  times,
  zone,
}: {
  chosen: Date | null
  heading: string
  onPick: (at: Date) => void
  testId?: string
  times: { at: Date; title?: string }[]
  zone: string
}) {
  if (times.length === 0) return null
  return (
    <div className="grid gap-2" data-testid={testId}>
      <p className="text-xs text-muted-foreground">{heading}</p>
      <div className="flex flex-wrap gap-2">
        {times.map(({ at, title }) => (
          <Button
            aria-pressed={chosen?.getTime() === at.getTime()}
            className="h-8 rounded-md px-3 text-ui aria-pressed:border-foreground/40 aria-pressed:bg-foreground/[0.06]"
            key={at.toISOString()}
            onClick={() => onPick(at)}
            size={null}
            title={title}
            type="button"
            variant="outline"
          >
            <LocalTime
              options={{
                hour: 'numeric',
                minute: '2-digit',
                weekday: 'short',
              }}
              value={at}
              zone={zone}
            />
          </Button>
        ))}
      </div>
    </div>
  )
}
