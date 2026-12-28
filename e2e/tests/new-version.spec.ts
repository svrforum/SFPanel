import { test, expect, type Page } from '@playwright/test'
import { comeBack } from './helpers'

// A panel that was updated takes its open tabs over: the new build's service
// worker claims them. Each tab then reloaded on the spot, whatever was being
// written in it — a compose file, a file in the editor, a line for a session.
// It now waits for a moment that interrupts nobody: the next section opened,
// or the tab out of sight, and neither while text is held that a reload would
// lose. REST is a fixture; the takeover is the event the worker's claim sends,
// on a page that already had a worker.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US', serviceWorkers: 'block' })

const session = { id: 'aaaaaaaaaaa1', tool: 'claude', title: 'Agent', run_as: 'tester', cwd: '/srv/app', state: 'working', persistence: 'service', attached: true, created_at: '2026-01-01T00:00:00Z' }
const file = { name: 'app.conf', path: '/srv/app.conf', isDir: false, size: 12, modTime: '2026-01-01T00:00:00Z', mode: '-rw-r--r--', kind: 'text', owner: { uid: 0, gid: 0, user: 'root', group: 'root' } }
const stack = { name: 'alpha', compose_file: 'compose.yaml', path: '/opt/stacks/alpha', has_env: true, service_count: 1, running_count: 1, real_status: 'running' }

async function open(page: Page, path: string) {
  const state = { expired: false, renewals: 0, deleted: false }
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('token')) sessionStorage.setItem('token', 'fixture-token')
    if (!sessionStorage.getItem('refresh_token')) sessionStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
    Object.defineProperty(navigator.serviceWorker, 'controller', { configurable: true, get: () => ({}) })
  })
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const p = new URL(req.url()).pathname.replace('/api/v1', '')
    if (p === '/auth/refresh') {
      state.renewals++
      await route.fulfill({ json: { success: true, data: { token: 'renewed-token', refresh_token: 'renewed-refresh' } } })
      return
    }
    if (state.expired && req.headers().authorization === 'Bearer fixture-token') {
      await route.fulfill({ status: 401, json: { success: false, error: { code: 'INVALID_TOKEN', message: 'expired' } } })
      return
    }
    if (req.method() === 'DELETE' && p.startsWith('/docker/compose/alpha')) state.deleted = true
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (p === '/cluster/status') data = { enabled: false }
    else if (p === '/docker/containers') data = []
    else if (p === '/docker/compose') data = state.deleted ? [] : [stack]
    else if (p === '/docker/compose/alpha') data = { project: stack, yaml: 'services:\n  alpha:\n    image: alpha:latest\n' }
    else if (p.endsWith('/services') || p === '/logs/sources' || p.startsWith('/docker/')) data = p.endsWith('/env') ? { content: 'EXAMPLE=true' } : p.endsWith('/rollback') ? { has_rollback: false } : []
    else if (p === '/files') data = [file]
    else if (p === '/files/read') data = { content: 'port = 8080\n', modTime: file.modTime }
    else if (p === '/files/trash') data = { entries: [], retentionDays: 7 }
    else if (p === '/ai/sessions') data = [session]
    else if (p === '/ai/tools') data = { tmux: { installed: true, supported: true, version: '3.4', min_version: '3.2' }, systemd_run: true, accounts: ['tester'], panel_account: 'tester', account: 'tester', tools: {}, attach_latest: true }
    else if (p === '/terminal/info') data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (p === '/terminal/sessions') data = { sessions: [] }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(path)
  await page.evaluate(() => { (window as any).__samePage = true })
  return state
}

const takeOver = (page: Page) => page.evaluate(() => { navigator.serviceWorker.dispatchEvent(new Event('controllerchange')) })
/** Whether the page is the one first opened: a reload starts another. */
const samePage = (page: Page) => page.evaluate(() => (window as any).__samePage === true).catch(() => false)
const setHidden = (page: Page, hidden: boolean) => page.evaluate((hidden) => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (hidden ? 'hidden' : 'visible') })
  document.dispatchEvent(new Event('visibilitychange'))
}, hidden)
const menu = (page: Page, name: string) => page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name, exact: true })
const notice = (page: Page) => page.getByText('The panel has a new version')

async function writeInStack(page: Page, text: string) {
  await page.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(page.locator('.view-lines')).toContainText('alpha:', { timeout: 20_000 })
  await page.locator('.monaco-editor').click()
  await page.keyboard.press('Control+a')
  await page.keyboard.insertText(text)
  await expect(page.locator('.view-lines')).toContainText(text)
}

test('with nothing written, the new version comes with the next section and not before', async ({ page }) => {
  await open(page, '/logs')
  await expect(page.getByRole('heading', { level: 1, name: 'Logs' })).toBeVisible()
  await takeOver(page)
  await page.waitForTimeout(700)
  expect(await samePage(page)).toBe(true)
  await expect(notice(page)).toHaveCount(0)
  await page.getByRole('navigation', { name: 'Main menu' }).getByRole('button', { name: 'This server' }).click()
  await menu(page, 'System').click()
  await expect.poll(() => samePage(page)).toBe(false)
  await expect(page).toHaveURL(/\/services$/)
  await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
})

test('or as soon as nobody looks at the tab, unless a form was being filled in', async ({ page }) => {
  await open(page, '/settings?tab=account')
  await page.getByRole('button', { name: 'Change', exact: true }).click()
  await page.locator('input[type="password"]').first().fill('half a password')
  await takeOver(page)
  await setHidden(page, true)
  await page.waitForTimeout(500)
  expect(await samePage(page)).toBe(true)

  await setHidden(page, false)
  await page.goto('/logs')
  await page.evaluate(() => { (window as any).__samePage = true })
  await takeOver(page)
  expect(await samePage(page)).toBe(true)
  await setHidden(page, true)
  await expect.poll(() => samePage(page)).toBe(false)
})

test('a stack edit holds it off on every page, says so, and is still there', async ({ page }) => {
  await open(page, '/docker/stacks/alpha')
  await writeInStack(page, 'services: HALF-DONE')
  await takeOver(page)
  await expect(notice(page)).toBeVisible()
  // In the corner the editor's own Save is in: the page scrolls clear of it.
  await page.getByRole('main').evaluate((el) => { el.scrollTop = el.scrollHeight })
  const save = (await page.getByRole('button', { name: 'Save', exact: true }).boundingBox())!
  expect(save.y + save.height).toBeLessThanOrEqual((await page.locator('[data-new-version]').boundingBox())!.y)
  await menu(page, 'Logs').click()
  await expect(page).toHaveURL(/\/logs/)
  await setHidden(page, true)
  await page.waitForTimeout(500)
  expect(await samePage(page)).toBe(true)
  await setHidden(page, false)
  await expect(notice(page)).toBeVisible()

  await menu(page, 'Docker').click()
  await page.getByRole('link', { name: 'alpha', exact: true }).click()
  await page.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(page.locator('.view-lines')).toContainText('HALF-DONE')

  // The browser's own question stands before a reload the operator asks for.
  let asked = ''
  page.once('dialog', async (dialog) => { asked = dialog.type(); await dialog.dismiss() })
  await page.getByRole('button', { name: 'Reload', exact: true }).click()
  await expect.poll(() => asked).toBe('beforeunload')
  expect(await samePage(page)).toBe(true)

  // Thrown away: nothing waits any more, and the next section brings the new version.
  await page.getByRole('button', { name: /Discard/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: /Discard/ }).click()
  await expect(notice(page)).toHaveCount(0)
  await menu(page, 'Logs').click()
  await expect.poll(() => samePage(page)).toBe(false)
})

test('an open file with changes holds it off, and is let go of when the editor closes', async ({ page }) => {
  await open(page, '/files?path=%2Fsrv')
  await page.locator('[data-row-open]').filter({ hasText: 'app.conf', visible: true }).click()
  const dialog = page.getByRole('dialog').first()
  await expect(dialog.locator('.view-lines')).toContainText('port', { timeout: 20_000 })
  await dialog.locator('.monaco-editor').click()
  await page.keyboard.press('Control+a')
  await page.keyboard.insertText('port = 9090')
  await expect(dialog.locator('.view-lines')).toContainText('9090')
  await takeOver(page)
  await setHidden(page, true)
  await page.waitForTimeout(500)
  expect(await samePage(page)).toBe(true)
  await setHidden(page, false)
  await expect(dialog.locator('.view-lines')).toContainText('9090')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await setHidden(page, true)
  await expect.poll(() => samePage(page)).toBe(false)
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

  test('a line for a session holds it off until it is sent', async ({ page }) => {
    await open(page, '/terminal')
    const composer = page.getByRole('textbox', { name: 'Composer' })
    await expect(composer).toBeEnabled()
    await expect.poll(() => page.locator('[data-terminal-session="active"]').evaluate((el) => (el as any).__wsRef?.current?.readyState)).toBe(1)
    await composer.fill('and then restart the')
    await takeOver(page)
    await expect(notice(page)).toBeVisible()
    await setHidden(page, true)
    await page.waitForTimeout(500)
    expect(await samePage(page)).toBe(true)
    await setHidden(page, false)
    await expect(composer).toHaveValue('and then restart the')
    await page.getByRole('button', { name: 'Send', exact: true }).tap()
    await expect(composer).toHaveValue('')
    await expect(notice(page)).toHaveCount(0)
    await setHidden(page, true)
    await expect.poll(() => samePage(page)).toBe(false)
  })
})

// The server of the new version does not have the old one's parts any more, so
// a page not opened yet cannot be. The tab reloaded to get the new ones, over
// the edit; now that page says it could not be shown, and the edit is where it was.
test('a page whose part went with the old version does not cost the edit on another one', async ({ page }) => {
  await open(page, '/docker/stacks/alpha')
  // The page's own file, as the build names it and as the dev server does.
  for (const part of ['**/assets/Logs-*.js', '**/src/pages/Logs.tsx*']) await page.route(part, (route) => route.fulfill({ status: 404, body: '' }))
  await writeInStack(page, 'services: HALF-DONE')
  await menu(page, 'Logs').click()
  await expect(page.getByRole('heading', { name: 'Something went wrong' })).toBeVisible()
  expect(await samePage(page)).toBe(true)
  await menu(page, 'Docker').click()
  await page.getByRole('link', { name: 'alpha', exact: true }).click()
  await page.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(page.locator('.view-lines')).toContainText('HALF-DONE')
})

// The access token is renewed by itself after a day. The drafts hung on the
// token they were written under, so the page they were on opened without them,
// and a reload no longer asked.
test('a stack edit outlives the renewal of the session', async ({ page }) => {
  const state = await open(page, '/docker/stacks/alpha')
  await writeInStack(page, 'services: HALF-DONE')
  await menu(page, 'Logs').click()
  await expect(page).toHaveURL(/\/logs/)
  state.expired = true
  await menu(page, 'Docker').click()
  await expect.poll(() => state.renewals).toBeGreaterThan(0)
  await menu(page, 'Logs').click()
  await expect(page).toHaveURL(/\/logs/)
  await menu(page, 'Docker').click()
  await page.getByRole('link', { name: 'alpha', exact: true }).click()
  await page.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(page.locator('.view-lines')).toContainText('HALF-DONE')
  let asked = ''
  page.once('dialog', async (dialog) => { asked = dialog.type(); await dialog.dismiss() })
  await page.evaluate(() => { setTimeout(() => window.location.reload(), 0) })
  await expect.poll(() => asked).toBe('beforeunload')
  expect(await samePage(page)).toBe(true)
})

// The edit of a stack that was deleted was kept: it held the page for good, and
// the next stack of that name opened with it.
test('a stack that is deleted takes its unsaved edit with it', async ({ page }) => {
  const state = await open(page, '/docker/stacks/alpha')
  await writeInStack(page, 'services: HALF-DONE')
  await page.getByRole('button', { name: 'More actions for alpha', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Delete stack', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete stack', exact: true }).click()
  await expect.poll(() => state.deleted).toBe(true)
  await expect(page).toHaveURL(/\/docker\/stacks$/)
  await takeOver(page)
  await expect(notice(page)).toHaveCount(0)

  // One of the same name, made since: what is on its disk is what opens.
  state.deleted = false
  await comeBack(page)
  await page.getByRole('link', { name: 'alpha', exact: true }).click()
  await page.getByRole('tab', { name: 'Editor', exact: true }).click()
  await expect(page.locator('.view-lines')).toContainText('alpha:latest')
})
