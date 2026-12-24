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

it('leaves a wrong password as what it is: no refresh, no logout', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    calls.push(url)
    return answer(401, { success: false, error: { code: 'INVALID_PASSWORD', message: 'Current password is incorrect' } })
  }))
  await expect(api.request('/auth/change-password', { method: 'POST' })).rejects.toMatchObject({ code: 'INVALID_PASSWORD' })
  expect(calls).toHaveLength(1)
  expect(api.getToken()).toBe('stale')
})
