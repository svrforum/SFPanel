import { beforeAll, describe, expect, it } from 'vitest'
import i18n from 'i18next'
import ko from '@/i18n/locales/ko.json'
import en from '@/i18n/locales/en.json'
import { describeCron, hasBarePercent } from './cronSchedule'

const instance = i18n.createInstance()
beforeAll(() => instance.init({ lng: 'ko', resources: { ko: { translation: ko }, en: { translation: en } }, interpolation: { escapeValue: false } }))
const say = (s: string, lang = 'ko') => describeCron(s, instance.getFixedT(lang), lang)

describe('describeCron', () => {
  it.each([
    ['* * * * *', '매분', 'Every minute'],
    ['*/15 * * * *', '15분마다', 'Every 15 minutes'],
    ['30 * * * *', '매시간 30분', 'Every hour at :30'],
    ['0 */6 * * *', '6시간마다', 'Every 6 hours'],
    ['0 3 * * *', '매일 03:00', 'Every day at 03:00'],
    ['5 3 * * 1', '매주 월요일 03:05', 'Every Monday at 03:05'],
    ['0 3 * * mon-fri', '월–금 03:00', 'Mon–Fri at 03:00'],
    ['0 3 * * 0,6', '일, 토 03:00', 'Sun, Sat at 03:00'],
    ['0 4 1 * *', '매월 1일 04:00', 'Day 1 of each month at 04:00'],
    ['@midnight', '매일 00:00', 'Every day at 00:00'],
    ['@weekly', '매주 일요일 00:00', 'Every Sunday at 00:00'],
    ['@reboot', '서버를 켤 때', 'When the server starts'],
  ])('%s', (s, k, e) => {
    expect(say(s)).toBe(k)
    expect(say(s, 'en')).toBe(e)
  })

  // What it cannot say it does not guess.
  it.each(['*/7 * * * *', '0 3 1 * 1', '0 3 * 6 *', '0,30 3 * * *', '0 3 * * 9', '0 3 * *', '@nightly', ''])('%s has no words', (s) => {
    expect(say(s)).toBeNull()
  })
})

it('knows a % that cron would read as the end of the command', () => {
  expect(hasBarePercent('tar czf b-$(date +%F).tgz')).toBe(true)
  expect(hasBarePercent('tar czf b-$(date +\\%F).tgz')).toBe(false)
  expect(hasBarePercent('echo')).toBe(false)
})
