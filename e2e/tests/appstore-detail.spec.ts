import { test, expect, type Page } from '@playwright/test'

// The app detail dialog renders the app's upstream README. Its relative
// addresses resolved against the panel (404s), a badge inside a link came out
// as its markdown, every re-render rebuilt its images (hundreds of repeated
// 404s while an install streamed), and a long code line pushed the dialog's
// content past its right edge. REST is a fixture; the README host is routed.
test.use({ viewport: { width: 1440, height: 900 }, locale: 'en-US' })

const RAW = 'https://raw.githubusercontent.com/example/kuma/master/'
const README = [
  '<div align="center">',
  '  <img src="./public/icon.svg" width="128" alt="Example Logo" />',
  '</div>',
  '',
  '# Example',
  '',
  '[![Sponsors](https://img.shields.io/github/sponsors/example)](https://github.com/sponsors/example) [Quick start](#-quick-start)',
  '',
  '```bash',
  'docker run -d --restart=always -p 3001:3001 -v example-data:/app/data --name example-service --health-cmd "curl -f http://localhost:3001" example/image:2',
  '```',
  '',
].join('\n')

function app(id: string, extra: Record<string, unknown> = {}) {
  return {
    id, name: id, description: { ko: '예시', en: 'Example' }, category: 'monitoring', version: '1.0.0',
    website: 'https://example.com', source: 'https://github.com/example/kuma', ports: [3001],
    env: [{ key: 'PORT', label: { ko: '외부 포트', en: 'External Port' }, type: 'port', default: '3001' }],
    features: [
      { title: { ko: '가', en: 'Alerts' }, description: { ko: '가', en: 'Alerts over many channels' } },
      { title: { ko: '나', en: 'Status pages' }, description: { ko: '나', en: 'Public status pages' } },
    ],
    installed: false,
    ...extra,
  }
}

async function mock(page: Page, detail: Record<string, unknown>) {
  const readmeRequests: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === `/appstore/apps/${(detail.app as { id: string }).id}`) data = detail
    else if (path === '/appstore/apps') data = [detail.app]
    else if (path === '/appstore/categories' || path.startsWith('/appstore/installed')) data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.route(`${RAW}**`, async route => { readmeRequests.push(route.request().url()); await route.fulfill({ status: 404, body: '' }) })
  await page.route('https://img.shields.io/**', route => route.fulfill({ status: 200, contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="80" height="20"/>' }))
  await page.routeWebSocket(/\/ws\//, () => {})
  return readmeRequests
}

test('the README resolves against its repository and renders a linked badge', async ({ page }) => {
  const panelPaths: string[] = []
  page.on('request', r => { const u = new URL(r.url()); if (u.origin === new URL(page.url() || 'http://x').origin && u.pathname.includes('/public/icon.svg')) panelPaths.push(u.pathname) })
  const requests = await mock(page, { app: app('example'), compose: 'services: {}\n', readme: README, readme_base_url: RAW, installed: false })
  await page.goto('/appstore/example')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: 'Example', exact: true }).last()).toBeVisible()
  await expect.poll(() => requests).toContain(`${RAW}public/icon.svg`)
  expect(panelPaths).toEqual([])
  await expect(dialog.locator('img[src="https://img.shields.io/github/sponsors/example"]')).toHaveCount(1)
  await expect(dialog).not.toContainText('![Sponsors]')
  await expect(dialog.getByText('Quick start')).toBeVisible()
  await expect(dialog.locator('a[href^="#"]')).toHaveCount(0)
})

test('re-rendering the dialog does not request the README images again', async ({ page }) => {
  const requests = await mock(page, { app: app('example'), compose: 'services: {}\n', readme: README, readme_base_url: RAW, installed: false })
  await page.goto('/appstore/example')
  await expect.poll(() => requests.length).toBe(1)
  const toggle = page.getByRole('dialog').getByRole('button', { name: /Docker Compose/ })
  for (let i = 0; i < 4; i++) await toggle.click()
  await page.waitForTimeout(500)
  expect(requests).toEqual([`${RAW}public/icon.svg`])
})

test('a long README line does not push the dialog past its right edge', async ({ page }) => {
  await mock(page, { app: app('example'), compose: 'services: {}\n', readme: README, readme_base_url: RAW, installed: false })
  await page.goto('/appstore/example')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('button', { name: /Docker Compose/ })).toBeVisible()
  const sizes = await dialog.evaluate(d => ({ scroll: d.scrollWidth, client: d.clientWidth, right: d.getBoundingClientRect().right, content: (d.querySelector('.space-y-6') as HTMLElement).getBoundingClientRect().right }))
  expect(sizes.scroll).toBeLessThanOrEqual(sizes.client)
  expect(sizes.content).toBeLessThanOrEqual(sizes.right)
})

// The address is the app's own: an app that serves TLS itself opens at
// https:// though this panel is plain HTTP.
test('an app that serves TLS itself is opened over https', async ({ page }) => {
  const tls = app('tls-app', { scheme: 'https', ports: [81], env: [{ key: 'UI_PORT', label: { ko: 'UI', en: 'UI port' }, type: 'port', default: '81' }] })
  await mock(page, { app: tls, compose: 'services: {}\n', readme: '', installed: false })
  await page.goto('/appstore/tls-app')
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: /^Install/ }).first().click()
  await expect(dialog.getByText(/^https:\/\/localhost:81$/)).toBeVisible()
})

// A detail that failed to load read "No apps found" in the dialog, with
// nothing to try next.
test('a detail that fails to load says so and offers a retry', async ({ page }) => {
  await mock(page, { app: app('example'), compose: 'services: {}\n', readme: '', installed: false })
  let fail = true
  await page.route('**/api/v1/appstore/apps/example', async (route) => {
    if (fail) await route.fulfill({ status: 502, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'catalog fetch timed out' } } })
    else await route.fallback()
  })
  await page.goto('/appstore/example')
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('Could not load the app details')).toBeVisible()
  await expect(dialog.getByText('catalog fetch timed out')).toBeVisible()
  await expect(dialog.getByText('No apps found')).toHaveCount(0)
  fail = false
  await dialog.getByRole('button', { name: 'Retry' }).click()
  await expect(dialog.getByRole('heading', { name: 'example', exact: true }).last()).toBeVisible()
  await expect(dialog.getByText('Could not load the app details')).toHaveCount(0)
})

// The folder was named /opt/stacks, the default, whatever server.stacks_path said.
// The install form reads the folder off the overview the page already has; a node too old to
// send it leaves the setting named.
for (const [node, overview, path] of [
  ['a node that sends the folder', { version: 'review', stacks_path: '/srv/stacks' }, 'Installs to /srv/stacks/example'],
  ['an older node', { version: 'review' }, 'Installs to the example folder in the server.stacks_path folder (/opt/stacks by default).'],
] as const) {
  test(`the install form names the folder installs go in: ${node}`, async ({ page }) => {
    await mock(page, { app: app('example'), compose: 'services: {}\n', readme: '', installed: false })
    await page.route('**/api/v1/system/overview**', route => route.fulfill({ json: { success: true, data: overview } }))
    await page.goto('/appstore/example')
    await page.getByRole('dialog').getByRole('button', { name: 'Install', exact: true }).click()
    await expect(page.getByText(path, { exact: true })).toBeVisible()
  })
}

// An install pulls images for minutes and the dialog could not be closed until
// it ended. The server finishes an install whether or not anyone is reading,
// so the dialog can now be left: the install's lines move to the shell's chip.
test('an install is set aside: the dialog closes and the chip carries it to its end', async ({ page }) => {
  await mock(page, { app: app('example'), compose: 'services: {}\n', readme: '', installed: false })
  let release = () => {}
  const held = new Promise<void>((resolve) => { release = resolve })
  let installs = 0
  await page.route('**/api/v1/appstore/apps/example/install', async (route) => {
    installs += 1
    await held
    await route.fulfill({
      status: 200, contentType: 'text/event-stream',
      body: 'data: {"stage":"pull","message":"Pulling images...","success":true}\n\ndata: {"stage":"done","message":"Installation complete","success":true,"done":true}\n\n',
    })
  })
  await page.goto('/appstore/example')
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Install', exact: true }).click()
  // The form's own button, below the one that opened it.
  await dialog.getByRole('button', { name: 'Install', exact: true }).last().click()
  await expect.poll(() => installs).toBe(1)
  const chip = page.locator('[data-output-tray]')
  await expect(chip).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Set aside' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(chip).toContainText('Installing example')
  await expect(chip).toContainText('Operation in progress')

  release()
  await expect(chip).toContainText('Operation completed')
  await chip.click()
  await expect(page.getByRole('dialog').locator('pre')).toContainText('✅ Installation complete')
})

test('an install watched to its end in the dialog leaves no chip behind', async ({ page }) => {
  await mock(page, { app: app('example'), compose: 'services: {}\n', readme: '', installed: false })
  await page.route('**/api/v1/appstore/apps/example/install', (route) => route.fulfill({
    status: 200, contentType: 'text/event-stream',
    body: 'data: {"stage":"done","message":"Installation complete","success":true,"done":true}\n\n',
  }))
  await page.goto('/appstore/example')
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Install', exact: true }).click()
  // The form's own button, below the one that opened it.
  await dialog.getByRole('button', { name: 'Install', exact: true }).last().click()
  await expect(dialog.getByText('Installation complete').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(page.locator('[data-output-tray]')).toHaveCount(0)
})

// Its ports, logs, update and delete are the stack page's. The store had a
// second way to remove it, which took the data unless told otherwise.
for (const state of [{ installed: true }, { installed: false, stack_exists: true }]) {
  test(`an app whose stack is there leads to it: ${JSON.stringify(state)}`, async ({ page }) => {
    await mock(page, { app: app('example'), compose: 'services: {}\n', readme: '', ...state } as never)
    await page.goto('/appstore/example')
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('link', { name: 'Open stack', exact: true })).toHaveAttribute('href', '/docker/stacks/example')
    await expect(dialog.getByRole('button', { name: /^(Install|Uninstall)/ })).toHaveCount(0)
  })
}
