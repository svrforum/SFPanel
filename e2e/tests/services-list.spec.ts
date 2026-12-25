import { test, expect, type Page } from '@playwright/test'

// The Services list. Units were sorted by name alone, so the two that failed
// sat somewhere among a couple of hundred; the badges said "running" and
// "enabled" under filters that said "Running"; and a list read that failed
// raised an "Action failed" toast at every 15-second poll. Mocked API.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const unit = (name: string, active_state: string, sub_state: string, enabled: string) => ({
  name, description: `${name} fixture`, load_state: 'loaded', active_state, sub_state, enabled,
})
const services = [
  unit('apache2.service', 'inactive', 'dead', 'disabled'),
  unit('cron.service', 'active', 'running', 'enabled'),
  unit('zfs-mount.service', 'failed', 'failed', 'enabled'),
  unit('backup.service', 'active', 'exited', 'static'),
  // Named by another unit and not on this server.
  { ...unit('firewalld.service', 'inactive', 'dead', 'unknown'), load_state: 'not-found' },
]

async function open(page: Page, listing: () => { status: number; json: unknown }) {
  await page.clock.install()
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    if (path === '/system/services') {
      const { status, json } = listing()
      await route.fulfill({ status, json })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/services')
}

const listed = { status: 200, json: { success: true, data: { services, total: services.length } } }

const rowOf = (page: Page, name: string) => page.getByRole('list', { name: 'Services' }).getByRole('listitem').filter({ hasText: name })

test('says what failed, puts it first with its log beside it, and leaves out what is not here', async ({ page }) => {
  await open(page, () => listed)
  await expect(page.getByText('1 service has failed')).toBeVisible()
  const rows = page.getByRole('list', { name: 'Services' }).getByRole('listitem')
  await expect(rows).toHaveCount(4)
  await expect(rows.nth(0)).toContainText('zfs-mount.service')
  await expect(rows.nth(1)).toContainText('cron.service')

  await expect(rowOf(page, 'zfs-mount').getByText('Failed', { exact: true })).toHaveAttribute('title', 'failed')
  await expect(rowOf(page, 'zfs-mount')).toContainText('At boot: starts')
  await expect(rowOf(page, 'apache2').getByText('Stopped', { exact: true })).toHaveAttribute('title', 'dead')
  await expect(rowOf(page, 'backup').getByText('Finished', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: /^View the log of/ })).toHaveCount(1)

  // Each filter says how many units choosing it would show.
  await expect(page.getByRole('button', { name: 'Failed 1' })).toHaveAttribute('aria-pressed', 'false')
  await page.getByRole('button', { name: 'Stopped 1' }).click()
  await expect(rows).toHaveCount(1)
  await expect(rows.first()).toContainText('apache2.service')
})

// systemctl start answers before a program that ends at once has ended.
test('a service that starts and stops at once is not called started', async ({ page }) => {
  await open(page, () => listed)
  await page.route('**/api/v1/system/services/apache2.service/start', (route) => route.fulfill({ json: { success: true, data: { message: 'x', active_state: 'failed', sub_state: 'failed' } } }))
  await page.getByRole('button', { name: 'Actions for apache2.service' }).click()
  await page.getByRole('menuitem', { name: 'Start', exact: true }).click()
  await expect(page.getByText('It started and stopped at once')).toBeVisible()
  await expect(page.getByText('Service started')).toHaveCount(0)
})

test('a search that finds nothing offers to clear itself', async ({ page }) => {
  await open(page, () => listed)
  await page.getByRole('searchbox', { name: 'Search services' }).fill('nothing-like-this')
  await expect(page.getByText('No service matches this search or filter.')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Look in Containers' })).toHaveAttribute('href', '/docker/containers?search=nothing-like-this')
  await page.getByRole('button', { name: 'Clear search and filter' }).click()
  await expect(rowOf(page, 'cron.service')).toBeVisible()
})

test('a list read that fails keeps the list under a note, without a toast', async ({ page }) => {
  let down = false
  await open(page, () => down
    ? { status: 500, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'systemctl timed out' } } }
    : listed)
  await expect(rowOf(page, 'cron.service')).toBeVisible()

  down = true
  await page.clock.runFor(16_000)
  const note = page.getByRole('status').filter({ hasText: 'Could not refresh' })
  await expect(note).toContainText('systemctl timed out')
  // Sixteen seconds old: nothing to say yet of its age.
  await expect(note).not.toContainText('ago')
  await expect(rowOf(page, 'cron.service')).toBeVisible()
  await expect(page.getByText('Action failed')).toHaveCount(0)

  // Past three minutes it says how old the list is, too.
  await page.clock.runFor(190_000)
  await expect(note).toContainText(/Could not refresh · from 3 minutes ago/)

  down = false
  await note.getByRole('button', { name: 'Retry' }).click()
  await expect(note).toHaveCount(0)
})

// Where Home and a message lead for a service that failed.
test('an address that names a unit opens its log, and closing it leaves the list', async ({ page }) => {
  await open(page, () => listed)
  await page.goto('/services?service=zfs-mount.service')
  await expect(page.getByRole('dialog')).toContainText('zfs-mount.service')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page).toHaveURL(/\/services$/)
})
