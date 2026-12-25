import { expect, type APIRequestContext, type Page } from '@playwright/test'

// Shared auth helper for the e2e suite.
//
// Credentials: every spec reads PW_USER / PW_PASS, defaulting to the CI seed
// account (admin / TestPass123!) created via POST /api/v1/auth/setup.
// NOTE: the account must have NO TOTP enrolled — login() posts username +
// password only and cannot answer a 2FA challenge.
//
// CSRF: since 2026-05-15 the panel enforces double-submit CSRF on every
// non-GET request that carries any sfpanel cookie. Playwright's request
// contexts keep a cookie jar, so the Set-Cookie pair minted by /auth/login
// rides along on every later call — which means Bearer-only POSTs 403 unless
// they ALSO echo the sfpanel_csrf cookie via X-CSRF-Token. login() captures
// the cookie from the jar and bakes the echo into `headers`.

export const PW_USER = process.env.PW_USER || 'admin'
export const PW_PASS = process.env.PW_PASS || 'TestPass123!'

const CSRF_COOKIE = 'sfpanel_csrf'
const CSRF_HEADER = 'X-CSRF-Token'

export interface AuthSession {
  token: string
  csrf: string
  /** Bearer + Content-Type + X-CSRF-Token — safe for both GET and non-GET calls. */
  headers: Record<string, string>
}

export interface LoginOptions {
  /** Absolute panel URL. Omit to use the request context's configured baseURL. */
  baseURL?: string
  username?: string
  password?: string
}

// The tab is left and come back to, which is when a page that reads itself on a
// timer (useVisibleInterval, usePolledResource) reads again at once.
export async function comeBack(page: Page): Promise<void> {
  await page.evaluate(() => {
    for (const hidden of [true, false]) {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
      document.dispatchEvent(new Event('visibilitychange'))
    }
  })
}

// What the page asked for has been answered and drawn: no request more for half
// a second. A page that breaks on an answer shows its name first, and a test
// that looks only then calls it drawn. `asked` counts the requests.
export async function settled(asked: () => number): Promise<void> {
  let before = -1
  await expect.poll(() => {
    const quiet = asked() === before
    before = asked()
    return quiet
  }, { intervals: [500] }).toBe(true)
}

// What a page can do besides its one main action is behind the ⋯ in its head.
export async function moreAction(page: Page, name: string): Promise<void> {
  await page.getByRole('button', { name: /^(More actions|다른 동작)$/ }).click()
  await page.getByRole('menuitem', { name, exact: true }).click()
}

// Logs in via POST /api/v1/auth/login and returns the access token plus
// headers carrying the CSRF double-submit echo. The login response's
// Set-Cookie lands in `request`'s cookie jar automatically.
export async function login(request: APIRequestContext, opts: LoginOptions = {}): Promise<AuthSession> {
  const base = opts.baseURL ?? ''
  const res = await request.post(`${base}/api/v1/auth/login`, {
    headers: { 'Content-Type': 'application/json' },
    data: { username: opts.username ?? PW_USER, password: opts.password ?? PW_PASS },
  })
  const json = await res.json()
  expect(json.success, `login failed: ${JSON.stringify(json)}`).toBe(true)
  const token = json.data.token as string
  const csrf = await csrfCookieValue(request, base)
  const headers: Record<string, string> = {
    Authorization: `Bearer ${token}`,
    'Content-Type': 'application/json',
  }
  // No cookie means refresh-token issuance failed server-side; the Bearer-
  // with-zero-cookies CSRF bypass applies then, so omitting the echo is fine.
  if (csrf) headers[CSRF_HEADER] = csrf
  return { token, csrf, headers }
}

// Reads the current sfpanel_csrf value from the context's cookie jar,
// scoped to the target host when one is given. Cookies ignore ports, so
// two panels on the same hostname (multi-port lab setups) overwrite each
// other's cookie — log in against the node you're about to POST to last.
async function csrfCookieValue(request: APIRequestContext, base: string): Promise<string> {
  const { cookies } = await request.storageState()
  let host: string | null = null
  if (base) {
    try {
      host = new URL(base).hostname
    } catch {
      host = null
    }
  }
  const match = cookies.find(
    (c) => c.name === CSRF_COOKIE && (!host || c.domain.replace(/^\./, '') === host),
  )
  return match?.value ?? ''
}

/**
 * Lets a page see the app at an https address, as a panel with its own
 * certificate or one behind a proxy is seen: the files come from the server
 * under test. Before any other route, since the last one set is asked first.
 * Returns the origin to open.
 */
export async function servedOverHttps(page: Page, baseURL: string): Promise<string> {
  const origin = 'https://panel.example.com'
  await page.route(`${origin}/**`, async (route) => {
    const response = await route.fetch({ url: route.request().url().replace(origin, new URL(baseURL).origin), maxRetries: 3 })
    await route.fulfill({ response })
  })
  return origin
}
