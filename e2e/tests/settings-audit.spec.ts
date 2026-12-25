import { test, expect, type Page } from '@playwright/test'

// Settings → Audit Log: who signed in, in words, before the shells and the
// changes. Mocked API.
test.use({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })

const longPath = '/api/v1/docker/compose/a-project-with-a-rather-long-name/healthcheck/a-service-with-a-long-name-too'
const login = { id: 3, username: 'admin', method: 'POST', path: '/api/v1/auth/login#success', status: 200, ip: '192.0.2.10', node_id: '', created_at: '2026-11-01T04:00:00Z' }
const tried = { ...login, id: 2, username: 'root', path: '/api/v1/auth/login#unknown_user', status: 401, ip: '198.51.100.7' }
const entry = { id: 1, username: 'admin', method: 'POST', path: longPath, status: 200, ip: '192.0.2.10', node_id: '', created_at: '2026-11-01T03:00:00Z' }

async function mock(page: Page, { fail = () => false } = {}) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    if (path === '/audit/logs' && fail()) {
      await route.fulfill({ status: 500, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'database is locked' } } })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/audit/logs') data = { auth: { logs: [login, tried], total: 2 }, shell: { logs: [], total: 0 }, change: { logs: [entry], total: 1 } }[url.searchParams.get('kind') ?? '']
    await route.fulfill({ json: { success: true, data } })
  })
}

const log = (page: Page) => page.getByRole('region', { name: 'Audit Log' })

test('it opens on who signed in and who tried, in words', async ({ page }) => {
  await mock(page)
  await page.goto('/settings?tab=audit')
  const rows = log(page).getByRole('listitem')
  await expect(rows).toHaveCount(2)
  await expect(rows.nth(0)).toContainText('Signed in')
  await expect(rows.nth(0)).toContainText('192.0.2.10')
  await expect(rows.nth(1)).toContainText('Refused · wrong username or password')
  await expect(rows.nth(1)).toContainText('198.51.100.7 · root')
  await log(page).getByText('Terminal', { exact: true }).click()
  await expect(log(page)).toContainText('Nothing here yet')
})

for (const width of [1280, 360]) {
  test(`at ${width}px the whole path of a change is shown`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await mock(page)
    await page.goto('/settings?tab=audit')
    await log(page).getByText('Changes', { exact: true }).click()
    const row = log(page).getByRole('listitem')
    await expect(row).toContainText(`POST ${longPath.replace('/api/v1', '')}`)
    expect(await row.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  })
}

test('a log that could not be read says so, with a retry', async ({ page }) => {
  let failing = true
  await mock(page, { fail: () => failing })
  await page.goto('/settings?tab=audit')
  await expect(page.getByText('Failed to load audit logs')).toBeVisible()
  await expect(page.getByText('Nothing here yet')).toHaveCount(0)
  failing = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(log(page).getByRole('listitem')).toHaveCount(2)
})
