import { test, expect, type Page } from '@playwright/test'

// A long command can be set aside. Its dialog used to hold the screen until
// the command ended. It can now be put away: a chip at the foot of the screen
// says what is running and opens the output again, on the page that started
// it or on any other, and a second command is refused while one is running so
// two logs never share a dialog. REST is a fixture; the install's stream is
// held until the test lets it end.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const NOT_INSTALLED = { installed: false, version: '', running: false, compose_available: false }

async function mock(page: Page) {
  const installs: string[] = []
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
    localStorage.setItem('i18nextLng', 'en')
  })
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname.replace('/api/v1', '')
    if (req.method() === 'POST' && path === '/packages/install-docker') {
      installs.push(path)
      await held
      await route.fulfill({ status: 200, contentType: 'text/event-stream', body: 'data: Installing the engine\n\ndata: [DONE]\n\n' })
      return
    }
    if (path.startsWith('/docker/') || path.startsWith('/compose/')) {
      await route.fulfill({ status: 503, json: { success: false, error: { code: 'DOCKER_UNAVAILABLE', message: 'fixture' } } })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/packages/docker-status') data = NOT_INSTALLED
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/ai/sessions') data = []
    else if (path === '/ai/tools') data = { tmux: { installed: true, supported: true, version: '3.4', min_version: '3.2' }, systemd_run: true, accounts: ['tester'], panel_account: 'tester', account: 'tester', tools: {}, attach_latest: true }
    else if (path === '/terminal/info') data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (path === '/terminal/sessions') data = { sessions: [] }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return { installs, release }
}

const chip = (page: Page) => page.locator('[data-output-tray]')

async function startAndSetAside(page: Page) {
  await page.goto('/docker/stacks')
  await page.getByRole('button', { name: 'Install Docker' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('Operation in progress')
  await dialog.getByRole('button', { name: 'Set aside' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(chip(page)).toContainText('Operation in progress')
}

test('a running command is set aside, followed to another page, and read when it ends', async ({ page }) => {
  const { release } = await mock(page)
  await startAndSetAside(page)

  // Another page: the command still has its chip, and the output opens there.
  await page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name: 'Logs' }).click()
  await expect(page).toHaveURL(/\/logs/)
  await expect(chip(page)).toBeVisible()
  await chip(page).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('Operation in progress')
  await expect(chip(page)).toHaveCount(0)
  // Escape sets it aside again: a command that is running is not closed.
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(chip(page)).toBeVisible()

  release()
  await expect(chip(page)).toContainText('Operation completed')
  await chip(page).click()
  await expect(dialog).toContainText('Installing the engine')
  await dialog.getByRole('button', { name: 'Close' }).first().click()
  await expect(dialog).toHaveCount(0)
  await expect(chip(page)).toHaveCount(0)
})

test('a second command is refused while one runs, and the first comes back into view', async ({ page }) => {
  const { installs, release } = await mock(page)
  await startAndSetAside(page)

  // Away and back: the page starts afresh, and knows nothing of the first.
  const nav = page.getByRole('navigation', { name: 'Main menu' })
  await nav.getByRole('link', { name: 'Logs' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Logs' })).toBeVisible()
  await nav.getByRole('link', { name: 'Docker' }).click()
  await page.getByRole('button', { name: 'Install Docker' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('Operation in progress')
  await expect(page.getByText('Another task is still running')).toBeVisible()
  expect(installs).toHaveLength(1)

  release()
  await expect(dialog).toContainText('Operation completed')
  // The refused start wrote nothing into the first command's log.
  await expect(dialog.locator('pre')).toHaveText('Installing the engine\n')
})

// The foot of the terminal on a phone is its composer: the chip lay over Send,
// and a tap that meant to send opened the task's log instead.
test('on a phone the chip hangs under the terminal\'s header, clear of the composer and of the search box', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await mock(page)
  await startAndSetAside(page)
  // Above the tab bar on every other page.
  const bar = (await page.locator('nav.fixed').boundingBox())!
  const low = (await chip(page).boundingBox())!
  expect(low.y + low.height).toBeLessThanOrEqual(bar.y)
  expect(low.y).toBeGreaterThan(bar.y - 100)

  await page.locator('nav.fixed').getByRole('link', { name: 'Terminal' }).click()
  const composer = page.locator('[data-terminal-input]')
  await expect(composer).toBeVisible()
  const under = async (selector: string) => {
    const above = (await page.locator(selector).boundingBox())!
    const box = (await chip(page).boundingBox())!
    return box.y - (above.y + above.height)
  }
  await expect.poll(() => under('header[data-terminal-chrome]')).toBeLessThan(16)
  expect(await under('header[data-terminal-chrome]')).toBeGreaterThan(0)
  const send = (await composer.getByRole('button', { name: 'Send', exact: true }).boundingBox())!
  expect(await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.closest('button')?.getAttribute('aria-label'), [send.x + send.width / 2, send.y + send.height / 2] as const)).toBe('Send')

  // The search box hangs in the same corner; the chip makes room for it.
  await page.keyboard.press('Control+Shift+F')
  const search = (await page.locator('[data-terminal-search]').boundingBox())!
  expect(search.height).toBeGreaterThan(30)
  await expect.poll(() => under('[data-terminal-search]')).toBeGreaterThan(0)
})
