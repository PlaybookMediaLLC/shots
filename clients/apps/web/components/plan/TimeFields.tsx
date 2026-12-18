'use client'

import { useWhen } from '@/components/drafts/local-time'
import { DatePicker } from '@/components/ui/date-picker'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { TimePicker } from '@/components/ui/time-picker'
import { zoneLabel } from '@/lib/time-zones'
import { wallTime, isTimeZone, localDateTimeSchema, resolveLocalTime } from '@/lib/write/zoned-time'

/** A date and time on the brand's clock. It only asks about daylight saving at the hour the clocks repeat. */
export function TimeFields({
  local,
  zone,
  choice,
  onLocal,
  onChoice,
  onValidityChange,
}: {
  local: string
  zone: string
  choice: 'earlier' | 'later' | 'reject'
  onLocal: (v: string) => void
  onChoice: (v: 'earlier' | 'later') => void
  onValidityChange: (valid: boolean) => void
}) {
  const when = useWhen()
  const resolved = localDateTimeSchema.safeParse(local).success
    ? resolveLocalTime(local, zone)
    : null
  return (
    <div className="grid gap-2">
      <Label className="grid gap-1.5">
        <span>
          Date and time{' '}
          <span className="font-normal text-muted-foreground" data-testid="schedule-zone">
            · {zoneLabel(zone)}
          </span>
        </span>
        <span className="grid grid-cols-2 gap-2">
          <DatePicker
            className="w-full"
            aria-label="Day"
            min={wallTime(new Date(), isTimeZone(zone) ? zone : 'UTC').slice(0, 10)}
            value={local.slice(0, 10)}
            onChange={(day) => onLocal(`${day}T${local.slice(11)}`)}
          />
          <TimePicker
            required
            onValidityChange={onValidityChange}
            className="w-full"
            aria-label="Time"
            value={local.slice(11)}
            onChange={(time) => onLocal(`${local.slice(0, 10)}T${time}`)}
          />
        </span>
      </Label>
      {resolved?.kind === 'ambiguous' ? (
        <Label className="grid gap-1.5">
          This time happens twice that day{' '}
          <Select
            value={choice === 'reject' ? '' : choice}
            onValueChange={(value) => {
              if (value === 'earlier' || value === 'later') onChoice(value)
            }}
          >
            <SelectTrigger aria-label="Repeated hour">
              <SelectValue placeholder="Choose the first or second time" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="earlier">First: {when(resolved.earlier, zone)}</SelectItem>
              <SelectItem value="later">Second: {when(resolved.later, zone)}</SelectItem>
            </SelectContent>
          </Select>
        </Label>
      ) : null}
    </div>
  )
}
