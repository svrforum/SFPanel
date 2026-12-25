import { describe, expect, it } from 'vitest'
import { agoText, formatWhen, formatWhenShort, relativeSince } from './relativeTime'

// Since when the leader hears nothing from a server is by the leader's clock,
// which nothing on the page tells from this browser's.
describe('agoText', () => {
  const now = Date.parse('2026-12-24T13:00:00Z')
  it('says how long ago a moment was, never that it is to come, and nothing of one not known', () => {
    expect(agoText(now - 12 * 60_000, 'ko', now)).toBe('12분 전')
    expect(agoText(now + 5 * 60_000, 'ko', now)).toBe('0초 전')
    expect(agoText(null, 'ko', now)).toBe('')
  })
})

describe('relativeSince', () => {
  const now = Date.parse('2026-09-17T12:00:00Z')

  it('says how long ago a profile was last used, in the operator\'s language', () => {
    expect(relativeSince('2026-09-17T11:59:10Z', 'en', now)).toBe('50 seconds ago')
    expect(relativeSince('2026-09-17T11:30:00Z', 'en', now)).toBe('30 minutes ago')
    expect(relativeSince('2026-09-16T12:00:00Z', 'en', now)).toBe('1 day ago')
    expect(relativeSince('2026-09-16T12:00:00Z', 'ko', now)).toBe('1일 전')
  })

  // A profile that has never been started carries last_used_at: '' (the
  // server omits it), and the picker must show no hint at all rather than
  // "56 years ago" from a zero date.
  it('says nothing for a value that is missing or will not parse', () => {
    expect(relativeSince('', 'en', now)).toBe('')
    expect(relativeSince('not a date', 'en', now)).toBe('')
  })

  // "Last used" is a row the host wrote, so a value ahead of the browser's
  // clock is the two disagreeing, not a future use. Unclamped, a profile the
  // operator had just started read "0초 후", and a browser a few minutes
  // behind its host read "in 3 minutes".
  it('never reads as the future when the browser clock is behind the host', () => {
    expect(relativeSince('2026-09-17T12:00:01Z', 'en', now)).toBe('0 seconds ago')
    // Exactly now is the same case: Intl reads the sign, so +0 would still
    // have formatted as "in 0 seconds".
    expect(relativeSince('2026-09-17T12:00:00Z', 'en', now)).toBe('0 seconds ago')
    expect(relativeSince('2026-09-17T12:00:00Z', 'ko', now)).toBe('0초 전')
    expect(relativeSince('2026-09-17T12:03:00Z', 'en', now)).toBe('0 seconds ago')
    expect(relativeSince('2026-09-17T12:03:00Z', 'ko', now)).toBe('0초 전')
    // The past still reads as the past, at the same granularity as before.
    expect(relativeSince('2026-09-17T11:59:59Z', 'en', now)).toBe('1 second ago')
  })
})

// Local times throughout: which day a moment falls on is this browser's to say.
describe('formatWhen', () => {
  const now = new Date(2026, 11, 25, 0, 10).getTime()
  const iso = (...at: [number, number, number, number, number]) => new Date(...at).toISOString()

  it('names the day while there is a word for it', () => {
    expect(formatWhen(iso(2026, 11, 25, 0, 3), 'ko', now)).toBe('오늘 00:03')
    expect(formatWhen(iso(2026, 11, 25, 0, 3), 'en', now)).toBe('today 00:03')
    // Seven minutes ago and yesterday: the calendar decides, not 24 hours.
    expect(formatWhen(iso(2026, 11, 24, 23, 59), 'ko', now)).toBe('어제 23:59')
    expect(formatWhen(iso(2026, 11, 26, 4, 46), 'en', now)).toBe('tomorrow 04:46')
  })

  it('gives the date and the hour within the year, the date alone beyond it', () => {
    expect(formatWhen(iso(2026, 11, 10, 7, 1), 'ko', now)).toBe('12월 10일 07:01')
    expect(formatWhen(iso(2026, 11, 10, 7, 1), 'en', now)).toBe('Dec 10, 07:01')
    expect(formatWhen(iso(2025, 7, 6, 7, 1), 'ko', now)).toBe('2025년 8월 6일')
    expect(formatWhen(iso(2025, 7, 6, 7, 1), 'en', now)).toBe('Aug 6, 2025')
  })

  it("takes the server's unix seconds, and says nothing for what is no time", () => {
    expect(formatWhen(new Date(2026, 11, 25, 0, 3).getTime() / 1000, 'en', now)).toBe('today 00:03')
    expect(formatWhen('', 'en', now)).toBe('')
    expect(formatWhenShort('never', 'en', now)).toBe('')
  })

  it("leaves today's day out in a column", () => {
    expect(formatWhenShort(iso(2026, 11, 25, 0, 3), 'ko', now)).toBe('00:03')
    expect(formatWhenShort(iso(2026, 11, 24, 23, 59), 'ko', now)).toBe('어제 23:59')
  })
})
