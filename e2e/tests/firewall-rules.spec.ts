import { test, expect, type Page } from '@playwright/test'

// #110. A lockout refusal showed the server's English, ?force=true and all;
// every rule seemed to appear twice, its IPv6 copy unmarked; and the port field
// refused the "80, 443" its own example shows. REST is a fixture; `posts`
// records what the page sends.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const rules = [
  { number: 1, to: '22/tcp', action: 'ALLOW IN', from: 'Anywhere', v6: false },
  { number: 2, to: '22/tcp', action: 'ALLOW IN', from: 'Anywhere', v6: true },
]
const ok = { status: 200, json: { success: true, data: {} } }

const ufwStatus = { active: true, default_incoming: 'deny', default_outgoing: 'allow' }

// The rules turning it on applies: ufw lists none while it is off.
const OFF = { active: false, default_incoming: '', default_outgoing: '', installed: true, manager: 'ufw' }
const pending = ["allow 22/tcp comment 'SSH'", 'allow from 192.0.2.0/24']

async function open(page: Page, answer: (path: string) => { status: number; json: unknown } = () => ok, status: unknown = ufwStatus, waitForRules = true) {
  const posts: { path: string; body: string }[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.replace('/api/v1', '')
    if (req.method() === 'POST') {
      posts.push({ path, body: req.postData() ?? '' })
      const { status, json } = answer(path)
      await route.fulfill({ status, json })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/firewall/status') data = status
    else if (path === '/firewall/rules') data = (status as { active: boolean }).active ? { rules, total: rules.length } : { rules: [], total: 0, pending }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto('/firewall/rules')
  if (waitForRules) await expect(page.getByRole('row', { name: /22\/tcp/ })).toHaveCount(2)
  return posts
}

test('an IPv6 rule is marked as one', async ({ page }) => {
  await open(page)
  await expect(page.getByText('IPv6', { exact: true }).filter({ visible: true })).toHaveCount(1)
})

test('a lockout refusal is worded in the panel language', async ({ page }) => {
  await open(page, (path) => path === '/firewall/enable'
    ? { status: 409, json: { success: false, error: { code: 'UFW_LOCKOUT', message: 'Enabling UFW with no ALLOW rule for SSH (port 22) or the panel port would lock you out. Add an allow rule first, or pass ?force=true to confirm.' } } }
    : ok, OFF, false)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click()
  const lockout = page.getByRole('dialog').filter({ hasText: 'This change may lock you out' })
  await expect(lockout.getByText(/This change would block incoming SSH \(22\) or panel access/)).toBeVisible()
  await expect(lockout.getByText(/Only proceed if you are sure you can still reach this server/)).toBeVisible()
  await expect(page.getByText(/force=true/)).toHaveCount(0)
})

// SSH was allowed, so the firewall went on in silence and the panel was gone.
// The refusal names which way in would close.
for (const { ports, says } of [
  { ports: '3628', says: "No rule allows the panel's port (3628)." },
  { ports: '22', says: 'No rule allows SSH (22).' },
  { ports: '22, 3628', says: "No rule allows SSH (22) or the panel's port (3628)." },
]) {
  test(`turning the firewall on says that ${ports} would close`, async ({ page }) => {
    await open(page, (path) => path === '/firewall/enable'
      ? { status: 409, json: { success: false, error: { code: 'UFW_LOCKOUT', message: 'x', details: { access_ports: ports, panel_port: '3628' } } } }
      : ok, OFF, false)
    await page.getByRole('button', { name: 'Turn on' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click()
    await expect(page.getByRole('dialog').filter({ hasText: 'This change may lock you out' }).getByText(says)).toBeVisible()
  })
}

test('a port list is sent the way ufw takes it', async ({ page }) => {
  const posts = await open(page)
  await page.getByRole('button', { name: 'Add Rule' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Port').fill('80, 443')
  await dialog.getByRole('button', { name: 'Add Rule' }).click()
  await expect.poll(() => posts.find(p => p.path === '/firewall/rules')?.body ?? '').toContain('"port":"80,443"')
})

// A Proxmox host's firewall is pve-firewall. The page said "Inactive" and
// offered to enable ufw, whose default deny would cut the web UI on 8006.
test('a Proxmox host shows pve-firewall and no ufw controls', async ({ page }) => {
  await open(page, () => ok, {
    active: false, default_incoming: '', default_outgoing: '', installed: false, manager: 'pve-firewall',
    pve: { enabled: false, running: true, raw: 'Status: disabled/running' },
  }, false)
  await expect(page.getByRole('heading', { name: 'Firewall is managed by Proxmox' })).toBeVisible()
  await expect(page.getByText('Datacenter firewall')).toBeVisible()
  await expect(page.getByText('Disabled', { exact: true })).toBeVisible()
  // In the page: the menu has an entry of the same name.
  await expect(page.getByRole('main').getByText('Running', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the Proxmox web UI' })).toHaveAttribute('href', /^https:\/\/[^/]+:8006$/)
  await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Add Rule' })).toHaveCount(0)
})

test('without ufw the page says it is not installed', async ({ page }) => {
  await open(page, () => ok, { active: false, default_incoming: '', default_outgoing: '', installed: false, manager: 'none' }, false)
  await expect(page.getByText(/ufw is not installed on this host/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Turn on' })).toHaveCount(0)
})

// Only the lockout guard can be forced. Proxmox's refusal is a 409 too, and
// offering "Proceed anyway" for it would only get the same answer again.
test('a Proxmox refusal is not offered as a lockout to force', async ({ page }) => {
  await open(page, (path) => path === '/firewall/enable'
    ? { status: 409, json: { success: false, error: { code: 'FIREWALL_MANAGED_BY_PVE', message: "This host's firewall is managed by Proxmox VE (pve-firewall)." } } }
    : ok, OFF, false)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click()
  await expect(page.getByText(/Change it in the Proxmox web UI \(:8006\) under Datacenter → Firewall/)).toBeVisible()
  await expect(page.getByRole('dialog').filter({ hasText: 'This change may lock you out' })).toHaveCount(0)
})

test('a lockout of the Proxmox web UI says so', async ({ page }) => {
  await open(page, (path) => path === '/firewall/enable'
    ? { status: 409, json: { success: false, error: { code: 'UFW_LOCKOUT', message: 'Enabling UFW with no ALLOW rule for the Proxmox web UI (port 8006) would cut this node\'s management.', details: { port: '8006' } } } }
    : ok, OFF, false)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click()
  const lockout = page.getByRole('dialog').filter({ hasText: 'This change may lock you out' })
  await expect(lockout.getByText(/would block the Proxmox web UI \(8006\)/)).toBeVisible()
})

// On a phone a rule is a row of two lines: what it is about and what it does,
// then where from and why. Its buttons stand beside it, a finger wide.
test('on a phone a rule reads as two lines with its buttons beside it', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await open(page, () => ok, ufwStatus, false)
  const rows = page.getByRole('main').getByRole('list', { name: 'Firewall Rules' }).getByRole('listitem')
  await expect(rows).toHaveCount(2)
  await expect(rows.first()).toContainText('22/tcp')
  await expect(rows.first()).toContainText('#1 · From Anywhere')
  await expect(rows.nth(1)).toContainText('v6')
  const row = (await rows.first().boundingBox())!
  expect(row.height).toBeLessThanOrEqual(72)
  const del = (await rows.first().getByRole('button', { name: /Delete/ }).boundingBox())!
  expect(Math.min(del.width, del.height)).toBeGreaterThanOrEqual(44)
  expect(del.x + del.width).toBeLessThanOrEqual(row.x + row.width)
  // What the rule says ends where the buttons begin.
  const words = (await rows.first().getByText('Anywhere').boundingBox())!
  expect(words.x + words.width).toBeLessThanOrEqual(del.x)
})

// Off, the page said "Default incoming: deny" and "0 rules", and a rule added
// meanwhile did not show.
test('off, it says what that means and lists the rules that wait', async ({ page }) => {
  await open(page, () => ok, OFF, false)
  await expect(page.getByText('The firewall is off. Anyone on the network can connect to the open ports.')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Rules waiting for the firewall: 2' }).getByRole('listitem')).toHaveText(pending)
  await expect(page.getByText('No firewall rules')).toHaveCount(0)
  await expect(page.getByText('Default Incoming')).toHaveCount(0)
})

// SSH, the panel, then the cluster: each was refused in its turn, and each took
// a rule typed by hand.
test('a refusal can allow every port that is needed and go on', async ({ page }) => {
  let refused = false
  const posts = await open(page, (path) => {
    if (path !== '/firewall/enable' || refused) return ok
    refused = true
    return { status: 409, json: { success: false, error: { code: 'UFW_LOCKOUT', message: 'x', details: { access_ports: '22, 3628', panel_port: '3628', ports: '22, 3628, 3629' } } } }
  }, OFF, false)
  await page.getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('button', { name: 'Allow them and turn on' }).click()
  await expect(page.locator('[data-sonner-toast]').filter({ hasText: 'The firewall is on' })).toBeVisible()
  expect(posts.map((p) => (p.body ? `${p.path} ${JSON.parse(p.body).action} ${JSON.parse(p.body).port}` : p.path)))
    .toEqual(['/firewall/enable', '/firewall/rules allow 22', '/firewall/rules allow 3628', '/firewall/rules allow 3629', '/firewall/enable'])
  await expect(page.getByRole('dialog')).toHaveCount(0)
})
