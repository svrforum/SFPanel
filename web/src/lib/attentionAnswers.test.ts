import { describe, expect, it } from 'vitest'
import type { AttentionItem, AttentionReport, ClusterNode, ClusterNodeMetrics } from '@/types/api'
import type { AttentionLoad } from './attention'
import { answered, asking, createTurns, failed, fleetServers, leaving, loadOf, seenTo, settled, type Answers } from './attentionAnswers'

// Asks, answers and dismissals cross on the way. A line put aside must not
// come back with an answer that was already under way, and an answer that
// failed must not read as one that has nothing to say.

const item = (id: string, over: Partial<AttentionItem> = {}): AttentionItem => ({ id, kind: 'container_failed', subject: id, since: '2026-12-24T12:00:00Z', level: 'problem', data: {}, ...over })
const report = (problems: string[], over: Partial<AttentionReport> = {}): AttentionReport => ({
  now: '2026-12-24T13:00:00Z', problems: problems.map((id) => item(id)), suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [], ...over,
})
const AT = Date.parse('2026-12-24T13:00:00Z')
/** What the page draws of server a: its problems and what was put aside. */
const shown = (answers: Answers) => {
  const load = loadOf(answers, 'a')
  return load?.phase === 'ready' ? { problems: load.report.problems.map((i) => i.id), aside: load.report.dismissed.map((i) => i.id) } : load
}

describe('the answer of a server', () => {
  it('is on its way, then there; from a panel older than the route it is that', () => {
    expect(loadOf({}, 'a')).toBeUndefined()
    const asked = asking({}, 'a')
    expect(loadOf(asked, 'a')).toEqual({ phase: 'loading' })
    expect(loadOf(answered(asked, 'a', 1, report(['x']), AT), 'a')).toEqual({ phase: 'ready', report: report(['x']), at: AT, lag: 0 })
    expect(loadOf(answered(asked, 'a', 1, null, AT), 'a')).toEqual({ phase: 'old' })
  })

  it('that fails is an error, never nothing to say; after a good one the good one stays, marked', () => {
    const none = failed(asking({}, 'a'), 'a', 1, 'no answer')
    expect(loadOf(none, 'a')).toEqual({ phase: 'error', error: 'no answer' })
    const good = answered(none, 'a', 2, report(['x']), AT)
    const stale = failed(asking(good, 'a'), 'a', 3, 'no answer')
    expect(loadOf(stale, 'a')).toEqual({ phase: 'ready', report: report(['x']), at: AT, lag: 0, refreshError: 'no answer' })
    expect(loadOf(answered(stale, 'a', 4, report([]), AT + 1), 'a')).toEqual({ phase: 'ready', report: report([]), at: AT + 1, lag: 0 })
  })

  it('that failed keeps why, where the panel has words for it, until there is an answer', () => {
    const refused = failed(asking({}, 'a'), 'a', 1, 'signature refused', '시계가 맞는지 확인하세요.')
    expect(loadOf(refused, 'a')).toEqual({ phase: 'error', error: 'signature refused', why: '시계가 맞는지 확인하세요.' })
    expect(loadOf(failed(refused, 'a', 2, 'timeout'), 'a')).toEqual({ phase: 'error', error: 'timeout' })
  })

  it('that failed shows it is asked again only when the operator asked for it', () => {
    const none = failed(asking({}, 'a'), 'a', 1, 'no answer')
    expect(loadOf(asking(none, 'a'), 'a')).toMatchObject({ phase: 'error' })
    expect(loadOf(asking(none, 'a', true), 'a')).toEqual({ phase: 'loading' })
    // An answer that is there is not taken off the page by asking again.
    expect(shown(asking(answered({}, 'a', 1, report(['x']), AT), 'a', true))).toEqual({ problems: ['x'], aside: [] })
  })

  it('never gives way to one asked before it', () => {
    const second = answered({}, 'a', 2, report(['new']), AT)
    expect(shown(answered(second, 'a', 1, report(['old']), AT))).toEqual({ problems: ['new'], aside: [] })
    expect(loadOf(failed(second, 'a', 1, 'late'), 'a')).not.toHaveProperty('refreshError')
  })

  // A server keeps its answer ready for ten seconds, and a slow one takes
  // some to come: told by when each arrived, two things that began together
  // on two servers would change places with every refresh.
  it('says how far the server\'s clock is from this one by the answer that was quickest', () => {
    const sent = (seconds: number) => report([], { now: new Date(AT + seconds * 1000).toISOString() })
    const lagOf = (answers: Answers) => { const load = loadOf(answers, 'a'); return load?.phase === 'ready' ? load.lag : null }
    const first = answered({}, 'a', 1, sent(0), AT + 3_000)
    expect(lagOf(first)).toBe(3_000)
    const quick = answered(first, 'a', 2, sent(30), AT + 30_200)
    expect(lagOf(quick)).toBe(200)
    const kept = answered(quick, 'a', 3, sent(60), AT + 69_000)
    expect(lagOf(kept)).toBe(200)
    // Set right by an hour in between: what it was before says nothing now.
    expect(lagOf(answered(kept, 'a', 4, sent(-3600 + 90), AT + 90_100))).toBe(3_600_100)
    expect(lagOf(answered({}, 'a', 1, report([], { now: 'soon' }), AT))).toBe(0)
  })

  it('leaves the other servers as they were', () => {
    const both = answered(answered({}, 'a', 1, report(['x']), AT), 'b', 2, report(['y']), AT)
    expect(shown(failed(both, 'b', 3, 'no answer'))).toEqual({ problems: ['x'], aside: [] })
  })
})

describe('an item put aside', () => {
  const two = answered({}, 'a', 1, report(['x', 'y']), AT)
  // 3: the server has taken it, and answers with what is left.
  const done = answered(settled(leaving(two, 'a', 'x'), 'a', 'x'), 'a', 3, report(['y'], { dismissed: [item('x')] }), AT)

  it('is off the list at once, among what was put aside', () => {
    expect(shown(leaving(two, 'a', 'x'))).toEqual({ problems: ['y'], aside: ['x'] })
    const suggested = answered({}, 'a', 1, report([], { suggestions: [item('s')] }), AT)
    expect(loadOf(leaving(suggested, 'a', 's'), 'a')).toMatchObject({ report: { suggestions: [], dismissed: [{ id: 's' }] } })
  })

  it('does not come back with an answer that was under way, landing before the server has taken it', () => {
    const refreshed = answered(leaving(two, 'a', 'x'), 'a', 2, report(['x', 'y', 'z']), AT)
    expect(shown(refreshed)).toEqual({ problems: ['y', 'z'], aside: ['x'] })
  })

  it('nor with one landing after', () => {
    expect(shown(done)).toEqual({ problems: ['y'], aside: ['x'] })
    expect(shown(answered(done, 'a', 2, report(['x', 'y']), AT))).toEqual({ problems: ['y'], aside: ['x'] })
  })

  it('nor with the answer to another one, pressed before it', () => {
    const pressed = leaving(leaving(two, 'a', 'x'), 'a', 'y')
    const first = answered(settled(pressed, 'a', 'x'), 'a', 3, report(['y'], { dismissed: [item('x')] }), AT)
    expect(shown(first)).toEqual({ problems: [], aside: ['x', 'y'] })
  })

  it('is back when the server would not take it', () => {
    expect(shown(settled(leaving(two, 'a', 'x'), 'a', 'x'))).toEqual({ problems: ['x', 'y'], aside: [] })
  })

  it('is back when it is restored, and an answer from before that does not take it off again', () => {
    const restored = answered(done, 'a', 5, report(['x', 'y']), AT)
    expect(shown(restored)).toEqual({ problems: ['x', 'y'], aside: [] })
    expect(shown(answered(restored, 'a', 4, report(['y'], { dismissed: [item('x')] }), AT))).toEqual({ problems: ['x', 'y'], aside: [] })
  })
})

// Daily backups turned on from the page: the server keeps an answer ready for
// ten seconds, and the next one still recommended what had just been done.
describe('an item seen to from here', () => {
  const suggests = (...ids: string[]) => report([], { suggestions: ids.map((id) => item(id, { kind: 'no_backup', level: 'notice' })) })
  const suggested = (answers: Answers) => {
    const load = loadOf(answers, 'a')
    return load?.phase === 'ready' ? [...load.report.suggestions, ...load.report.dismissed].map((i) => i.id) : null
  }
  const done = seenTo(answered({}, 'a', 1, suggests('s', 'other'), AT), 'a', 's', AT + 1_000)

  it('is off the page at once, and not among what was put aside', () => {
    expect(suggested(done)).toEqual(['other'])
  })

  it('does not come back with an answer the server may have kept from before', () => {
    expect(suggested(answered(done, 'a', 2, suggests('s', 'other'), AT + 10_900))).toEqual(['other'])
  })

  it('is back when the server still says so after that', () => {
    expect(suggested(answered(done, 'a', 2, suggests('s', 'other'), AT + 11_000))).toEqual(['s', 'other'])
  })
})

// Two lines pressed one after the other, or one put aside and taken back at
// once: sent together, the server could take the second first.
describe('what is done to one server', () => {
  const later = () => {
    let end!: () => void
    let fail!: () => void
    const promise = new Promise<string>((resolve, reject) => { end = () => resolve('done'); fail = () => reject(new Error('refused')) })
    return { promise, end, fail }
  }

  it('is sent one at a time, in the order it was pressed; another server does not wait', async () => {
    const inTurn = createTurns()
    const sent: string[] = []
    const first = later()
    const send = (name: string, answer = Promise.resolve('done')) => () => { sent.push(name); return answer }
    const one = inTurn('a', send('a1', first.promise))
    const two = inTurn('a', send('a2'))
    await inTurn('b', send('b1'))
    expect(sent).toEqual(['a1', 'b1'])
    first.end()
    expect(await Promise.all([one, two])).toEqual(['done', 'done'])
    expect(sent).toEqual(['a1', 'b1', 'a2'])
  })

  it('that was refused says so to whoever asked, and holds nothing back', async () => {
    const inTurn = createTurns()
    const first = later()
    const one = inTurn('a', () => first.promise)
    const two = inTurn('a', () => Promise.resolve('next'))
    first.fail()
    await expect(one).rejects.toThrow('refused')
    expect(await two).toBe('next')
  })
})

describe('the servers of the cluster', () => {
  const node = (id: string, over: Partial<ClusterNode> = {}): ClusterNode => ({
    id, name: id, api_address: '', grpc_address: '', kind: 'manager', role: 'voter', status: 'online', joined_at: '', last_seen: '2026-12-24T12:50:00Z', ...over,
  })
  const metrics = (id: string): ClusterNodeMetrics => ({ node_id: id, cpu_percent: 12, memory_percent: 61, disk_percent: 1, container_count: 3, uptime_seconds: 0, version: '0.109.0', timestamp: 0 })
  const good: AttentionLoad = { phase: 'ready', report: report([]), at: AT, lag: 0 }
  const bad: AttentionLoad = { phase: 'error', error: 'no answer' }
  const loads = (of: Record<string, AttentionLoad>) => (id: string) => of[id]
  const none = () => undefined

  // The leader changes with every update, and the rows would change places.
  it('are the managers, then the agents, by name, whoever leads', () => {
    const nodes = [node('web', { kind: 'agent', role: '' }), node('beta'), node('db', { kind: 'agent', role: '' }), node('alpha')]
    expect(fleetServers(nodes, [], none, () => false).map((s) => s.id)).toEqual(['alpha', 'beta', 'db', 'web'])
  })

  it('have numbers only while they are online: the last ones of a dead server stay in the list', () => {
    const [on, off, silent] = fleetServers(
      [node('a'), node('b', { status: 'offline' }), node('c', { silent_since: '2026-12-24T12:50:00Z' })], [metrics('a'), metrics('b'), metrics('c')], none, () => false,
    )
    expect(on.metrics?.cpu_percent).toBe(12)
    expect([off.metrics, silent.metrics]).toEqual([undefined, undefined])
  })

  it('that the leader hears nothing from are said to be so at once, since when, and whether that was put aside', () => {
    const at = '2026-12-24T12:50:00Z'
    const nodes = [node('a', { silent_since: at }), node('b', { silent_since: at, silent_dismissed: true }), node('c', { silent_since: at }), node('d')]
    expect(fleetServers(nodes, [], none, (id) => id === 'c').map((s) => s.silent)).toEqual([
      { since: at, dismissed: false }, { since: at, dismissed: true }, { since: at, dismissed: true }, undefined,
    ])
  })

  // For the first half minute of a new leader every other server is
  // "offline" by its status: it has not heard from them yet.
  it('that are only marked offline are believed to be when they do not answer here either', () => {
    const nodes = [node('a', { status: 'offline' }), node('b', { status: 'offline' }), node('c', { status: 'offline' })]
    const silent = fleetServers(nodes, [], loads({ a: bad, b: good, c: { phase: 'loading' } }), () => false).map((s) => s.silent)
    // b answered: attention.ts draws no line for it, whatever is said here.
    expect(silent).toEqual([{ since: '2026-12-24T12:50:00Z', dismissed: false }, { since: '2026-12-24T12:50:00Z', dismissed: false }, undefined])
  })

  it('that are joining are marked: there is nothing to ask them yet', () => {
    expect(fleetServers([node('a'), node('b', { status: 'joining' })], [], none, () => false).map((s) => !!s.joining)).toEqual([false, true])
  })
})
