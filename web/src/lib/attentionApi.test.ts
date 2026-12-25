import { afterEach, describe, expect, it, vi } from 'vitest'

// The calls behind Home and the alert connection. Two things go wrong here
// without a word: a call that names no server is answered by the one picked
// last, whatever page asked, and an answer without its lists (an older mock,
// a proxy) crashes the page that maps over them.
//
// Same harness as clusterRoutes.test.ts: the client is a module singleton
// reading storage in its constructor, and vitest runs in node with no DOM.

function memoryStorage(): Storage {
  const map = new Map<string, string>()
  return {
    get length() {
      return map.size
    },
    clear: () => map.clear(),
    getItem: (key: string) => map.get(key) ?? null,
    key: (index: number) => Array.from(map.keys())[index] ?? null,
    removeItem: (key: string) => { map.delete(key) },
    setItem: (key: string, value: string) => { map.set(key, value) },
  }
}

interface Call { method: string; url: string; body: unknown }
interface Answer { status?: number; body?: unknown }

const ok = (data: unknown): Answer => ({ status: 200, body: { success: true, data } })
const refused = (status: number, code: string): Answer => ({ status, body: { success: false, error: { code, message: code } } })

/** The client with node-b picked, and what it asked; `answer` is what every call gets. */
async function freshApi(answer: Answer | ((signal: AbortSignal) => Promise<Answer>) = ok({})) {
  const local = memoryStorage()
  local.setItem('sfpanel_current_node', 'node-b')
  vi.stubGlobal('sessionStorage', memoryStorage())
  vi.stubGlobal('localStorage', local)
  vi.stubGlobal('window', {})
  vi.stubGlobal('document', { cookie: '' })
  const calls: Call[] = []
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit) => {
    calls.push({ method: init.method ?? 'GET', url: String(input).replace('/api/v1', ''), body: init.body ? JSON.parse(String(init.body)) : undefined })
    const { status = 200, body } = typeof answer === 'function' ? await answer(init.signal!) : answer
    return { ok: status < 400, status, json: () => Promise.resolve(body), clone() { return this } } as unknown as Response
  })
  vi.resetModules()
  const { api } = await import('./api')
  return { api, calls }
}

/** A server that never answers: as with the browser's own fetch, the call ends when its signal does, at once for one that has. */
const silent = (signal: AbortSignal) => new Promise<Answer>((_, reject) => {
  const end = () => reject(new DOMException('aborted', 'AbortError'))
  if (signal.aborted) end()
  else signal.addEventListener('abort', end)
})

const report = {
  now: '2026-12-24T13:00:00Z',
  problems: [{ id: 'p1', kind: 'disk_full', subject: '/data', since: '2026-12-24T12:00:00Z', level: 'problem', data: { percent: 91 } }],
  suggestions: [], dismissed: [], sessions: [], working: 2, guessing: 1, muted: [], disk: { mount: '/data', percent: 91 }, unread: ['raid'],
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('what a server says needs the operator', () => {
  it('is asked of the server named, not of the one picked last', async () => {
    const { api, calls } = await freshApi(ok(report))
    expect(await api.getAttention('node-c')).toEqual(report)
    expect(calls).toEqual([{ method: 'GET', url: '/system/attention?node=node-c', body: undefined }])
  })

  it('reads as nothing to say where the answer leaves a list out', async () => {
    const { api } = await freshApi(ok({ problems: null, disk: { mount: '/', percent: 40 } }))
    const { now, ...rest } = (await api.getAttention('node-c'))!
    expect(rest).toEqual({
      problems: [], suggestions: [], dismissed: [], sessions: [], muted: [], unread: [], working: 0, guessing: 0, disk: { mount: '/', percent: 40 },
    })
    expect(Number.isNaN(Date.parse(now))).toBe(false)
  })

  // One server's answer is drawn beside all the others': one out of shape, from
  // another version or from an agent gone wrong, must not take the page down.
  it('is read for what can be read of it', async () => {
    const { api } = await freshApi(ok({ now: report.now, problems: [null, 'x', { id: 'p1', kind: 'disk_full', subject: '/', since: report.now, level: 'problem' }], suggestions: 'none', sessions: {}, unread: [null, 'raid'] }))
    expect(await api.getAttention('node-c')).toMatchObject({
      problems: [{ id: 'p1', kind: 'disk_full', data: {} }], suggestions: [], sessions: [], unread: ['raid'],
    })
  })

  it('is null from a server older than the route, and an error from one that could not answer', async () => {
    expect(await (await freshApi(refused(404, 'NOT_FOUND'))).api.getAttention('node-c')).toBeNull()
    await expect((await freshApi(refused(502, 'CLUSTER_NODE_UNREACHABLE'))).api.getAttention('node-c'))
      .rejects.toMatchObject({ status: 502, code: 'CLUSTER_NODE_UNREACHABLE' })
  })

  it('is given up after ten seconds, a third of what other calls wait', async () => {
    vi.useFakeTimers()
    const { api } = await freshApi(silent)
    const settled = vi.fn()
    api.getAttention('node-c').then(settled, settled)
    await vi.advanceTimersByTimeAsync(9_900)
    expect(settled).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(200)
    expect(settled).toHaveBeenCalledTimes(1)
  })

  // Over plain HTTP a browser keeps six connections to the panel. Servers
  // that do not answer held them for ten seconds after the operator had gone
  // on to a session, whose own calls waited behind.
  it('is let go when the page that asked is left', async () => {
    const { api } = await freshApi(silent)
    const page = new AbortController()
    const asked = api.getAttention('node-c', page.signal)
    const settled = asked.then(() => 'answered', () => 'let go')
    page.abort()
    expect(await settled).toBe('let go')
  })

  it('is let go at once when the page had been left before it was sent', async () => {
    const { api } = await freshApi(silent)
    await expect(api.getAttention('node-c', AbortSignal.abort())).rejects.toThrow()
  })
})

describe('putting an item aside', () => {
  it('is sent to the server the item came from, and answers with its fresh report', async () => {
    const { api, calls } = await freshApi(ok({ now: report.now, dismissed: report.problems }))
    const after = await api.dismissAttention('p1', 'node-c')
    expect(after.problems).toEqual([])
    expect(after.dismissed.map((i) => i.id)).toEqual(['p1'])
    await api.dismissAttention('p1', 'node-c', true)
    expect(calls).toEqual([
      { method: 'POST', url: '/system/attention/dismiss?node=node-c', body: { id: 'p1' } },
      { method: 'POST', url: '/system/attention/dismiss?node=node-c', body: { id: 'p1', always: true } },
    ])
  })

  it('is taken back by its id, or by name for one hidden for good', async () => {
    const { api, calls } = await freshApi(ok(report))
    await api.restoreAttention('p1', 'node-c')
    await api.restoreAttention({ kind: 'container_failed', subject: 'nightly-backup' }, 'node-c')
    expect(calls).toEqual([
      { method: 'POST', url: '/system/attention/restore?node=node-c', body: { id: 'p1' } },
      { method: 'POST', url: '/system/attention/restore?node=node-c', body: { kind: 'container_failed', subject: 'nightly-backup' } },
    ])
  })

  // A server that is off cannot be told: the leader keeps it, and a cluster
  // route sent with ?node= is refused by an agent.
  it('is told to the cluster for a server that is off', async () => {
    const { api, calls } = await freshApi(ok(null))
    await api.dismissOffline('a/1')
    await api.restoreOffline('a/1')
    expect(calls).toEqual([
      { method: 'POST', url: '/cluster/nodes/a%2F1/dismiss-offline', body: undefined },
      { method: 'DELETE', url: '/cluster/nodes/a%2F1/dismiss-offline', body: undefined },
    ])
  })
})

// Home turns daily backups on for every server that has none, whichever server
// the panel is on.
describe('turning daily backups on', () => {
  it('is told to the server named, and to the one picked when none is', async () => {
    const { api, calls } = await freshApi(ok({ message: 'saved' }))
    const daily = { enabled: true, interval_hours: 24, retention: 7 }
    await api.updateBackupSchedule(daily, 'node-c')
    await api.updateBackupSchedule(daily)
    expect(calls).toEqual([
      { method: 'PUT', url: '/system/backup/schedule?node=node-c', body: daily },
      { method: 'PUT', url: '/system/backup/schedule?node=node-b', body: daily },
    ])
  })
})

describe('the alert connection', () => {
  it('is the attached manager\'s to answer, whatever server is picked', async () => {
    const { api, calls } = await freshApi(ok({ connected: false, managers: 3, sender: 'alpha-node' }))
    const body = { kind: 'telegram' as const, bot_token: 'fixture', chat_id: '1', chat_title: 'Servers', url: '', base_url: 'https://panel.example.com', lang: 'ko' as const, off: ['updates'], done_after_min: 10 as const }
    expect(await api.getAlertConnection()).toEqual({ connected: false, managers: 3, sender: 'alpha-node' })
    await api.putAlertConnection(body)
    await api.patchAlertConnection({ done_after_min: 30 })
    await api.testAlertConnection()
    await api.findTelegramChats('fixture')
    await api.deleteAlertConnection()
    expect(calls).toEqual([
      { method: 'GET', url: '/alerts/connection', body: undefined },
      { method: 'PUT', url: '/alerts/connection', body },
      { method: 'PATCH', url: '/alerts/connection', body: { done_after_min: 30 } },
      { method: 'POST', url: '/alerts/connection/test', body: undefined },
      { method: 'POST', url: '/alerts/connection/telegram', body: { bot_token: 'fixture' } },
      { method: 'DELETE', url: '/alerts/connection', body: undefined },
    ])
  })
})
