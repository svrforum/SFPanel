import { test, expect, type Page } from '@playwright/test'

// The Android app drew its feature sheet from a list of its own and titled
// itself with the saved connection's name: a manager's name while the pages
// acted on an agent, and a menu that did not match the panel's. The page now
// publishes the server it acts on and its menu on window.__sfpanel, which the
// app reads, and says on window when the server changes. Mocked API: managers
// m-1 (attached, leader) and m-2, agents agent-1 and agent-2; the node list
// answers late, as a leader does.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

interface Bridge {
  v: number
  server: { name: string; role: 'manager' | 'agent' | null; attached: boolean } | null
  nav: { group: string; title: string; items: { label: string; path: string; tabs: { label: string; path: string }[] }[] }[]
}

declare global {
  interface Window {
    __sfpanel?: Bridge
    __seen?: (string | undefined)[]
    __titles?: { title: string; published: boolean; server: string | null }[]
    /** Each history entry the page wrote, as the address it left. */
    __urls?: string[]
    /** Called with each page the app of 0.3.0 opens by itself. */
    __appOpens?: (path: string) => void
  }
}

const base = { role: 'voter', status: 'online', joined_at: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z' }
const nodes = [
  { ...base, id: 'm-1', name: 'm-1', kind: 'manager', api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629' },
  { ...base, id: 'm-2', name: 'm-2', kind: 'manager', api_address: '192.0.2.2:3628', grpc_address: '192.0.2.2:3629' },
  { ...base, id: 'agent-1', name: 'agent-1', kind: 'agent', role: '', api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629' },
  { ...base, id: 'agent-2', name: 'agent-2', kind: 'agent', role: '', status: 'offline', api_address: '198.51.100.2:3628', grpc_address: '198.51.100.2:3629' },
]

interface MockOptions {
  /** A single server: cluster status says not enabled. */
  standalone?: boolean
  /** The interface language the page starts in. */
  language?: string
  /** A browser without a session: its refresh is refused, and the form signs in. */
  signedOut?: boolean
  /** A new panel: no account yet, and the first one can be made from here. */
  firstRun?: boolean
}

async function mock(page: Page, opts: MockOptions = {}) {
  const requests: string[] = []
  let account = !opts.firstRun
  await page.addInitScript(([language, signedOut]) => {
    if (!signedOut) sessionStorage.setItem('token', 'fixture-token')
    if (sessionStorage.getItem('fixture-seeded')) return
    sessionStorage.setItem('fixture-seeded', '1')
    localStorage.setItem('sfpanel_language', language as string)
  }, [opts.language ?? 'en', !!(opts.signedOut || opts.firstRun)] as const)
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    const node = url.searchParams.get('node') ?? 'm-1'
    requests.push(path + url.search)
    let data: unknown = {}
    if (path === '/auth/refresh') {
      await route.fulfill({ status: 401, json: { success: false, error: { code: 'INVALID_TOKEN', message: 'Invalid refresh token' } } })
      return
    }
    if (path === '/auth/login') data = { token: 'fixture-token' }
    else if (path === '/auth/setup') {
      account = true
      data = { token: 'fixture-token' }
    }
    else if (path === '/auth/setup-status') data = { setup_required: !account, setup_allowed_from_here: true }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = opts.standalone
      ? { enabled: false }
      : { enabled: true, name: 'lab', node_count: 4, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/nodes') {
      await new Promise((resolve) => setTimeout(resolve, 600))
      data = { nodes, local_id: 'm-1', is_leader: true }
    }
    else if (path === '/cluster/overview') data = { name: 'lab', node_count: 4, leader_id: 'm-1', nodes, metrics: [] }
    else if (path === '/cluster/events') data = { events: [] }
    else if (path === '/system/overview') data = {
      version: '0.94.0',
      host: { hostname: `${node}-host`, os: 'linux', platform: 'debian', platform_version: '13', kernel: '6.12', uptime: 3600, num_cpu: 4 },
      metrics: { cpu: 12, mem_percent: 25, disk_percent: 30 }, metrics_history: [],
    }
    else if (path === '/system/services') data = { services: [], total: 0 }
    else if (path === '/docker/compose' || path === '/docker/containers') data = []
    else if (path === '/alerts/history') data = { items: [], total: 0 }
    else if (path === '/alerts/channels' || path === '/alerts/rules') data = []
    else if (path === '/ai/sessions') data = []
    else if (path === '/terminal/info') data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (path === '/terminal/sessions') data = { sessions: [] }
    else if (/batch|history|events|metrics/.test(path)) data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return requests
}

const bridge = (page: Page) => page.evaluate(() => window.__sfpanel)
// The groups in the order the app draws them: Home, the server's daily pages, its others, all servers, settings.
const [HOME, MANAGE, FLEET] = [0, 2, 3]
const systemLabel = async (page: Page) => (await bridge(page))?.nav[MANAGE]?.items.find((i) => i.path === '/services')?.label

test('a server page publishes its server and the menu', async ({ page }) => {
  await mock(page)
  await page.goto('/services?node=agent-1')
  await expect.poll(() => page.evaluate(() => window.__sfpanel?.server)).toEqual({ name: 'agent-1', role: 'agent', attached: false })
  const b = (await bridge(page))!
  expect(b.v).toBe(1)
  expect(b.nav.map((g) => g.title)).toEqual(['', 'agent-1', 'This server', 'All servers', ''])
  // First, and under no server's name: the app heads a group with its title, and one without gets no heading.
  expect(b.nav[HOME].items).toEqual([{ label: 'Home', path: '/home', tabs: [] }])
  expect(b.nav.flatMap((g) => g.items.map((i) => i.path)))
    .toEqual(['/home', '/terminal', '/docker', '/files', '/logs', '/dashboard', '/services', '/network', '/firewall', '/disk', '/cluster/running', '/cluster/nodes', '/cluster/tasks', '/map', '/agents', '/settings'])
  expect(b.nav[MANAGE].items.find((i) => i.path === '/services')!.tabs).toEqual([
    { label: 'Services', path: '/services' },
    { label: 'Processes', path: '/processes' },
    { label: 'Scheduled Tasks', path: '/cron' },
    { label: 'Packages', path: '/packages' },
    { label: 'Performance Tuning', path: '/tuning' },
  ])
  await expect(page).toHaveTitle(/agent-1/)
})

test('switching announces the new server once', async ({ page }) => {
  await page.addInitScript(() => {
    window.__seen = []
    addEventListener('sfpanel:server', (e) => window.__seen!.push((e as CustomEvent).detail?.name))
  })
  await mock(page)
  await page.goto('/services?node=agent-1')
  await expect.poll(() => page.evaluate(() => window.__seen!.at(-1))).toBe('agent-1')
  const n = await page.evaluate(() => window.__seen!.length)
  await page.locator('aside').getByRole('button', { name: /^Choose a server/ }).click()
  await page.getByRole('dialog', { name: 'Choose a server' }).getByRole('button', { name: /^m-1\b/ }).click()
  await expect(page).toHaveURL(/\/services\?node=m-1$/)
  await expect.poll(() => page.evaluate((n) => window.__seen!.slice(n), n)).toEqual(['m-1'])
  expect(await page.evaluate(() => window.__sfpanel!.server!.attached)).toBe(true)
  // The node list asks again on its own; the same server is not announced again.
  await page.evaluate(() => window.dispatchEvent(new Event('sfpanel:cluster-changed')))
  await page.waitForTimeout(1000)
  expect(await page.evaluate((n) => window.__seen!.slice(n), n)).toEqual(['m-1'])
})

// The app reads the bridge when the page renames its tab. A title set before
// the bridge it goes with sent the app to its own list on a first load, or
// kept the last server's name until the next move.
async function recordTitles(page: Page) {
  await page.addInitScript(() => {
    const own = Object.getOwnPropertyDescriptor(Document.prototype, 'title')!
    window.__titles = []
    Object.defineProperty(Document.prototype, 'title', {
      configurable: true,
      get() { return own.get!.call(this) },
      set(value: string) {
        window.__titles!.push({ title: value, published: window.__sfpanel !== undefined, server: window.__sfpanel?.server?.name ?? null })
        own.set!.call(this, value)
      },
    })
  })
}

test('the bridge goes with every title the page sets', async ({ page }) => {
  await recordTitles(page)
  await mock(page)
  await page.goto('/services?node=agent-1')
  await expect(page).toHaveTitle('Services · agent-1 · SFPanel')
  const titles = await page.evaluate(() => window.__titles!)
  expect(titles[0]).toMatchObject({ title: 'Services · SFPanel', published: true })
  // Every title that names the server finds the bridge naming it.
  const named = titles.filter((s) => s.title.includes('agent-1'))
  expect(named.length).toBeGreaterThan(0)
  expect(named.map((s) => s.server)).toEqual(named.map(() => 'agent-1'))
})

test('a single server\'s first title finds its menu', async ({ page }) => {
  await recordTitles(page)
  await mock(page, { standalone: true })
  await page.goto('/services')
  await expect(page).toHaveTitle('Services · SFPanel')
  const first = await page.evaluate(() => window.__titles![0])
  expect(first).toMatchObject({ title: 'Services · SFPanel', published: true })
})

test('a single server publishes no server', async ({ page }) => {
  await mock(page, { standalone: true })
  await page.goto('/services')
  await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
  const b = (await bridge(page))!
  expect(b.server).toBeNull()
  expect(b.nav.map((g) => g.title)).toEqual(['', '', 'This server', ''])
  expect(b.nav.flatMap((g) => g.items)).toHaveLength(13)
})

test('labels follow the interface language', async ({ page }) => {
  await mock(page, { language: 'ko' })
  await page.goto('/services?node=m-1')
  await expect.poll(async () => (await bridge(page))?.nav[FLEET]?.title).toBe('모든 서버')
  expect(await systemLabel(page)).toBe('시스템')
})

test('a language changed in settings relabels the menu', async ({ page }) => {
  await mock(page)
  await page.goto('/settings?tab=browser')
  // Everything else the menu is built from has come: the switch alone has to relabel it.
  // This tab is no one server's, so none is named; the menu is still headed by the chosen one.
  await expect.poll(async () => (await bridge(page))?.nav[1].title).toBe('m-1')
  expect((await bridge(page))!.server).toBeNull()
  expect(await systemLabel(page)).toBe('System')
  await page.getByRole('button', { name: '한국어', exact: true }).click()
  await expect.poll(() => systemLabel(page)).toBe('시스템')
  expect((await bridge(page))!.nav[FLEET].title).toBe('모든 서버')
})

test('signing out takes the menu down', async ({ page }) => {
  await mock(page)
  await page.goto('/services?node=agent-1')
  await expect.poll(() => page.evaluate(() => window.__sfpanel?.server?.name)).toBe('agent-1')
  await page.locator('aside').getByRole('button', { name: 'Logout' }).click()
  await expect(page.getByRole('button', { name: 'Sign In' })).toBeVisible()
  await expect.poll(() => page.evaluate(() => window.__sfpanel)).toBeUndefined()
})

// The app's own list before this one: a panel it is pointed at keeps opening every one of them.
const OLD_APP_PAGES = ['/dashboard', '/terminal', '/files', '/docker', '/appstore', '/services', '/processes', '/cron', '/logs', '/network', '/firewall', '/disk', '/packages', '/cluster', '/settings']

for (const standalone of [false, true]) {
  test(`every page the old app lists still opens${standalone ? ' on a single server' : ''}`, async ({ page }) => {
    await mock(page, { standalone })
    for (const p of OLD_APP_PAGES) {
      await page.goto(p)
      // The tab names the page once the shell has drawn it; an address no page claims says "Page not found".
      await expect(page).toHaveTitle(/ · SFPanel$/)
      await expect(page).not.toHaveTitle(/^Page not found/)
      await expect(page.getByRole('heading', { name: 'Page not found' })).toHaveCount(0)
    }
  })
}

// The apps already installed (0.1 to 0.3.0) learn that a sign-in has ended by
// one thing alone: the page's address is /dashboard. Then they open the start
// page their owner chose. A sign-in that leads anywhere else signs in all the
// same, and leaves the app waiting: the next dashboard opened in it, a server
// pressed on Home, is thrown to the start page. The panel cannot see it.
test.describe('signing in', () => {
  // What a WebView tells the app of: every entry the page writes, one by one.
  const recordHistory = (page: Page) => page.addInitScript(() => {
    const [push, replace] = [history.pushState.bind(history), history.replaceState.bind(history)]
    window.__urls = []
    history.pushState = (...args) => { push(...args); window.__urls!.push(`push ${location.pathname}${location.search}`) }
    history.replaceState = (...args) => { replace(...args); window.__urls!.push(`replace ${location.pathname}${location.search}`) }
  })

  // The rule of the published 0.3.0 (MainActivity.java there: 476-485, 854-858),
  // kept here by hand. The file in this tree is the next app's. Hands back the
  // pages it has opened by itself.
  async function installApp030(page: Page, startPath: string) {
    const opened: string[] = []
    await page.exposeFunction('__appOpens', (path: string) => { opened.push(path) })
    await page.addInitScript((start) => {
      let awaitingLogin = false
      const [push, replace] = [history.pushState.bind(history), history.replaceState.bind(history)]
      const navigate = (path: string) => {
        window.__appOpens!(path)
        history.pushState({}, '', path)
        window.dispatchEvent(new PopStateEvent('popstate'))
      }
      const doUpdateVisitedHistory = (url: string) => {
        const path = new URL(url).pathname
        if (path === '/login' || path === '/setup') awaitingLogin = true
        else if (awaitingLogin && path === '/dashboard') {
          awaitingLogin = false
          setTimeout(() => navigate(start))
        }
      }
      // The app hears of each a moment after the page made it.
      const heard = () => { const url = location.href; setTimeout(() => doUpdateVisitedHistory(url)) }
      history.pushState = (...args) => { push(...args); heard() }
      history.replaceState = (...args) => { replace(...args); heard() }
      heard()
    }, startPath)
    return opened
  }

  const signIn = async (page: Page) => {
    await page.getByLabel('Username').fill('admin')
    await page.getByLabel('Password').fill('fixture-password')
    await page.getByRole('button', { name: 'Sign In' }).click()
  }
  const lastWrites = (page: Page) => page.evaluate(() => window.__urls!.slice(-2))

  test('goes by way of the dashboard to Home, in one entry, and does not draw the dashboard', async ({ page }) => {
    await recordHistory(page)
    const requests = await mock(page, { signedOut: true })
    await page.goto('/login')
    const before = await page.evaluate(() => history.length)
    await signIn(page)
    await expect(page).toHaveTitle('Home · SFPanel')
    expect(await lastWrites(page)).toEqual(['push /dashboard', 'replace /home'])
    expect(await page.evaluate(() => history.length)).toBe(before + 1)
    // The dashboard's own reads, which no other page makes.
    expect(requests.filter((r) => /^\/system\/(processes|metrics-history)/.test(r))).toEqual([])
  })

  // On its way to the form for the first account, a new panel drew the sign-in
  // form: there is nothing to sign in to, and what was typed there was lost.
  test('for the first time, making the account, goes the same way, and never by the sign-in form', async ({ page }) => {
    await recordHistory(page)
    const requests = await mock(page, { firstRun: true, standalone: true })
    await page.goto('/')
    await page.getByLabel('Confirm Password').waitFor()
    expect(await page.evaluate(() => window.__urls!.filter((u) => u.includes('/login')))).toEqual([])
    expect(requests).not.toContain('/auth/refresh')
    await page.getByLabel('Password', { exact: true }).fill('fixture-password')
    await page.getByLabel('Confirm Password').fill('fixture-password')
    await page.getByRole('button', { name: 'Create Admin Account' }).click()
    await expect(page).toHaveTitle('Home · SFPanel')
    expect(await lastWrites(page)).toEqual(['push /dashboard', 'replace /home'])
  })

  test('in an installed app opens the start page its owner chose, once, and leaves a dashboard opened later alone', async ({ page }) => {
    const opened = await installApp030(page, '/terminal')
    await mock(page, { signedOut: true })
    await page.goto('/login')
    await signIn(page)
    await expect.poll(() => opened).toEqual(['/terminal'])
    await expect(page).toHaveTitle(/^Terminal · /)

    // Home from the app's sheet, then a server's dashboard, as pressing it on Home opens it.
    const move = (to: string) => page.evaluate((path) => { history.pushState({}, '', path); dispatchEvent(new PopStateEvent('popstate')) }, to)
    await move('/home')
    await expect(page).toHaveTitle('Home · SFPanel')
    await move('/dashboard?node=agent-1')
    await expect(page).toHaveTitle('Dashboard · agent-1 · SFPanel')
    await page.waitForTimeout(500)
    await expect(page).toHaveURL(/\/dashboard\?node=agent-1$/)
    expect(opened).toEqual(['/terminal'])
  })

  // A link in a message opens in a browser that may not be signed in.
  test('goes on to the address that asked for it, the whole of it', async ({ page }) => {
    const requests = await mock(page, { signedOut: true })
    await page.goto('/settings?tab=https&node=agent-1')
    // Not in the address, where a link from elsewhere could write it; kept over a reload of the form.
    await expect(page).toHaveURL(/\/login$/)
    await page.reload()
    await signIn(page)
    await expect(page).toHaveTitle('Settings · agent-1 · SFPanel')
    await expect(page).toHaveURL(/\/settings\?tab=https&node=agent-1$/)
    await expect(page.getByRole('tab', { name: 'HTTPS Certificate' })).toHaveAttribute('aria-selected', 'true')
    const asked = requests.filter((r) => r.startsWith('/system/tls'))
    expect(asked.length).toBeGreaterThan(0)
    expect(asked.filter((r) => !r.includes('node=agent-1'))).toEqual([])
  })

  test('after signing out leads Home, not back to the page left', async ({ page }) => {
    await mock(page)
    await page.goto('/services?node=agent-1')
    await page.locator('aside').getByRole('button', { name: 'Logout' }).click()
    await signIn(page)
    await expect(page).toHaveTitle('Home · SFPanel')
    await expect(page).toHaveURL(/\/home$/)
  })
})
