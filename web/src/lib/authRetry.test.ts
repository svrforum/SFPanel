import { afterEach, beforeEach, expect, it, vi } from 'vitest'

// Same harness as taskApi.test.ts: the client is a module singleton reading
// storage in its constructor, and vitest runs in node with no DOM.
function memoryStorage(): Storage {
  const map = new Map<string, string>()
  return {
    get length() {
      return map.size
    },
    clear: () => map.clear(),
    getItem: (key: string) => map.get(key) ?? null,
    key: (index: number) => Array.from(map.keys())[index] ?? null,
    removeItem: (key: string) => void map.delete(key),
    setItem: (key: string, value: string) => void map.set(key, value),
  }
}

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const expired = () => answer(401, { success: false, error: { code: 'INVALID_TOKEN', message: 'Invalid or expired token' } })

let calls: string[]
let api: typeof import('./api').api

// A server whose access token has expired: every authenticated call is refused
// until /auth/refresh has handed out the next one.
function expiredServer(fresh: Record<string, () => Response>) {
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit = {}) => {
    const path = new URL(url, 'https://panel.example.com').pathname.replace('/api/v1', '')
    const bearer = (init.headers as Record<string, string>)?.Authorization
    calls.push(`${init.method ?? 'GET'} ${path} ${bearer ?? ''}`.trim())
    if (path === '/auth/refresh') return answer(200, { success: true, data: { token: 'next', refresh_token: 'r2' } })
    if (bearer !== 'Bearer next') return expired()
    return fresh[path]()
  }))
}

beforeEach(async () => {
  calls = []
  vi.resetModules()
  vi.stubGlobal('localStorage', memoryStorage())
  vi.stubGlobal('sessionStorage', memoryStorage())
  vi.stubGlobal('document', { cookie: '' })
  vi.stubGlobal('window', { location: { protocol: 'https:', host: 'panel.example.com', href: '' } })
  api = (await import('./api')).api
  api.setTokenPair('stale', 'r1')
})
afterEach(() => {
  vi.unstubAllGlobals()
})

it('mints the socket ticket again once the expired token is refreshed', async () => {
  expiredServer({ '/auth/ws-ticket': () => answer(200, { success: true, data: { ticket: 'T1' } }) })
  const url = new URL(await api.buildWsUrl('/ws/metrics'))
  expect(url.searchParams.get('ticket')).toBe('T1')
  expect(url.searchParams.has('token')).toBe(false)
})

it('never puts the access token in a socket address, whatever the ticket call answers', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch') }))
  expect(await api.buildWsUrl('/ws/metrics')).not.toContain('stale')
})

it('logs out on the server even when the access token has expired', async () => {
  expiredServer({ '/auth/logout': () => answer(200, { success: true, data: null }) })
  await api.logout()
  expect(calls).toContain('POST /auth/logout Bearer next')
})

// The drafts of a session hang on this. They hung on the token, and were gone
// once it was renewed.
it('tells of a session that was signed out of, not of one renewed or ended by the server', async () => {
  const ended = vi.fn()
  api.onSignOut(ended)
  expiredServer({ '/system/overview': () => answer(200, { success: true, data: {} }) })
  await api.request('/system/overview')
  expect(api.getToken()).toBe('next')
  expect(ended).not.toHaveBeenCalled()

  // The server knows no such session any more: the page goes to the login form,
  // and what was being written in it is not let go of first.
  vi.stubGlobal('fetch', vi.fn(async () => expired()))
  await expect(api.request('/system/overview')).rejects.toThrow()
  expect(api.getToken()).toBeNull()
  expect(window.location.href).toBe('/login')
  expect(ended).not.toHaveBeenCalled()

  api.clearToken()
  expect(ended).toHaveBeenCalledTimes(1)
})

// The server ends the work of a request whose page has gone: a page that
// reloads itself for a new version must not do it in the middle of one.
it('holds the page while a write is waited for, and not for a read', async () => {
  const { isHeld } = await import('./pageHold')
  const answers: (() => void)[] = []
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((resolve) => { answers.push(() => resolve(answer(200, { success: true, data: {} }))) })))
  const read = api.request('/system/overview')
  expect(isHeld()).toBe(false)
  const write = api.request('/docker/containers/web/restart', { method: 'POST' })
  expect(isHeld()).toBe(true)
  for (const now of answers) now()
  await Promise.all([read, write])
  expect(isHeld()).toBe(false)
})

it('leaves a wrong password as what it is: no refresh, no logout', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    calls.push(url)
    return answer(401, { success: false, error: { code: 'INVALID_PASSWORD', message: 'Current password is incorrect' } })
  }))
  await expect(api.request('/auth/change-password', { method: 'POST' })).rejects.toMatchObject({ code: 'INVALID_PASSWORD' })
  expect(calls).toHaveLength(1)
  expect(api.getToken()).toBe('stale')
})

// Two tabs share the refresh cookie. Woken together after the token ran out,
// both sent it at once; the server takes a second use for theft and ends the
// session of both.
it('refreshes one tab at a time', async () => {
  let queue: Promise<unknown> = Promise.resolve()
  vi.stubGlobal('navigator', {
    locks: {
      request: (_name: string, _opts: unknown, run: () => Promise<unknown>) => {
        const mine = queue.then(run)
        queue = mine.catch(() => {})
        return mine
      },
    },
  })
  let cookie = 1
  const spent = new Set<number>()
  let revoked = false
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit = {}) => {
    if (url.endsWith('/auth/refresh')) {
      const sent = cookie // as the browser attaches it, when the request leaves
      await new Promise((done) => setTimeout(done, 20))
      if (spent.has(sent)) revoked = true
      if (revoked) return answer(401, { success: false, error: { code: 'INVALID_TOKEN' } })
      spent.add(sent)
      cookie++
      return answer(200, { success: true, data: { token: `t${cookie}`, refresh_token: `r${cookie}` } })
    }
    return (init.headers as Record<string, string>)?.Authorization === 'Bearer stale' ? expired() : answer(200, { success: true, data: 'ok' })
  }))
  vi.resetModules()
  const other = (await import('./api')).api
  other.setTokenPair('stale', 'r1')
  expect(await Promise.all([api.request('/system/info'), other.request('/system/info')])).toEqual(['ok', 'ok'])
  expect(revoked).toBe(false)
})
