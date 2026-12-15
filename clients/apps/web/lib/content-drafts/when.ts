/**
 * Plain-language schedule times for the composer: "tomorrow 9am", "in 3
 * hours", "+90m", "fri 2:30pm", "oct 21 at noon". Times are local to the
 * browser. A day without a time means 9:00; a time alone means its next
 * occurrence.
 */

import { parseTimeOfDay } from '@/lib/time-of-day'

const UNITS: Record<string, number> = {
  d: 86_400_000,
  day: 86_400_000,
  h: 3_600_000,
  hour: 3_600_000,
  hr: 3_600_000,
  m: 60_000,
  min: 60_000,
  minute: 60_000,
  w: 604_800_000,
  week: 604_800_000,
}

const WEEKDAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']
const MONTHS = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec']

/** "9", "9am", "9:30pm", "21:00", "noon", "midnight" as [hours, minutes]. */
function parseTime(text: string): [number, number] | null {
  const time = parseTimeOfDay(text)
  return time ? [Number(time.slice(0, 2)), Number(time.slice(3))] : null
}

function at(day: Date, [hours, minutes]: [number, number], utc: boolean): Date {
  const result = new Date(day)
  if (utc) {
    result.setUTCHours(hours, minutes, 0, 0)
  } else {
    result.setHours(hours, minutes, 0, 0)
  }
  return result
}

function normalize(input: string): string {
  return input.trim().toLowerCase().replace(/\s+/g, ' ').replace(/,/g, '')
}

/**
 * Millisecond offset for relative expressions ("in 3 hours", "+90m", "+2 days"),
 * or null when `input` is not a relative offset.
 */
export function parseRelativeOffsetMs(input: string): number | null {
  const text = normalize(input)
  if (!text) return null

  const relative = /^in (\d+|an?|one) ([a-z]+?)s?$/.exec(text)
  if (relative) {
    const amount = /^\d+$/.test(relative[1]) ? Number(relative[1]) : 1
    const unit = UNITS[relative[2]]
    return unit ? amount * unit : null
  }

  // "+1h", "+90m", "+2 days": the same step, typed the way a queue is spaced.
  const step = /^\+ ?(\d+) ?([a-z]+?)s?$/.exec(text)
  if (step) {
    const unit = UNITS[step[2]]
    return unit ? Number(step[1]) * unit : null
  }

  return null
}

function parseCalendarWhen(text: string, now: Date, utc: boolean): Date | null {
  // Date-only "<month> <day>" ("oct 21", "oct 25"): keep the day number out of the time matcher.
  const monthDayOnly = /^([a-z]{3,}) (\d{1,2})$/.exec(text)
  const isMonthDayOnly = Boolean(monthDayOnly && MONTHS.includes(monthDayOnly[1].slice(0, 3)))

  // Split "<day> [at] <time>" at the time, if there is one.
  const parts = isMonthDayOnly
    ? null
    : /^(.*?)(?:\s*(?:at|@)\s*|\s+|^)(\d{1,2}(?::\d{2})?\s*(?:am|pm|a|p)?|noon|midnight)$/.exec(text)
  const dayText = (parts ? parts[1] : text).trim()
  const time = parts ? parseTime(parts[2]) : null
  if (parts && !time) return null
  const clock = time ?? [9, 0]

  const today = new Date(now)
  const getDay = (date: Date) => (utc ? date.getUTCDay() : date.getDay())
  const getDate = (date: Date) => (utc ? date.getUTCDate() : date.getDate())
  const setDate = (date: Date, value: number) => (utc ? date.setUTCDate(value) : date.setDate(value))
  const getMonth = (date: Date) => (utc ? date.getUTCMonth() : date.getMonth())
  const getYear = (date: Date) => (utc ? date.getUTCFullYear() : date.getFullYear())
  const setYear = (date: Date, value: number) =>
    utc ? date.setUTCFullYear(value) : date.setFullYear(value)
  const makeDate = (year: number, month: number, day: number) =>
    utc ? new Date(Date.UTC(year, month, day)) : new Date(year, month, day)

  if (!dayText) {
    if (!time) return null
    const candidate = at(today, time, utc)
    if (candidate > now) return candidate
    setDate(candidate, getDate(candidate) + 1)
    return candidate
  }
  if (dayText === 'today' || dayText === 'tonight') {
    return at(today, time ?? (dayText === 'tonight' ? [20, 0] : clock), utc)
  }
  if (dayText === 'tomorrow' || dayText === 'tmrw') {
    setDate(today, getDate(today) + 1)
    return at(today, clock, utc)
  }

  const weekday = /^(next )?([a-z]+)$/.exec(dayText)
  const index = weekday ? WEEKDAYS.indexOf(weekday[2].slice(0, 3)) : -1
  if (weekday && index >= 0 && weekday[2].length >= 3) {
    let ahead = (index - getDay(today) + 7) % 7
    if (ahead === 0 && (weekday[1] || at(today, clock, utc) <= now)) ahead = 7
    setDate(today, getDate(today) + ahead)
    return at(today, clock, utc)
  }

  // "oct 21", "21 oct", "10/21": the next such date.
  const named = /^([a-z]+) (\d{1,2})$/.exec(dayText) ?? /^(\d{1,2}) ([a-z]+)$/.exec(dayText)
  const slashed = /^(\d{1,2})\/(\d{1,2})$/.exec(dayText)
  let month = -1
  let date = 0
  if (named) {
    const [word, number] = /^\d/.test(named[1]) ? [named[2], named[1]] : [named[1], named[2]]
    month = MONTHS.indexOf(word.slice(0, 3))
    date = Number(number)
  } else if (slashed) {
    month = Number(slashed[1]) - 1
    date = Number(slashed[2])
  }
  if (month < 0 || month > 11 || date < 1 || date > 31) return null
  const candidate = at(makeDate(getYear(today), month, date), clock, utc)
  if (getMonth(candidate) !== month) return null
  if (candidate <= now) setYear(candidate, getYear(candidate) + 1)
  return candidate
}

/** The time `input` names, from `now`; null when it is not one this reads. */
export function parseWhen(input: string, now: Date = new Date()): Date | null {
  const text = normalize(input)
  if (!text) return null
  const offsetMs = parseRelativeOffsetMs(text)
  if (offsetMs !== null) return new Date(now.getTime() + offsetMs)
  return parseCalendarWhen(text, now, false)
}

/**
 * Parse a calendar/clock expression against a wall-clock `now` represented as UTC
 * fields, so the runtime's local time zone and DST rules never affect the result.
 */
export function parseWhenWallUtc(input: string, nowWallUtc: Date): Date | null {
  const text = normalize(input)
  if (!text) return null
  const offsetMs = parseRelativeOffsetMs(text)
  if (offsetMs !== null) return new Date(nowWallUtc.getTime() + offsetMs)
  return parseCalendarWhen(text, nowWallUtc, true)
}
