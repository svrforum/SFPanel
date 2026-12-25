import { test, expect, type Page } from '@playwright/test'

// #112. A rule pinned to a container's address blocks nothing once the
// container is handed another one, as a reboot does. The server marks such a
// rule stale; the page must say so, and must not count it towards a port with
// the same number being blocked. REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

async function open(page: Page, firewall: unknown) {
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
    else if (path === '/firewall/docker') data = firewall
    else if (path === '/firewall/status') data = { active: true, default_incoming: 'deny', default_outgoing: 'allow', installed: true, manager: 'ufw' }
    else if (path === '/firewall/rules') data = { rules: [], total: 0 }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/firewall/rules')
}

// The container behind the port came back with another address: the server
// lists the rule by the container's port.
test('a rule tied to an old container address is shown as not blocking', async ({ page }) => {
  await open(page, { ports: [], rules: [
    { number: 1, port: 443, protocol: 'tcp', source: '', action: 'drop', stale: true },
    { number: 2, port: 8080, protocol: 'tcp', source: '192.0.2.0/24', action: 'accept' },
  ] })
  await expect(page.getByRole('alert')).toContainText('1 rule(s) are tied to container addresses that no longer serve their ports')
  const rows = page.getByRole('list', { name: 'Container port rules' }).getByRole('listitem')
  await expect(rows.nth(0)).toContainText('443 tcpNot blocking')
  await expect(rows.nth(1)).toContainText('192.0.2.0/24')
  await expect(rows.nth(1)).toContainText('Accept')
})

test('without such a rule, or without Docker, nothing is said of them', async ({ page }) => {
  await open(page, { ports: [], rules: [], docker_installed: false })
  await expect(page.getByText('No firewall rules')).toBeVisible()
  await expect(page.getByText('Container port rules')).toHaveCount(0)
  await expect(page.getByRole('alert')).toHaveCount(0)
})
