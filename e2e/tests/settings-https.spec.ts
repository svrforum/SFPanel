import { test, expect, type Page } from '@playwright/test'
import en from '../../web/src/i18n/locales/en.json'
import { servedOverHttps } from './helpers'

// Settings › HTTPS Certificate: getting the panel's certificate onto the
// device in hand first, and what it is behind a press. It drew nothing at all
// on a panel over plain HTTP and on one with its owner's certificate, and the
// one fingerprint it showed never matched the one the SFPanel app asks an
// operator to compare. Mocked API.

const served = 'AA:BB:CC:01'
const installed = 'DD:EE:FF:02'
const managed = {
  enabled: true, managed: true, fingerprint: served, not_after: '2027-12-01T00:00:00Z', dns_names: ['alpha-node'], ip_addresses: ['192.0.2.10'],
  ca_subject: 'SFPanel Local CA', ca_fingerprint: installed, ca_not_after: '2036-12-01T00:00:00Z', days_until_renew: 250,
}
const nodes = ['alpha-node', 'beta-node'].map((name) => ({
  id: name, name, role: 'voter', status: 'online', api_address: '192.0.2.10:3628', grpc_address: '192.0.2.10:3629', joined_at: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z',
}))

async function open(page: Page, tls: object | null, { origin = '', cluster = false, node = '' } = {}) {
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
  })
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname.replace('/api/v1', '')
    if (path === '/system/tls' && tls === null) return // the answer is still on its way
    const data = path === '/system/tls' ? tls
      : path === '/auth/setup-status' ? { setup_required: false }
      : path === '/cluster/status' ? (cluster ? { enabled: true, name: 'lab', node_count: 2, leader_id: 'alpha-node', local_id: 'alpha-node', is_leader: true } : { enabled: false })
      : path === '/cluster/nodes' ? { nodes }
      : path === '/cluster/overview' ? { name: 'lab', node_count: 2, leader_id: 'alpha-node', nodes, metrics: [] }
      : {}
    await route.fulfill({ json: { success: true, data } })
  })
  await page.goto(`${origin}/settings?tab=https${node && `&node=${node}`}`)
}

const main = (page: Page) => page.locator('main')

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1' })

  test('the file and what to do with it there come first', async ({ page }) => {
    await open(page, managed)
    await expect(main(page).getByRole('heading', { name: en.certificate.title })).toBeVisible()
    await expect(main(page).getByText(en.certificate.ios.steps)).toBeVisible()
    await expect(main(page).getByText(en.certificate.android.steps)).toBeHidden()
    const get = main(page).getByRole('button', { name: en.certificate.get })
    expect((await get.boundingBox())!.y).toBeLessThan(500)
    await main(page).getByText(en.certificate.others).click()
    await expect(main(page).getByText(en.certificate.android.steps)).toBeVisible()
    expect(await main(page).evaluate((m) => m.scrollWidth - m.clientWidth)).toBe(0)
  })
})

test('the two certificates are told apart, the served one by the words the app uses', async ({ page }) => {
  await open(page, managed)
  await expect(main(page).getByText(served)).toBeHidden()
  await main(page).getByText('Details', { exact: true }).click()
  // The app says: Settings › HTTPS Certificate › Details, "The certificate this server sends".
  const block = (name: string) => main(page).locator('section').filter({ has: page.getByRole('heading', { name, exact: true }) }).last()
  await expect(block('The certificate this server sends').getByText(served)).toBeVisible()
  await expect(block('The certificate this server sends').getByText('192.0.2.10')).toBeVisible()
  await expect(block(en.settings.tls.authorityFile).getByText(installed)).toBeVisible()
  await expect(block(en.settings.tls.authorityFile).getByText(served)).toHaveCount(0)
})

test('a server older than the second fingerprint shows no wrong one', async ({ page }) => {
  await open(page, { ...managed, fingerprint: undefined })
  await main(page).getByText('Details', { exact: true }).click()
  await expect(main(page).getByText(installed)).toHaveCount(1)
  await expect(main(page).getByText(en.settings.tls.fingerprint)).toHaveCount(1)
})

test('a panel over plain HTTP says how HTTPS is turned on', async ({ page }) => {
  await open(page, { enabled: false, managed: false })
  await expect(main(page).getByText(en.settings.tls.http)).toBeVisible()
  // As it goes into the file, its indentation kept.
  expect(await main(page).getByText('enabled: true').innerText()).toBe('  tls:\n    enabled: true')
})

test('behind a proxy that serves HTTPS nothing is missing', async ({ page, baseURL }) => {
  const origin = await servedOverHttps(page, baseURL!)
  await open(page, { enabled: false, managed: false }, { origin })
  await expect(main(page).getByText(en.settings.tls.proxied)).toBeVisible()
  await expect(main(page).getByText(en.settings.tls.http)).toHaveCount(0)
})

test('a proxy in front of this panel says nothing of another server', async ({ page, baseURL }) => {
  const origin = await servedOverHttps(page, baseURL!)
  await open(page, { enabled: false, managed: false }, { origin, cluster: true, node: 'beta-node' })
  await expect(main(page).getByText(en.settings.tls.http)).toBeVisible()
})

test("the owner's own certificate is not the panel's to hand out", async ({ page }) => {
  await open(page, { enabled: true, managed: false })
  await expect(main(page).getByText(en.settings.tls.own)).toBeVisible()
  await expect(main(page).getByRole('button', { name: en.certificate.get })).toHaveCount(0)
})

test('until the answer is there the page says that it is loading', async ({ page }) => {
  await open(page, null)
  await expect(main(page).locator('[data-loading]')).toBeVisible()
})

test('in a cluster each server has its own, and a renewal that is due is said', async ({ page }) => {
  await open(page, { ...managed, days_until_renew: 0 }, { cluster: true })
  await expect(main(page).getByText(en.certificate.cluster)).toBeVisible()
  await expect(main(page).getByText(en.settings.tls.renewPending)).toBeVisible()
})
