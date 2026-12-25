import type { TFunction } from 'i18next'

const NUMBER = /^\d+$/
const STEP = /^\*\/(\d+)$/
const DAY_NAMES = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat']

const two = (n: number | string) => String(n).padStart(2, '0')

/** "월요일" or, in a list and a range, "월": 7 January 2024 was a Sunday. */
const dayName = (n: number, lang: string, weekday: 'long' | 'short') =>
  new Intl.DateTimeFormat(lang, { weekday }).format(new Date(2024, 0, 7 + (n % 7)))

/** The weekday field in words, null where there are none for it. */
function weekdays(field: string, lang: string): { words: string; one: boolean } | null {
  const parts = field.toLowerCase().split(',').map((part) => part.split('-').map((d) => {
    const n = DAY_NAMES.indexOf(d)
    return n >= 0 ? n : NUMBER.test(d) && Number(d) <= 7 ? Number(d) : NaN
  }))
  if (parts.some((p) => p.length > 2 || p.some(Number.isNaN))) return null
  if (parts.length === 1 && parts[0].length === 1) return { words: dayName(parts[0][0], lang, 'long'), one: true }
  return { words: parts.map((p) => p.map((d) => dayName(d, lang, 'short')).join('–')).join(', '), one: false }
}

const KEYWORDS = ['@reboot', '@hourly', '@daily', '@midnight', '@weekly', '@monthly', '@yearly', '@annually'] as const

/**
 * A schedule in words, "매일 03:00", for those people write; null for any other,
 * which is then shown as it stands rather than guessed at.
 */
export function describeCron(schedule: string, t: TFunction, lang: string): string | null {
  const s = schedule.trim()
  if (s.startsWith('@')) {
    switch (KEYWORDS.find((k) => k === s.toLowerCase())) {
      case '@reboot': return t('cron.words.reboot')
      case '@hourly': return t('cron.words.hourlyAt', { minute: '00' })
      case '@daily': case '@midnight': return t('cron.words.daily', { time: '00:00' })
      case '@weekly': return describeCron('0 0 * * 0', t, lang)
      case '@monthly': return describeCron('0 0 1 * *', t, lang)
      case '@yearly': case '@annually': return t('cron.words.yearly')
      default: return null
    }
  }
  const [minute, hour, day, month, weekday, ...rest] = s.split(/\s+/)
  if (weekday === undefined || rest.length > 0) return null
  if (s.split(/\s+/).join(' ') === '0 0 1 1 *') return t('cron.words.yearly')
  if (month !== '*') return null
  const everyDay = day === '*' && weekday === '*'
  if (everyDay && hour === '*') {
    if (minute === '*' || minute === '*/1') return t('cron.words.everyMinute')
    const step = STEP.exec(minute)
    // Every 7 minutes is not what */7 does: it starts again at each hour.
    if (step && 60 % Number(step[1]) === 0) return t('cron.words.everyMinutes', { count: Number(step[1]) })
    return NUMBER.test(minute) ? t('cron.words.hourlyAt', { minute: two(minute) }) : null
  }
  if (!NUMBER.test(minute)) return null
  const hours = STEP.exec(hour)
  if (everyDay && hours && minute === '0' && 24 % Number(hours[1]) === 0) return t('cron.words.everyHours', { count: Number(hours[1]) })
  if (!NUMBER.test(hour)) return null
  const time = `${two(hour)}:${two(minute)}`
  if (everyDay) return t('cron.words.daily', { time })
  if (day === '*') {
    const days = weekdays(weekday, lang)
    if (!days) return null
    return days.one ? t('cron.words.weekly', { day: days.words, time }) : t('cron.words.onDays', { days: days.words, time })
  }
  // Both a day and a weekday: cron runs on either, which no short sentence says.
  return weekday === '*' && NUMBER.test(day) ? t('cron.words.monthly', { day: Number(day), time }) : null
}

/** Whether cron would break the command off at a % (crontab(5)): one not written \%. */
export const hasBarePercent = (command: string) => /(^|[^\\])%/.test(command)
