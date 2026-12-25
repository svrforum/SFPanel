import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'

// The session list by what the server says of each session, the link that opens
// one, and what the page tells the server. REST and the socket are fixtures.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const S = (id: string, more: object = {}) => ({
  id, tool: 'claude', title: 'Claude · app', run_as: 'tester', cwd: '/srv/app', state: 'working', persistence: 'service', attached: false,
  created_at: '2026-01-01T00:00:00Z', seen: false, reports: true, ...more,
})
const A = 'aaaaaaaaaaaa', B = 'bbbbbbbbbbbb', C = 'cccccccccccc'

async function open(page: Page, path: string, sessions: object[], { visible = true, remembered = A, onRerun }: { visible?: boolean; remembered?: string; onRerun?: () => Promise<void> } = {}) {
  const state = { sessions, attached: [] as string[], control: [] as string[], sockets: [] as WebSocketRoute[] }
  await page.addInitScript((id) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
    if (!localStorage.getItem('sfpanel_terminal_active:local')) localStorage.setItem('sfpanel_terminal_active:local', `tmux:${id}`)
  }, remembered)
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/ai/sessions') data = state.sessions
    else if (path.endsWith('/rerun')) await onRerun?.()
    else if (path === '/ai/tools') data = {
      tmux: { installed: true, supported: true, version: '3.4', min_version: '3.2' }, systemd_run: true, accounts: ['tester'], panel_account: 'tester', account: 'tester', tools: {},
      attach_latest: true, attach_visible: visible || undefined,
    }
    else if (path === '/terminal/info') data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (path === '/terminal/sessions') data = { sessions: [] }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\/ai\/attach/, (socket) => {
    state.sockets.push(socket)
    state.attached.push(new URL(socket.url()).searchParams.get('session_id')!)
    socket.onMessage((message) => { if (typeof message === 'string') state.control.push(message) })
  })
  await page.goto(path)
  return state
}
const list = (page: Page, name: string) => page.getByRole('tablist', { name, exact: true })

test('what needs the operator is on top, by why, and what has ended is folded', async ({ page }) => {
  const state = await open(page, '/terminal', [
    S(A), S(B, { state: 'waiting', reason: 'permission' }), S(C, { state: 'waiting', reason: 'done', seen: true }),
    S('dddddddddddd', { cwd: '/srv/other', title: 'Claude · other', state: 'ended' }),
  ])
  await expect(list(page, 'Waiting for you 1').getByRole('tab')).toHaveCount(1)
  await expect(list(page, 'Waiting for you 1').getByRole('tab')).toContainText('Claude · app')
  await expect(list(page, 'Waiting for you 1').getByRole('tab')).toContainText('Waiting for approval')
  // Under its folder's name a title nobody chose is the tool's.
  await expect(list(page, 'app').getByRole('tab').first()).toContainText(/^CClaude$/)
  await expect(page).toHaveTitle(/^\(1\) /)
  await expect(page.getByText('Claude · other')).toHaveCount(0)
  const ended = page.getByRole('button', { name: 'Ended sessions 1' })
  await expect(ended).toHaveAttribute('aria-expanded', 'false')
  await ended.click()
  await expect(list(page, 'Ended sessions 1').getByRole('tab')).toContainText('Claude · other')
  // Picked, the row stays where it was pressed until a new list comes, and is
  // in its own folder then.
  const row = list(page, 'Waiting for you 1').getByRole('tab')
  await row.click()
  await expect(row).toHaveAttribute('aria-selected', 'true')
  state.sessions = [...state.sessions]
  await expect(list(page, 'Waiting for you 1')).toHaveCount(0, { timeout: 10_000 })
  await expect(list(page, 'app').getByRole('tab')).toHaveCount(3)
})

test('a waiting that an older server only guesses is not one', async ({ page }) => {
  await open(page, '/terminal', [S(A), S(B, { state: 'waiting', seen: undefined, reports: undefined })])
  await expect(list(page, 'app').getByRole('tab')).toHaveCount(2)
  await expect(page).not.toHaveTitle(/^\(/)
})

// With nothing remembered the page picks one itself, and that one was counted
// until the next list, five seconds later.
test('the session the page opens by itself is not waited for', async ({ page }) => {
  await page.clock.install()
  await open(page, '/terminal', [S(B, { state: 'waiting', reason: 'permission' }), S(C, { state: 'waiting', reason: 'question' })], { remembered: 'ffffffffffff' })
  await expect(page.locator('[data-terminal-session="active"]')).toBeVisible()
  await expect(page).toHaveTitle(/^\(1\) /)
  await expect(list(page, 'Waiting for you 1')).toBeVisible()
})

test('a link opens the session it names, and not the remembered one first', async ({ page }) => {
  const state = await open(page, `/terminal?session=${B}`, [S(A), S(B)])
  await expect(page.locator('[data-terminal-session="active"]')).toBeVisible()
  await expect(page.locator(`[data-rail-key="tmux:${B}"]`)).toHaveAttribute('aria-selected', 'true')
  await expect(page).toHaveURL(/\/terminal$/)
  expect(new Set(state.attached)).toEqual(new Set([B]))
})

test('a link to a session that is gone says so and opens no other', async ({ page }) => {
  const state = await open(page, `/terminal?session=${C}`, [S(A), S(B)])
  await expect(page.getByText('This session is gone')).toBeVisible()
  await expect(page).toHaveURL(/\/terminal$/)
  expect(state.attached).toEqual([])
  await page.getByRole('button', { name: 'Open another session' }).click()
  await expect.poll(() => state.attached.length).toBeGreaterThan(0)
})

test('says that somebody is looking, and that nobody is once the desk is left', async ({ page }) => {
  await page.clock.install()
  const state = await open(page, '/terminal', [S(A)])
  const said = () => state.control.filter((m) => m.includes('visible')).map((m) => JSON.parse(m).on)
  await expect.poll(() => said().at(-1)).toBe(true)
  const before = said().length
  await page.clock.runFor(45_000)
  await expect.poll(() => said().length).toBeGreaterThan(before)
  await page.clock.runFor(100_000)
  await expect.poll(() => said().at(-1)).toBe(false)
  await page.mouse.move(500, 400)
  await expect.poll(() => said().at(-1)).toBe(true)
})

// A panel from before the frame would type it into the session.
test('does not say so to a panel that does not take it', async ({ page }) => {
  const state = await open(page, '/terminal', [S(A)], { visible: false })
  await expect.poll(() => state.control.some((m) => m.includes('resize'))).toBe(true)
  await page.mouse.move(500, 400)
  await page.keyboard.press('a')
  await page.waitForTimeout(500)
  expect(state.control.filter((m) => m.includes('visible'))).toEqual([])
})

test('the connection comes back with the network after the retries have run out', async ({ page }) => {
  await page.clock.install()
  const state = await open(page, '/terminal', [S(A)])
  await expect.poll(() => state.sockets.length).toBe(1)
  const again = page.getByRole('button', { name: 'Reconnect', exact: true })
  for (let i = 0; i < 12 && !(await again.isVisible()); i++) {
    const at = state.sockets.length
    await state.sockets[at - 1].close()
    await page.clock.runFor(11_000)
    await expect.poll(async () => state.sockets.length > at || await again.isVisible()).toBe(true)
  }
  await expect(again).toBeVisible()
  const lost = state.sockets.length
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await expect.poll(() => state.sockets.length).toBe(lost + 1)
  await expect(again).toHaveCount(0)
})

test('a tool is run again once, however often it is asked for', async ({ page }) => {
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  await open(page, '/terminal', [S(A, { state: 'shell' })], { onRerun: () => held })
  await page.locator('[data-session-menu]').click()
  await page.getByRole('menuitem', { name: 'Run again' }).click()
  const again = page.getByRole('menuitem', { name: 'Run again' })
  await expect(again).toHaveCount(0)
  await page.locator('[data-session-menu]').click()
  await expect(again).toHaveAttribute('aria-disabled', 'true')
  release()
  await expect(again).not.toHaveAttribute('aria-disabled')
})

test('a session whose state is a guess says how to end that', async ({ page }) => {
  await open(page, '/terminal', [S(A, { reports: false, would_report: true })])
  await page.locator('[data-session-menu]').click()
  await expect(page.getByText('The state of this session is a guess.', { exact: false })).toBeVisible()
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })
  test('what was written in the composer outlives the page', async ({ page }) => {
    await open(page, '/terminal', [S(A)])
    const composer = page.getByRole('textbox', { name: 'Composer' })
    await composer.fill('half a sentence')
    await page.reload()
    await expect(composer).toHaveValue('half a sentence')
  })
})
