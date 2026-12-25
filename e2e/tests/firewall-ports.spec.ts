import { test, expect, type Page } from '@playwright/test'

// Firewall › Open Ports: every port with one answer, who can connect, and what
// opens or closes it. A port of a program is ufw's; one a container publishes
// passes ufw by and has a rule of its own. The old Port Map and container rule
// addresses open it. REST is a fixture.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const row = (o: Record<string, unknown> & { port: number }) => ({ proto: 'tcp', state: 'listening', firewall: null, containers: [], process: null, addresses: ['0.0.0.0', '::'], reach: 'anyone', ...o })
const box = (name: string, stack = '') => [{ id: `id-${name}`, name, stack }]
const ROWS = [
  row({ port: 22, process: { pid: 812, name: 'sshd' } }),
  row({ port: 53, proto: 'udp', process: { pid: 640, name: 'resolver' }, addresses: ['127.0.0.53'], reach: 'local' }),
  row({ port: 81, state: 'bound', containers: box('admin'), reach: 'blocked' }),
  row({ port: 3628, process: { pid: 1203, name: 'sfpanel' }, reach: 'only', reach_from: ['192.0.2.0/24', 'tailscale0'] }),
  row({ port: 8080, process: { pid: 9, name: 'docker-proxy' }, containers: [...box('web', 'site'), ...box('web', 'site')] }),
  row({ port: 9000, process: { pid: 77, name: 'metrics' }, reach: 'blocked' }),
]

const UFW = { active: true, default_incoming: 'deny', default_outgoing: 'allow', installed: true, manager: 'ufw' }
const PVE = { active: false, default_incoming: '', default_outgoing: '', installed: false, manager: 'pve-firewall' }

// `rows` is the port map; `afterRule` is what it says once a rule has been
// posted. `reads` records each read of the port map, true for one after a
// post: in dev, StrictMode reads it twice on mount, so only the reads after
// count. `statusDelay` holds the firewall status back that many milliseconds;
// `statusAnswered` says whether it has been answered yet.
async function open(
  page: Page,
  status: unknown,
  { at = '/firewall/ports', rows = ROWS, afterRule = rows, statusDelay = 0 }: { at?: string; rows?: unknown[]; afterRule?: unknown[]; statusDelay?: number } = {},
) {
  const posts: unknown[] = []
  const reads: boolean[] = []
  const answered = { status: false }
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
    localStorage.setItem('sfpanel-sidebar-collapsed', 'false')
  })
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.replace('/api/v1', '')
    if (req.method() !== 'GET' && path.startsWith('/firewall/')) {
      posts.push(path === '/firewall/rules' ? req.postDataJSON() : `${req.method()} ${path} ${req.postData() ?? ''}`.trim())
      await route.fulfill({ json: { success: true, data: { message: 'ok', output: '' } } })
      return
    }
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = { enabled: false }
    else if (path === '/system/portmap') {
      reads.push(posts.length > 0)
      data = posts.length > 0 ? afterRule : rows
    }
    else if (path === '/firewall/status') {
      if (statusDelay) await new Promise((r) => setTimeout(r, statusDelay))
      await route.fulfill({ json: { success: true, data: status } })
      answered.status = true
      return
    }
    else if (path === '/docker/containers') data = []
    else if (path === '/firewall/docker') data = { ports: [], rules: [{ number: 4, port: 81, protocol: 'tcp', source: '', action: 'drop' }] }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  await page.goto(at)
  return { posts, reads, statusAnswered: () => answered.status }
}

const ruleButtons = (page: Page) => page.getByRole('button', { name: /^Add rule for/ })
const line = (page: Page, port: number) => page.getByRole('main').getByRole('listitem').filter({ has: page.getByText(new RegExp(`^${port} (tcp|udp)$`)) })

test('a port says who can connect, and the closed and the local ones wait behind a line', async ({ page }) => {
  await open(page, UFW)
  await expect(page.getByText('The firewall is on. Ports you have not allowed are blocked.')).toBeVisible()
  const list = page.getByRole('list', { name: 'Open Ports' }).getByRole('listitem')
  await expect(list).toHaveCount(3)
  await expect(list.nth(0)).toContainText('22 tcpAnyonesshd')
  await expect(list.nth(1)).toContainText('Only 192.0.2.0/24, tailscale0')
  // Published on both address families, the container is there once.
  await expect(list.nth(2).getByRole('link')).toHaveText(['web'])
  await expect(line(page, 9000)).toHaveCount(0)
  await page.getByRole('button', { name: 'Blocked ports: 2' }).click()
  await expect(line(page, 9000)).toContainText('Blocked')
  await page.getByRole('button', { name: 'Ports used on this server only: 1' }).click()
  await expect(line(page, 53)).toContainText('This server only')
  // Nothing off the server reaches it, so there is nothing to allow or block.
  await expect(line(page, 53).getByRole('button')).toHaveCount(0)
})

// A ufw rule on a container's port did nothing: Docker forwards it first.
test('a container is blocked and opened with its own rule, a program with one of ufw', async ({ page }) => {
  const { posts } = await open(page, UFW)
  await expect(line(page, 8080).getByRole('button')).toHaveText(['Block'])
  await expect(line(page, 22).getByRole('button')).toHaveText(['Add Rule'])
  await page.getByRole('button', { name: 'Block 8080/TCP' }).click()
  await page.getByRole('dialog', { name: 'Block 8080/TCP' }).getByRole('button', { name: 'Block' }).click()
  await expect.poll(() => posts).toEqual(['POST /firewall/docker/rules {"port":8080,"protocol":"tcp","source":"","action":"drop"}'])
  await page.getByRole('button', { name: /^Blocked ports/ }).click()
  await page.getByRole('button', { name: 'Unblock 81/TCP' }).click()
  await expect.poll(() => posts[1]).toBe('DELETE /firewall/docker/rules/4')
})

test('a Proxmox host offers no rule for a port, also while it has not answered', async ({ page }) => {
  const { statusAnswered } = await open(page, PVE, { statusDelay: 1500 })
  await expect(line(page, 22)).toBeVisible()
  let polls = 0
  while (!statusAnswered()) {
    expect(await ruleButtons(page).count()).toBe(0)
    polls++
    await page.waitForTimeout(50)
  }
  expect(polls).toBeGreaterThan(5)
  await expect(page.getByText(/managed by Proxmox/)).toBeVisible()
  await expect(ruleButtons(page)).toHaveCount(0)
})

test("a rule from a row posts that row's port and protocol, and the list is read again", async ({ page }) => {
  const { posts, reads } = await open(page, UFW, { afterRule: ROWS.map((r) => (r.port === 22 ? { ...r, reach: 'only', reach_from: ['198.51.100.0/24'] } : r)) })
  await page.getByRole('button', { name: 'Add rule for 22/TCP' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add rule for 22/TCP' })
  await dialog.getByLabel('Source IP').fill('198.51.100.0/24')
  await dialog.getByRole('button', { name: 'Add Rule' }).click()
  await expect.poll(() => posts).toEqual([expect.objectContaining({ port: '22', protocol: 'tcp', from: '198.51.100.0/24', action: 'allow' })])
  await expect.poll(() => reads.filter((afterPost) => afterPost).length).toBe(1)
  await expect(line(page, 22)).toContainText('Only 198.51.100.0/24')
})

test('a search looks through all of them, and says when nothing listens on a port', async ({ page }) => {
  await open(page, UFW)
  const search = page.getByPlaceholder('Search ports, processes, addresses, containers…')
  await search.fill('site')
  await expect(page.getByRole('main').getByRole('listitem').filter({ hasText: /tcp|udp/ })).toHaveCount(1)
  await search.fill('9000')
  await expect(line(page, 9000)).toContainText('Blocked')
  await search.fill('8443')
  await expect(page.getByText('Nothing listens on port 8443.')).toBeVisible()
})

test('a server that does not judge its ports is not guessed for', async ({ page }) => {
  await open(page, UFW, { rows: ROWS.map((r) => ({ ...r, reach: undefined, reach_from: undefined })) })
  await expect(line(page, 9000)).toContainText('Unknown')
  await expect(page.getByRole('button', { name: 'Ports used on this server only: 1' })).toBeVisible()
})

test('the old addresses open the one list', async ({ page }) => {
  for (const at of ['/firewall/portmap', '/firewall/docker', '/firewall']) {
    await open(page, UFW, { at })
    await expect(page).toHaveURL(/\/firewall\/ports$/)
  }
  await expect(page.getByRole('navigation', { name: 'Firewall' }).getByRole('link')).toHaveText(['Open Ports', 'Firewall Rules', 'Access Blocking'])
})

test('a container in a row opens that container', async ({ page }) => {
  await open(page, UFW)
  await line(page, 8080).getByRole('link', { name: 'web' }).click()
  await expect(page).toHaveURL(/\/docker\/containers\?container=id-web$/)
})
