import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'

// How much of the window the terminal gets, on each kind of device. REST and
// WebSocket are fixtures: nothing here reaches a host shell.

const session = { id: 'abcdef123456', title: 'Screen test', tool: 'shell', run_as: 'tester', cwd: '/srv/app', state: 'shell', persistence: 'service', attached: true, created_at: '2026-01-01T00:00:00Z' }

// A cluster of one manager, m-1, which this panel runs on, and one agent.
const base = { role: 'voter', status: 'online', joined_at: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z' }
const nodes = [
  { ...base, id: 'm-1', name: 'm-1', kind: 'manager', api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629' },
  { ...base, id: 'agent-1', name: 'agent-1', kind: 'agent', role: '', api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629' },
]

async function openTerminal(page: Page, path = '/terminal', onSocket?: (socket: WebSocketRoute) => void, sessions = [session], { cluster = false } = {}) {
  const resizes: { cols: number; rows: number }[] = []
  // Each API path with its query, as asked.
  const requests: string[] = []
  // What reached the session as input.
  const input: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    requests.push(url.pathname.replace('/api/v1', '') + url.search)
    let data: unknown = {}
    if (url.pathname.endsWith('/auth/setup-status')) data = { setup_required: false }
    else if (url.pathname.endsWith('/auth/ws-ticket')) data = { ticket: 'fixture-ticket' }
    else if (url.pathname.endsWith('/cluster/status')) data = cluster
      ? { enabled: true, name: 'lab', node_count: 2, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
      : { enabled: false }
    else if (url.pathname.endsWith('/cluster/nodes')) data = { nodes, local_id: 'm-1', is_leader: true }
    else if (url.pathname.endsWith('/cluster/overview')) data = { name: 'lab', node_count: 2, leader_id: 'm-1', nodes, metrics: [] }
    else if (url.pathname.endsWith('/system/overview')) data = { version: 'test' }
    else if (url.pathname.endsWith('/ai/sessions')) data = sessions
    else if (url.pathname.endsWith('/ai/tools')) data = { tmux: { installed: true, supported: true, version: '3.4', min_version: '3.2' }, systemd_run: true, accounts: ['tester'], panel_account: 'tester', account: 'tester', tools: {} }
    else if (url.pathname.endsWith('/terminal/info')) data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (url.pathname.endsWith('/terminal/sessions')) data = { sessions: [] }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, socket => {
    onSocket?.(socket)
    socket.onMessage(message => {
      const value = typeof message === 'string' ? message : message.toString('utf8')
      if (value.startsWith('{')) {
        const m = JSON.parse(value)
        if (m.type === 'resize') resizes.push({ cols: m.cols, rows: m.rows })
      } else input.push(value)
    })
  })
  await page.goto(path)
  const terminal = page.locator('[data-terminal-session="active"]')
  await expect(terminal).toBeVisible()
  const cols = () => terminal.evaluate(el => (el as any).__termRef.current.cols as number)
  const rows = () => terminal.evaluate(el => (el as any).__termRef.current.rows as number)
  // Settled: the fit is debounced, and the first one runs before the layout has.
  const settled = async (read: () => Promise<number>) => {
    let seen = -1
    await expect.poll(async () => { const now = await read(); const still = now === seen; seen = now; return still }, { intervals: [300] }).toBe(true)
    return seen
  }
  const settledCols = () => settled(cols)
  const settledRows = () => settled(rows)
  return { terminal, cols, settledCols, settledRows, resizes, input, requests }
}

// The server chip in the session header, in a cluster.
const serverChip = (page: Page) => page.locator('header[data-terminal-chrome]').getByRole('button', { name: /^Choose a server/ })

const appSidebar = (page: Page) => page.locator('aside').filter({ has: page.getByRole('link', { name: 'Docker', exact: true }) })
const rail = (page: Page) => page.locator('[data-ai-workspace] > aside')
const keyBar = (page: Page) => page.locator('[data-mobile-terminal-bar]')

test.describe('a phone held sideways', () => {
  test.use({ viewport: { width: 915, height: 412 }, hasTouch: true })
  test('gets the phone layout: no sidebars, the key bar, the whole width', async ({ page }) => {
    const t = await openTerminal(page)
    await expect(keyBar(page)).toBeVisible()
    await expect(appSidebar(page)).toBeHidden()
    await expect(rail(page)).toBeHidden()
    await expect(page.getByRole('button', { name: 'Sessions' })).toBeVisible()
    // 42 before: the app's sidebar and the session rail took 512 of the 915px.
    expect(await t.settledCols()).toBeGreaterThan(95)
  })
  test('has one row under the terminal, which leaves lines to type on with the keyboard up', async ({ page }) => {
    const t = await openTerminal(page)
    // The keys alone: the composer takes their place when asked for
    // (terminal-input.spec.ts), where both would leave two lines.
    await expect(keyBar(page).locator('[data-terminal-keys]')).toBeVisible()
    await expect(keyBar(page).getByRole('textbox')).toBeHidden()
    expect((await keyBar(page).boundingBox())!.height).toBeLessThan(56)
    // What a keyboard leaves of a 412px-high window.
    await page.setViewportSize({ width: 915, height: 190 })
    await expect.poll(() => t.terminal.evaluate(el => (el as any).__termRef.current.rows as number)).toBeGreaterThanOrEqual(5)
  })
})

test.describe('a tablet', () => {
  test.use({ viewport: { width: 820, height: 1180 }, hasTouch: true })
  test('gets the phone layout too', async ({ page }) => {
    const t = await openTerminal(page)
    await expect(keyBar(page)).toBeVisible()
    await expect(appSidebar(page)).toBeHidden()
    await expect(rail(page)).toBeHidden()
    // 30 before.
    expect(await t.settledCols()).toBeGreaterThan(85)
  })
  test('keeps the app sidebar on every other page', async ({ page }) => {
    await openTerminal(page)
    await page.getByRole('button', { name: 'Sessions' }).tap()
    await page.getByRole('dialog').getByRole('link', { name: 'Home' }).tap()
    await expect(page).toHaveURL(/\/home$/)
    await expect(appSidebar(page)).toBeVisible()
  })
})

test.describe('a phone', () => {
  test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })
  test('leaves for Home from the session drawer, not from a key', async ({ page }) => {
    await openTerminal(page)
    // The way out sat among the keys, one stray tap from leaving the terminal.
    // The bar's own Home is the key of that name, a button.
    await expect(keyBar(page).getByRole('link')).toHaveCount(0)
    await expect(keyBar(page).getByRole('button', { name: 'Dashboard' })).toHaveCount(0)
    await page.getByRole('button', { name: 'Sessions' }).tap()
    await page.getByRole('dialog').getByRole('link', { name: 'Home' }).tap()
    await expect(page).toHaveURL(/\/home$/)
  })
  test('the session drawer opens the menu, with Home, Docker and logs on top', async ({ page }) => {
    await openTerminal(page)
    await page.getByRole('button', { name: 'Sessions' }).tap()
    await page.getByRole('dialog').getByRole('button', { name: 'Menu', exact: true }).tap()
    const more = page.getByRole('dialog', { name: 'More' })
    const links = more.getByRole('link')
    for (const [i, name] of ['Home', 'Docker', 'Logs'].entries()) {
      await expect(links.nth(i)).toHaveAccessibleName(name)
      await expect(links.nth(i)).toBeVisible()
    }
    // The terminal stays where it was, under the menu.
    await expect(page).toHaveURL(/\/terminal$/)
    await expect(page.getByRole('dialog', { name: 'Sessions' })).toHaveCount(0)
  })
})

test.describe('font size on a phone', () => {
  test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

  test('the menu steps it without closing, and says how wide the terminal is', async ({ page }) => {
    const t = await openTerminal(page)
    const before = await t.settledCols()
    await page.locator('[data-session-menu]').tap()
    const menu = page.getByRole('menu')
    const size = menu.locator('[data-font-size]')
    await expect(size).toHaveText('14')
    await expect(menu.getByRole('group', { name: 'Font size' })).toContainText(`${before} columns`)
    const smaller = menu.getByRole('menuitem', { name: 'Decrease font size' })
    await smaller.tap()
    await smaller.tap()
    await smaller.tap()
    // Three steps in one visit: the menu closed after each one before.
    await expect(size).toHaveText('11')
    await expect(menu).toBeVisible()
    const after = await t.settledCols()
    expect(after).toBeGreaterThan(before)
    await expect(menu.getByRole('group', { name: 'Font size' })).toContainText(`${after} columns`)
    // 8px, where an upright phone fits 80 columns; 10 was the floor.
    for (let i = 0; i < 6; i++) await smaller.tap()
    await expect(size).toHaveText('8')
    expect(await t.settledCols()).toBeGreaterThanOrEqual(80)
  })

  test('two fingers pinch it: a preview while they move, one resize when they lift', async ({ page }) => {
    const t = await openTerminal(page)
    await t.settledCols()
    const box = (await t.terminal.boundingBox())!
    const y = box.y + box.height / 2, mid = box.x + box.width / 2
    const client = await page.context().newCDPSession(page)
    const touch = (type: string, half?: number) => client.send('Input.dispatchTouchEvent', {
      type, touchPoints: half === undefined ? [] : [{ x: mid - half, y, id: 0 }, { x: mid + half, y, id: 1 }],
    })
    const sent = t.resizes.length
    // The page focuses a session it opens; a keyboard-less phone shows none of
    // that, so drop it to see what the gesture itself does.
    await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur())
    await touch('touchStart', 150)
    for (const half of [140, 125, 110, 100]) await touch('touchMove', half)
    // 14px × 200/300.
    await expect(page.locator('[data-font-preview]')).toContainText('9px')
    const size = () => t.terminal.evaluate(el => (el as any).__termRef.current.options.fontSize as number)
    // Nothing applied while the fingers are down: every size is a redraw.
    expect(await size()).toBe(14)
    expect(t.resizes.length).toBe(sent)
    await touch('touchEnd')
    await expect(page.locator('[data-font-preview]')).toHaveCount(0)
    await expect.poll(size).toBe(9)
    await t.settledCols()
    expect(t.resizes.length).toBe(sent + 1)
    expect(await t.terminal.evaluate(el => ((el as any).__termRef.current.element as HTMLElement).style.transform)).toBe('')
    // The setting, not this session's alone.
    expect(await page.evaluate(() => localStorage.getItem('sfpanel_terminal_fontsize'))).toBe('9')
    // The pinch is not a tap: the terminal did not take focus and raise the keyboard.
    expect(await page.evaluate(() => document.activeElement?.classList.contains('xterm-helper-textarea'))).toBe(false)
  })
})

test.describe('a desktop', () => {
  test.use({ viewport: { width: 1440, height: 900 } })
  test('keeps both sidebars and has no key bar', async ({ page }) => {
    await openTerminal(page)
    await expect(appSidebar(page)).toBeVisible()
    await expect(rail(page)).toBeVisible()
    await expect(rail(page).getByRole('tablist')).toBeVisible()
    await expect(keyBar(page)).toHaveCount(0)
    await expect(rail(page).getByRole('link', { name: 'Home' })).toHaveCount(0)
    // With a keyboard on the desk the terminal has it from the start.
    await expect.poll(() => page.evaluate(() => document.activeElement?.classList.contains('xterm-helper-textarea'))).toBe(true)
  })
  test('a session list that cannot be had says so, rather than "no sessions"', async ({ page }) => {
    await openTerminal(page)
    let fail = true
    await page.route('**/api/v1/ai/sessions', route => fail
      ? route.fulfill({ status: 500, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'could not list sessions' } } })
      : route.fallback())
    await page.reload()
    await expect(page.getByRole('alert').filter({ hasText: 'Could not load the sessions' })).toBeVisible()
    await expect(page.getByText('No sessions yet')).toHaveCount(0)
    fail = false
    await page.getByRole('button', { name: 'Retry' }).click()
    await expect(page.locator('[data-terminal-session="active"]')).toBeVisible()
  })
  test('the rail is a tablist per directory, and the arrows walk across them', async ({ page }) => {
    const other = { ...session, id: 'bbbbbb123456', title: 'Other dir', cwd: '/opt/other' }
    await openTerminal(page, '/terminal', undefined, [session, other])
    const lists = rail(page).getByRole('tablist')
    await expect(lists).toHaveCount(2)
    // A tablist holds its tabs and nothing else: the heading is outside it.
    for (const list of await lists.all()) {
      expect(await list.evaluate(el => [...el.children].every(c => c.getAttribute('role') === 'tab'))).toBe(true)
    }
    await expect(page.getByRole('heading', { level: 1, name: 'Terminal' })).toBeAttached()
    const tabs = rail(page).getByRole('tab')
    await tabs.first().focus()
    await page.keyboard.press('ArrowDown')
    await expect(tabs.nth(1)).toBeFocused()
    await page.keyboard.press('Home')
    await expect(tabs.first()).toBeFocused()
    await page.keyboard.press('End')
    await expect(tabs.nth(1)).toBeFocused()
  })
  test('focus hides the app sidebar on the terminal page only, and is remembered', async ({ page }) => {
    const t = await openTerminal(page)
    const before = await t.settledCols()
    const focus = page.getByRole('button', { name: 'Focus on the terminal' })
    await expect(focus).toHaveAttribute('aria-pressed', 'false')
    await focus.click()
    await expect(appSidebar(page)).toBeHidden()
    await expect(rail(page)).toBeVisible()
    // The sidebar's 240px, at about 8px a column.
    await expect.poll(t.cols).toBeGreaterThan(before + 20)
    await page.reload()
    await expect(page.locator('[data-terminal-session="active"]')).toBeVisible()
    await expect(appSidebar(page)).toBeHidden()
    const back = page.getByRole('button', { name: 'Show the sidebar again' })
    await expect(back).toHaveAttribute('aria-pressed', 'true')
    // Elsewhere the sidebar is the only navigation there is.
    await page.goto('/dashboard')
    await expect(appSidebar(page)).toBeVisible()
    await page.goto('/terminal')
    await expect(page.locator('[data-terminal-session="active"]')).toBeVisible()
    await page.getByRole('button', { name: 'Show the sidebar again' }).click()
    await expect(appSidebar(page)).toBeVisible()
  })
  test('Ctrl+Shift+F opens the search from the terminal, and plain Ctrl+F stays the program\'s key', async ({ page }) => {
    const t = await openTerminal(page)
    await t.terminal.click({ position: { x: 200, y: 200 } })
    await expect.poll(() => page.evaluate(() => document.activeElement?.classList.contains('xterm-helper-textarea'))).toBe(true)
    // A page down in vim and less: the terminal's, as it always was.
    await page.keyboard.press('Control+f')
    await expect.poll(() => t.input.at(-1)).toBe('\x06')
    await expect(page.getByPlaceholder('Search in terminal…')).toHaveCount(0)
    // The search's own key did nothing while the terminal had the keyboard:
    // xterm took it, and the page never heard it.
    const sent = t.input.length
    await page.keyboard.press('Control+Shift+f')
    await expect(page.getByPlaceholder('Search in terminal…')).toBeFocused()
    expect(t.input.length).toBe(sent)
  })
  test('a narrow window is the phone layout, as before', async ({ page }) => {
    await page.setViewportSize({ width: 700, height: 800 })
    await openTerminal(page)
    await expect(keyBar(page)).toBeVisible()
    await expect(rail(page)).toBeHidden()
  })
})

test.describe('a cluster', () => {
  test.use({ viewport: { width: 390, height: 800 } })
  // The menu beside a desktop's terminal names it already.
  test('the header of a desktop leaves the server to the menu, until that is put away', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 })
    await openTerminal(page, '/terminal', undefined, [session], { cluster: true })
    await expect(page.locator('header[data-terminal-chrome]')).toBeVisible()
    await expect(serverChip(page)).toHaveCount(0)
    await page.getByRole('button', { name: 'Focus on the terminal' }).click()
    await expect(serverChip(page)).toHaveText('m-1')
  })
  test('the header names the server and switches it without leaving the terminal', async ({ page }) => {
    const t = await openTerminal(page, '/terminal', undefined, [session], { cluster: true })
    const chip = serverChip(page)
    await expect(chip).toHaveText('m-1')
    await chip.click()
    await page.getByRole('dialog', { name: 'Choose a server' }).getByRole('button', { name: /^agent-1/ }).click()
    await expect(page).toHaveURL(/\/terminal\?node=agent-1$/)
    await expect(serverChip(page)).toHaveText('agent-1')
    await expect.poll(() => t.requests.some(r => r.startsWith('/ai/sessions') && r.includes('node=agent-1'))).toBe(true)
  })
  // The app's floor of 48px for every button pushed the two lines out of the header.
  test('in the app the folder and the server both stand inside the header', async ({ page }) => {
    await openTerminal(page, '/terminal', undefined, [session], { cluster: true })
    await expect(serverChip(page)).toHaveText('m-1')
    await page.evaluate(readFileSync(resolve(__dirname, '../../android/app/src/main/assets/panel.js'), 'utf8'))
    const header = (await page.locator('header[data-terminal-chrome]').boundingBox())!
    const name = page.locator('header[data-terminal-chrome] span.truncate').first()
    for (const line of [name, serverChip(page)]) {
      const box = (await line.boundingBox())!
      expect(box.y).toBeGreaterThanOrEqual(header.y)
      expect(box.y + box.height).toBeLessThanOrEqual(header.y + header.height)
    }
  })
  test('the server chip costs the terminal no rows', async ({ browser }) => {
    // The same window, once on a single server and once in a cluster.
    const rows = async (cluster: boolean) => {
      const context = await browser.newContext({ viewport: { width: 390, height: 800 } })
      const page = await context.newPage()
      const t = await openTerminal(page, '/terminal', undefined, [session], { cluster })
      await expect(serverChip(page)).toHaveCount(cluster ? 1 : 0)
      if (cluster) await expect(serverChip(page)).toHaveText('m-1')
      const settled = await t.settledRows()
      await context.close()
      return settled
    }
    const single = await rows(false)
    expect(single).toBeGreaterThan(20)
    expect(await rows(true)).toBe(single)
  })
})

test.describe('a connection that does not come back', () => {
  test.use({ viewport: { width: 1440, height: 900 } })
  test('offers a way back once the reconnects run out', async ({ page }) => {
    await page.clock.install()
    let refuse = true
    let sockets = 0
    await openTerminal(page, '/terminal', socket => {
      sockets += 1
      if (refuse) socket.close()
    })
    const lost = page.locator('[data-terminal-lost]')
    // Six tries, a second to ten apart: the clock is moved on rather than waited for.
    await expect.poll(async () => {
      await page.clock.fastForward(11000)
      return lost.isVisible()
    }, { timeout: 20000, intervals: [300] }).toBe(true)
    await expect(lost.getByRole('status')).toHaveText('The connection was lost. Check the network, then reconnect.')
    refuse = false
    const before = sockets
    await lost.getByRole('button', { name: 'Reconnect' }).click()
    await expect(lost).toBeHidden()
    await expect.poll(() => sockets).toBe(before + 1)
    // It stays connected: no notice comes back.
    await page.clock.fastForward(11000)
    await expect(lost).toBeHidden()
  })
})

// The server replays what the session printed to a socket that reconnects.
// The terminal still had all of it, so every reconnect showed the session's
// output a second time under the first.
test.describe('a connection that comes back', () => {
  test.use({ viewport: { width: 1440, height: 900 } })
  test('shows what the session printed once, not once per reconnect', async ({ page }) => {
    await page.clock.install()
    let sockets = 0
    await openTerminal(page, '/terminal', socket => {
      sockets += 1
      socket.send('printed-by-the-session\r\n')
      if (sockets === 1) setTimeout(() => socket.close(), 300)
    })
    await expect.poll(async () => {
      await page.clock.fastForward(1500)
      return sockets
    }, { timeout: 20000, intervals: [300] }).toBeGreaterThanOrEqual(2)
    const count = () => page.locator('[data-terminal-session="active"]').evaluate(el => {
      const term = (el as HTMLElement & { __termRef: { current: { buffer: { active: { length: number; getLine: (i: number) => { translateToString: (trim: boolean) => string } | undefined } } } } }).__termRef.current
      let n = 0
      for (let i = 0; i < term.buffer.active.length; i++) {
        if (term.buffer.active.getLine(i)?.translateToString(true).includes('printed-by-the-session')) n += 1
      }
      return n
    })
    await expect.poll(count).toBe(1)
  })
})

// A program picks its colours for a background it assumes, mostly a dark one:
// Codex's pale yellow stood at 1.0:1 on the light console, which is no text at
// all. What is measured is what the page paints, a half-transparent colour over
// what is behind it.
for (const theme of ['light', 'dark'] as const) {
  test(`text in any colour can be read on the ${theme} console`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: theme })
    await page.addInitScript(value => localStorage.setItem('sfpanel-theme', value), theme)
    const samples: [string, string][] = [
      ['plain', ''],
      ['faint', '\x1b[2m'],
      ...['f9e2af', 'f5c2e7', 'a6e3a1', '89b4fa', '45475a', '1e1e2e'].map((hex): [string, string] =>
        [`rgb-${hex}`, `\x1b[38;2;${[0, 2, 4].map(i => parseInt(hex.slice(i, i + 2), 16)).join(';')}m`]),
      ...Array.from({ length: 16 }, (_, i): [string, string] => [`ansi-${i}`, `\x1b[38;5;${i}m`]),
      // A program's own background is the one that counts there.
      ['on-dark', '\x1b[48;2;30;30;46m\x1b[38;2;69;71;90m'],
    ]
    let socket: WebSocketRoute | undefined
    const t = await openTerminal(page, '/terminal', s => { socket = s })
    await t.settledCols()
    socket!.send(Buffer.from('\x1b[2J\x1b[H' + samples.map(([name, code]) => `${code}${name}=\x1b[0m`).join('\r\n') + '\r\n'))
    await expect(t.terminal.locator('.xterm-rows')).toContainText('on-dark=')
    const ratios = await t.terminal.evaluate((el, names) => {
      const canvas = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!
      const paint = (...layers: string[]) => {
        canvas.clearRect(0, 0, 1, 1)
        for (const colour of layers) { canvas.fillStyle = colour; canvas.fillRect(0, 0, 1, 1) }
        return [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3)
      }
      const light = (rgb: number[]) => rgb.map(v => v / 255).map(v => v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
        .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0)
      const page = getComputedStyle(el.querySelector('.xterm-viewport')!).backgroundColor
      const spans = [...el.querySelectorAll('.xterm-rows span')]
      return Object.fromEntries(names.map(name => {
        const style = getComputedStyle(spans.find(span => span.textContent!.startsWith(`${name}=`))!)
        const behind = paint(page, style.backgroundColor)
        const [a, b] = [light(behind), light(paint(`rgb(${behind})`, style.color))].sort((x, y) => y - x)
        return [name, Math.round((a + 0.05) / (b + 0.05) * 100) / 100]
      }))
    }, samples.map(([name]) => name))
    // A whole number of 8-bit steps can land a hair under what was asked.
    expect(Object.entries(ratios).filter(([, ratio]) => ratio < 4.4)).toEqual([])
    expect(ratios.plain).toBeGreaterThan(7)
    // Still told apart from the text around it.
    expect(ratios.faint).toBeLessThan(ratios.plain - 1.5)
  })
}
