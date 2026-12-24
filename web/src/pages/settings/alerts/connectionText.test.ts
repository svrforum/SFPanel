import { describe, expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import en from '@/i18n/locales/en.json'
import ko from '@/i18n/locales/ko.json'
import { connectedOf, doneAfter, isSent, kindGroups, offWith, onlyHere, panelAddress, reasonText, refusal, sameOrigin, silence } from './connectionText'
import type { AlertConnection } from '@/types/api'

// The sentences themselves, out of the locale files, so that a missing value
// or a wrong key shows.
const translator = (tree: unknown) => ((key: string, values: Record<string, unknown> = {}) => {
  const text = key.split('.').reduce<unknown>((node, part) => (node as Record<string, unknown> | undefined)?.[part], tree)
  if (typeof text !== 'string') throw new Error(`no text for ${key}`)
  return text.replace(/\{\{(\w+)\}\}/g, (_, name: string) => {
    if (values[name] === undefined) throw new Error(`${key} is given no ${name}`)
    return String(values[name])
  })
}) as unknown as TFunction
const t = translator(en)

const from = { kind: 'telegram', sender: 'alpha-node' } as const
const apiError = (status: number, code: string, details?: Record<string, string>) => Object.assign(new Error('the server says'), { status, code, details })

describe('reasonText', () => {
  it('has a sentence of its own for every reason, in both languages', () => {
    for (const words of [t, translator(ko)]) {
      const said = ['token', 'chat', 'blocked', 'busy', 'link', 'url', 'rate', 'network', 'other'].map((reason) => reasonText(reason, from, words))
      expect(new Set(said).size).toBe(9)
    }
  })

  it('names the server that has no way out, and does not name nobody', () => {
    expect(reasonText('network', from, t)).toContain('alpha-node')
    expect(reasonText('network', { ...from, sender: '' }, t)).not.toMatch(/undefined|alpha/)
  })

  it('reads a reason of a later version as no more than that', () => {
    expect(reasonText('quota', from, t)).toBe(reasonText('other', from, t))
  })
})

describe('refusal', () => {
  it.each([
    ['token', 'secret'], ['url', 'secret'], ['chat', 'chat'], ['blocked', 'chat'], ['busy', 'chat'], ['link', 'address'],
  ])('%s is put right at the %s', (reason, at) => {
    const said = refusal(apiError(400, 'ALERT_CONNECTION_REFUSED', { reason }), from, t)
    expect(said).toMatchObject({ at, reason, text: reasonText(reason, from, t) })
  })

  it('a service that cannot be reached is nothing to put right in the form', () => {
    expect(refusal(apiError(502, 'ALERT_CONNECTION_UNREACHABLE', { reason: 'network' }), from, t).at).toBe('send')
  })

  it('goes on with the bot another program reads', () => {
    expect(refusal(apiError(400, 'ALERT_CONNECTION_REFUSED', { reason: 'busy', bot: 'alpha_bot' }), from, t).bot).toBe('alpha_bot')
  })

  it('names the leader whose panel is too old to answer', () => {
    expect(refusal(apiError(404, 'NOT_FOUND'), from, t).text).toContain('alpha-node')
    expect(refusal(apiError(404, 'NOT_FOUND'), { ...from, sender: '' }, t).text).not.toMatch(/undefined|\{\{/)
  })

  it('says that there is no leader now, and leaves the rest to the server', () => {
    expect(refusal(apiError(503, 'INTERNAL_ERROR'), from, t).text).toBe(en.settings.alerts.connection.noLeaderNow)
    expect(refusal(apiError(500, 'INTERNAL_ERROR'), from, t).text).toBe('the server says')
    expect(refusal(undefined, from, t).text).not.toBe('')
  })
})

describe('the switches', () => {
  it('one kind is in one group, and a single server is not told of its own silence', () => {
    const kinds = kindGroups(true, t).flatMap((g) => g.kinds)
    expect(new Set(kinds).size).toBe(kinds.length)
    expect(kindGroups(false, t).flatMap((g) => g.kinds)).toEqual(kinds.filter((k) => !k.startsWith('server_')))
  })

  it('a group is on while any of its kinds is sent', () => {
    const disks = { kinds: ['disk_full', 'raid_degraded'] }
    expect(isSent([], disks)).toBe(true)
    expect(isSent(['disk_full'], disks)).toBe(true)
    expect(isSent(['raid_degraded', 'disk_full'], disks)).toBe(false)
  })

  it('what else is off stays off, a kind this page does not know included', () => {
    const disks = { kinds: ['disk_full', 'raid_degraded'] }
    expect(offWith(['gpu_hot', 'disk_full'], disks, false)).toEqual(['gpu_hot', 'disk_full', 'raid_degraded'])
    expect(offWith(['gpu_hot', 'disk_full', 'raid_degraded'], disks, true)).toEqual(['gpu_hot'])
  })
})

it('an answer without a connection in it is none', () => {
  expect(connectedOf(null)).toBeNull()
  expect(connectedOf({ connected: false, managers: 3, sender: '' })).toBeNull()
  expect(connectedOf({} as AlertConnection)).toBeNull()
})

it('a threshold that is not offered shows as the usual one', () => {
  expect([2, 10, 30, 45, undefined].map(doneAfter)).toEqual([2, 10, 30, 10, 10])
})

describe('silence', () => {
  // [managers, how many of them off leave the rest without a leader]
  it.each([[2, 1], [3, 2], [4, 2], [5, 3]])('%i managers are silent once %i are off', (managers, lost) => {
    expect(silence(managers, true, t)).toBe(t('settings.alerts.connection.limits.managers', { managers, lost }))
  })

  it('one server and one manager are told apart', () => {
    expect(silence(1, false, t)).toBe(en.settings.alerts.connection.limits.oneServer)
    expect(silence(1, true, t)).toBe(en.settings.alerts.connection.limits.oneManager)
  })
})

describe('the address of the links', () => {
  it("is the one the page is open at, or the panel's own in the desktop app", () => {
    expect(panelAddress(null, 'https://192.0.2.10:3628')).toBe('https://192.0.2.10:3628')
    expect(panelAddress('https://192.0.2.10:3628/', 'tauri://localhost')).toBe('https://192.0.2.10:3628')
    expect(panelAddress(null, 'tauri://localhost')).toBe('')
    expect(panelAddress('no address', 'https://192.0.2.10')).toBe('')
  })

  it.each([
    ['http://localhost:3628', true], ['http://127.0.0.1:3628', true], ['http://[::1]:3628', true], [' http://panel.localhost ', true],
    ['https://192.0.2.10:3628', false], ['https://localhost.example.com', false], ['', false], ['localhost', false],
  ])('%s is only for the machine it is on: %s', (address, only) => {
    expect(onlyHere(address)).toBe(only)
  })

  it('is this panel’s when the origins are one', () => {
    expect(sameOrigin('https://192.0.2.10:3628', 'https://192.0.2.10:3628/settings')).toBe(true)
    expect(sameOrigin('https://192.0.2.11:3628', 'https://192.0.2.10:3628')).toBe(false)
    expect(sameOrigin('', 'https://192.0.2.10:3628')).toBe(false)
  })
})
