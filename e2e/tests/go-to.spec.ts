import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'

// One field that opens a page, a server, a session or a stack by its name:
// Ctrl+K, a row under the logo, and the first thing in the phone's More.
// Mocked API: this server (m-1), agent-1, and a server that is off.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const at = '2026-01-01T00:00:00Z'
const base = { role: 'voter', kind: 'manager', joined_at: at, last_seen: at, api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629' }
const nodes = [
  { ...base, id: 'm-1', name: 'alpha', status: 'online' },
  { ...base, id: 'agent-1', name: 'beta', kind: 'agent', role: '', status: 'online' },
  { ...base, id: 'off-1', name: 'gamma', kind: 'agent', role: '', status: 'offline' },
]
const session = (id: string, title: string, last: string, state = 'waiting') => ({ id, title, tool: 'claude', run_as: 'tester', cwd: `/srv/${id}`, state, persistence: 'service', attached: false, created_at: at, last_attached_at: last })
const sessions: Record<string, object[]> = {
  '': [session('s1', 'Notes', '2026-01-02T00:00:00Z')],
  'agent-1': [session('s2', 'Blog rewrite', '2026-01-03T00:00:00Z'), session('s3', 'Finished one', '2026-01-04T00:00:00Z', 'ended')],
}

async function mock(page: Page, opts: { lang?: string; slow?: string; silent?: string; standalone?: boolean } = {}) {
  const asked: string[] = []
  const typed: string[] = []
  const sockets: WebSocketRoute[] = []
  await page.addInitScript((lang) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', lang)
  }, opts.lang ?? 'en')
  await page.routeWebSocket(/\/ws\//, (ws) => {
    sockets.push(ws)
    ws.onMessage((m) => { typed.push(typeof m === 'string' ? m : m.toString('latin1')) })
  })
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    const node = url.searchParams.get('node') ?? ''
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = opts.standalone ? { enabled: false } : { enabled: true, name: 'lab', node_count: 3, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/nodes') data = { nodes, local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/overview') data = { name: 'lab', node_count: 3, leader_id: 'm-1', nodes, metrics: [] }
    else if (path === '/ai/sessions' || path === '/docker/compose') {
      asked.push(`${path} ${node}`)
      if (node === opts.silent) { await route.fulfill({ status: 502, json: { success: false, error: { code: 'NODE_UNREACHABLE', message: 'no' } } }); return }
      if (node === opts.slow) await new Promise((resolve) => setTimeout(resolve, 3000))
      data = path === '/ai/sessions' ? sessions[node] ?? [] : node === 'agent-1' ? [{ name: 'blog', path: '/opt/stacks/blog', compose_file: 'compose.yaml', service_count: 1, running_count: 1, real_status: 'running' }] : []
    }
    else if (path === '/ai/tools') data = { tmux: { installed: true, version: '3.4', supported: true, min_version: '3.2' }, systemd_run: true, account: 'tester', panel_account: 'tester', accounts: ['tester'], tools: {} }
    else if (path === '/system/services') data = { services: [], total: 0 }
    else if (path === '/system/attention') data = { now: at, problems: [], suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [] }
    else if (/^\/(cron|system\/processes|filesystems|network\/interfaces|docker\/containers|terminal\/sessions)$/.test(path) || /history/.test(path)) data = []
    await route.fulfill({ json: { success: true, data } })
  })
  return { asked, typed, sockets }
}
const dialog = (page: Page) => page.getByRole('dialog', { name: 'Go to' })
// Once the shell is there to hear the keys.
async function open(page: Page, path: string) {
  await page.goto(path)
  await expect(page.getByRole('button', { name: 'Go to' })).toBeVisible()
}
const field = (page: Page) => page.getByRole('combobox', { name: 'Page, session, server or stack' })

test('Ctrl+K and Enter is the way back to the session last looked at, on its own server', async ({ page }) => {
  const m = await mock(page)
  await open(page, '/cron')
  await page.keyboard.press('Control+k')
  await expect(field(page)).toBeFocused()
  await expect(dialog(page).getByRole('option').first()).toContainText('Blog rewrite')
  await expect(dialog(page).getByRole('option', { name: /Finished one/ })).toHaveCount(0)
  // The server that is off is not waited for.
  expect(m.asked.some((a) => a.endsWith('off-1'))).toBe(false)
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/terminal\?.*node=agent-1/)
  await expect(dialog(page)).toHaveCount(0)
})

test('a page is found by either language or by what it is known as, and the page takes the focus', async ({ page }) => {
  await mock(page)
  await page.goto('/services')
  await page.getByRole('button', { name: 'Go to' }).click()
  await field(page).fill('예약')
  await expect(dialog(page).getByRole('option')).toHaveCount(1)
  await field(page).fill('crontab')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/cron\?node=m-1$/)
  await expect(page.locator('#main-content')).toBeFocused()
})

test('arrows choose, and a stack opens on the server it is on', async ({ page }) => {
  await mock(page)
  await open(page, '/services')
  await page.keyboard.press('Control+k')
  await field(page).fill('blog')
  const rows = dialog(page).getByRole('option')
  await expect(rows).toHaveCount(2)
  await expect(rows.nth(1)).toContainText('beta')
  await page.keyboard.press('ArrowDown')
  await expect(rows.nth(1)).toHaveAttribute('aria-selected', 'true')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/docker\/stacks\/blog\?node=agent-1$/)
})

test('a slow server holds nothing back', async ({ page }) => {
  await mock(page, { slow: 'agent-1' })
  await open(page, '/services')
  await page.keyboard.press('Control+k')
  await field(page).fill('blog')
  await expect(dialog(page).getByText('Looking up sessions and stacks…')).toBeVisible()
  await field(page).fill('cron')
  await expect(dialog(page).getByRole('option').first()).toContainText('Scheduled')
  await field(page).fill('blog')
  // Nothing was listed that it could move, so it is drawn when it comes.
  await expect(dialog(page).getByRole('option')).toHaveCount(2)
})

test('a server that does not answer is said', async ({ page }) => {
  await mock(page, { silent: 'agent-1' })
  await open(page, '/services')
  await page.keyboard.press('Control+k')
  await expect(dialog(page).getByText(/No answer from beta\./)).toBeVisible()
})

test('a single server lists what it holds, and names no server', async ({ page }) => {
  await mock(page, { standalone: true })
  await open(page, '/services')
  await page.keyboard.press('Control+k')
  await dialog(page).getByRole('option', { name: /Notes/ }).click()
  await expect(page).toHaveURL(/\/terminal/)
  expect(page.url()).not.toContain('node=')
})

test('in a shell Ctrl+K stays the shell\'s, and Ctrl+Shift+K opens it', async ({ page }) => {
  const m = await mock(page)
  await page.goto('/terminal?session=s1')
  await expect.poll(() => m.sockets.length).toBeGreaterThan(0)
  const screen = page.locator('[data-terminal-session="active"] .xterm-helper-textarea')
  await screen.focus()
  await page.keyboard.press('Control+k')
  await expect.poll(() => m.typed.some((s) => s.includes('\x0b'))).toBe(true)
  await expect(dialog(page)).toHaveCount(0)
  const before = m.typed.length
  await page.keyboard.press('Control+Shift+k')
  await expect(field(page)).toBeFocused()
  expect(m.typed.slice(before).some((s) => s.includes('\x0b'))).toBe(false)
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true })
  test('it is the first thing in More, asks nobody until it is used, and takes the tiles\' place', async ({ page }) => {
    const m = await mock(page, { lang: 'ko' })
    await page.goto('/services')
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    const before = m.asked.length
    await page.getByRole('button', { name: '더보기' }).tap()
    const drawer = page.getByRole('dialog')
    const box = drawer.getByRole('combobox')
    await expect(box).toBeVisible()
    await expect(drawer.getByRole('link', { name: '파일' })).toBeVisible()
    expect(m.asked.length).toBe(before)
    await box.tap()
    await box.fill('blog')
    await expect(drawer.getByRole('option')).toHaveCount(2)
    await expect(drawer.getByRole('link', { name: '파일' })).toHaveCount(0)
    const wide = await drawer.evaluate((el) => [...el.querySelectorAll('[role=option]')].some((o) => o.scrollWidth > o.clientWidth || o.getBoundingClientRect().height < 44))
    expect(wide).toBe(false)
    await drawer.getByRole('option').nth(1).tap()
    await expect(page).toHaveURL(/\/docker\/stacks\/blog\?node=agent-1$/)
    await expect(page.getByRole('dialog')).toHaveCount(0)
  })
})
