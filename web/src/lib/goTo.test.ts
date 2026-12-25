import { describe, expect, it } from 'vitest'
import en from '@/i18n/locales/en.json'
import ko from '@/i18n/locales/ko.json'
import type { AISession, ClusterNode } from '@/types/api'
import { findTargets, heldTargets, opensGoTo, pageTargets, serverTargets, type NameOf } from './goTo'

const say = (all: object, key: string) => key.split('.').reduce<unknown>((o, k) => (o as Record<string, unknown>)[k], all) as string
const nameOf: NameOf = (key) => ({ shown: say(ko, key), every: [say(ko, key), say(en, key)] })
const pages = pageTargets(true, nameOf, (to) => to)
const node = (id: string) => ({ id, name: id, status: 'online' }) as ClusterNode
const session = (id: string, title: string, more: Partial<AISession> = {}) => ({ id, title, cwd: `/srv/${id}`, state: 'waiting', created_at: '2026-01-01T00:00:00Z', ...more }) as AISession
const servers = [{ id: 'a', name: 'alpha' }, { id: 'b', name: 'beta' }]
const held = heldTargets(servers, new Map([
  ['a', { sessions: [session('1', 'Notes', { last_attached_at: '2026-01-02T00:00:00Z' }), session('2', 'Old one', { state: 'ended' })], stacks: ['blog', 'web blog'] }],
  ['b', { sessions: [session('3', '', { last_attached_at: '2026-01-03T00:00:00Z' })], stacks: [] }],
]))
const all = [...pages, ...serverTargets([node('alpha'), node('beta')]), ...held]
const first = (typed: string) => findTargets(typed, all)[0]?.targets[0]?.to

describe('findTargets', () => {
  it.each([
    ['예약', '/cron'], ['cron', '/cron'], ['scheduled', '/cron'], ['앱스토어', '/appstore'], ['ufw', '/firewall/rules'], ['compose', '/docker/stacks'],
    ['텔레그램', '/settings?tab=alerts'], ['2fa', '/settings?tab=account'], ['마운트', '/disk'], ['ansible', '/cluster/tasks'],
  ])('%s leads to %s', (typed, to) => expect(first(typed)).toBe(to))

  it('lists a page once, however many tabs share its address', () => {
    expect(new Set(pages.map((p) => p.id)).size).toBe(pages.length)
    expect(pages.filter((p) => p.to === '/dashboard')).toHaveLength(1)
  })

  it('for nothing typed gives the session last looked at, and no ended one', () => {
    expect(findTargets('', all).map((g) => [g.kind, g.targets.map((x) => x.name)])).toEqual([['session', ['3', 'Notes']], ['server', ['alpha', 'beta']]])
    expect(findTargets('', pages)[0].kind).toBe('page')
  })

  it('finds an ended session by its name, and puts the names that start with the text first', () => {
    expect(findTargets('old one', all)[0].targets[0].to).toBe('/terminal?session=2&node=a')
    expect(findTargets('blog', all).at(-1)!.targets.map((x) => x.name)).toEqual(['blog', 'web blog'])
  })

  it('names no server on a single one', () => {
    const [only] = heldTargets([{ id: '', name: '' }], new Map([['', { sessions: [], stacks: ['blog'] }]]))
    expect(only).toMatchObject({ to: '/docker/stacks/blog', note: undefined })
  })
})

describe('opensGoTo', () => {
  const press = (more: object) => ({ ctrlKey: false, metaKey: false, shiftKey: false, altKey: false, code: 'KeyK', key: 'k', ...more })
  it('leaves Ctrl+K to a shell and takes the others', () => {
    expect(opensGoTo(press({ ctrlKey: true }), false, false)).toBe(true)
    expect(opensGoTo(press({ ctrlKey: true, key: 'ㅏ' }), false, false)).toBe(true)
    expect(opensGoTo(press({ ctrlKey: true }), false, true)).toBe(false)
    expect(opensGoTo(press({ ctrlKey: true, shiftKey: true, key: 'K' }), false, true)).toBe(true)
    expect(opensGoTo(press({ metaKey: true }), true, true)).toBe(true)
    expect(opensGoTo(press({ metaKey: true }), false, false)).toBe(false)
    expect(opensGoTo(press({}), false, false)).toBe(false)
  })
})
