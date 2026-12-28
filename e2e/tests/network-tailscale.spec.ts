import { test, expect, type Page } from '@playwright/test'

// Accepting a peer's route over the LAN this host is on sent its replies to
// that LAN into the tunnel. The server refuses it with the peer and prefix;
// the page asks, and only then accepts anyway. REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const status = {
  installed: true, daemon_running: true, version: '1.96.4', backend_state: 'Running',
  self: { hostname: 'pve1', tailscale_ip: '100.64.0.1', tailscale_ipv6: '', online: true, os: 'linux', exit_node_option: false },
  tailnet_name: 'example.ts.net', magic_dns_suffix: 'example.ts.net', auth_url: '',
  accept_routes: false, advertise_exit_node: false, current_exit_node: '',
}

async function open(page: Page) {
  const puts: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    if (path === '/network/tailscale/preferences') {
      puts.push(url.search)
      if (url.search !== '?force=true') {
        await route.fulfill({ status: 409, json: { success: false, error: {
          code: 'TAILSCALE_ROUTE_OVERLAP', message: 'router1 routes 192.0.2.0/24, which overlaps a network this host is directly on.',
          details: { prefix: '192.0.2.0/24', peer: 'router1' },
        } } })
        return
      }
      await route.fulfill({ json: { success: true, data: { message: 'Preferences updated' } } })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/network/tailscale/status') data = status
    else if (path === '/network/tailscale/peers') data = [{ hostname: 'phone', tailscale_ip: '100.64.0.2', os: 'android', online: true, exit_node: false, exit_node_option: false, rx_bytes: 0, tx_bytes: 0 }]
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/network/tailscale')
  return puts
}

test('accepting a route over this host\'s LAN asks first', async ({ page }) => {
  const puts = await open(page)
  await page.getByRole('switch', { name: /Accept Subnet Routes/ }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('router1 advertises 192.0.2.0/24, which overlaps a network this host is directly on')
  await dialog.getByRole('button', { name: 'Accept anyway' }).click()
  await expect.poll(() => puts).toEqual(['', '?force=true'])
})

test('declining leaves the routes alone', async ({ page }) => {
  const puts = await open(page)
  await page.getByRole('switch', { name: /Accept Subnet Routes/ }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(puts).toEqual([''])
})

// Disconnect ran on one tap while Logout asked: over Tailscale, it is the tap
// that cuts the operator's own way in.
test('Disconnect asks first, and says it can cut this panel off', async ({ page }) => {
  await open(page)
  const downs: string[] = []
  await page.route('**/api/v1/network/tailscale/down', async route => {
    downs.push(route.request().method())
    await route.fulfill({ json: { success: true, data: { message: 'Tailscale disconnected' } } })
  })
  await page.getByRole('button', { name: 'Disconnect', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Disconnect Tailscale' })
  await expect(dialog).toContainText('If you reach this panel over Tailscale, you are cut off at once')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  expect(downs).toEqual([])
  // The page behind answers to its names while the dialog is still leaving.
  await expect(dialog).toHaveCount(0)

  await page.getByRole('button', { name: 'Disconnect', exact: true }).click()
  await page.getByRole('dialog', { name: 'Disconnect Tailscale' }).getByRole('button', { name: 'Disconnect' }).click()
  await expect.poll(() => downs).toEqual(['POST'])
})

// They were the first things on a phone, over the network it may have come in by.
test('Disconnect and Logout stand after the devices', async ({ page }) => {
  await open(page)
  const device = page.getByRole('list').filter({ hasText: 'phone' }).getByRole('listitem')
  await expect(device).toContainText('100.64.0.2 · android')
  const y = async (l: import('@playwright/test').Locator) => (await l.boundingBox())!.y
  expect(await y(page.getByRole('main').getByRole('button', { name: 'Logout' }))).toBeGreaterThan(await y(device))
  await expect(page.getByRole('button', { name: /update/i })).toHaveCount(0)
})
