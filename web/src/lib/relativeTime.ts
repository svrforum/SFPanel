// Moments as a person says them. One place, so that a list, a sentence and a
// warning about the same thing never tell the time in two ways.

/**
 * Coarse-to-fine units for relativeSince. The last entry ends the walk, so
 * its divisor is 0.
 */
const RELATIVE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['second', 60], ['minute', 60], ['hour', 24], ['day', 30], ['month', 12], ['year', 0],
]

/**
 * "30분 전" / "30 minutes ago" for something that happened, in the operator's
 * own language. A value that will not parse — including the '' the server
 * sends for a profile no session has ever run on — produces nothing, because
 * a zero date would otherwise read as "56 years ago".
 *
 * Clamped to the past. "Last used" is a row the host wrote, so a value ahead
 * of Date.now() means the two clocks disagree, not that a profile will be
 * used later: a profile used a moment ago read "0초 후", and a browser a few
 * minutes behind its host read "in 3 minutes". -0 rather than 0, and >= not
 * >, because Intl reads the *sign* of the value: +0 formats as "in 0
 * seconds", which is the same defect for a profile used this very second.
 */
export function relativeSince(value: string, lang: string, now = Date.now()): string {
  const ms = new Date(value).getTime()
  if (Number.isNaN(ms)) return ''
  const delta = Math.round((ms - now) / 1000)
  let n = delta >= 0 ? -0 : delta
  for (const [unit, per] of RELATIVE_UNITS) {
    if (per === 0 || Math.abs(n) < per) {
      return new Intl.RelativeTimeFormat(lang, { numeric: 'always' }).format(n, unit)
    }
    n = Math.round(n / per)
  }
  return ''
}

/** relativeSince for a moment of this browser's clock; '' where none is known. */
export function agoText(at: number | null, lang: string, now: number): string {
  return at === null ? '' : relativeSince(new Date(at).toISOString(), lang, now)
}

/** Days between two moments by the calendar of this browser, not by 24 hours. */
function daysApart(a: Date, b: Date): number {
  const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  return Math.round((midnight(a) - midnight(b)) / 86_400_000)
}

/** An ISO string, or unix seconds as the server's numbers are. */
const toDate = (value: string | number) => new Date(typeof value === 'number' ? value * 1000 : value)

const CLOCK = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const

/**
 * "오늘 03:00", "어제 21:54", "12월 10일 07:01", "2025년 8월 6일" / "today 03:00",
 * "yesterday 21:54", "Dec 10, 07:01", "Aug 6, 2025": the day in words while
 * there is a word for it, the hour while it can matter. '' for a value that
 * will not parse. The full time belongs in a title beside it (formatDate).
 */
export function formatWhen(value: string | number, lang: string, now = Date.now()): string {
  const at = toDate(value)
  if (Number.isNaN(at.getTime())) return ''
  const today = new Date(now)
  const days = daysApart(at, today)
  if (Math.abs(days) <= 1) {
    const day = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' }).format(days, 'day')
    return `${day} ${new Intl.DateTimeFormat(lang, CLOCK).format(at)}`
  }
  const month = lang.startsWith('ko') ? 'long' : 'short'
  if (at.getFullYear() === today.getFullYear()) return new Intl.DateTimeFormat(lang, { month, day: 'numeric', ...CLOCK }).format(at)
  return new Intl.DateTimeFormat(lang, { year: 'numeric', month, day: 'numeric' }).format(at)
}

/** formatWhen for a column, where today's rows are the ones without a day: "07:01". */
export function formatWhenShort(value: string | number, lang: string, now = Date.now()): string {
  const at = toDate(value)
  if (!Number.isNaN(at.getTime()) && daysApart(at, new Date(now)) === 0) return new Intl.DateTimeFormat(lang, CLOCK).format(at)
  return formatWhen(value, lang, now)
}
