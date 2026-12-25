import { test, expect, type Page } from '@playwright/test'

// Firewall › Logs is gone: its address opens the Logs screen on the firewall
// source, and the Logs screen says in its address which source it shows
// (`?source=`), rewriting only that parameter in place. REST is a fixture;
// `reads` records which source each log read asked for. With `cluster`, m-1
// (attached, leader) and agent-1, the node list answering late as a busy
// cluster's does.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const sources = [
  { id: 'syslog', name: 'System Log', path: '/var/log/syslog', size: 4096, exists: true, custom: false },
  { id: 'firewall', name: 'Firewall', path: '/var/log/ufw.log', size: 2048, exists: true, custom: false },
  { id: 'fail2ban', name: 'Fail2ban', path: '/var/log/fail2ban.log', size: 0, exists: false, custom: false },
]
const seen = '2026-01-01T00:00:00Z'
const nodes = [
  { id: 'm-1', name: 'node-a', kind: 'manager', role: 'voter', status: 'online', joined_at: seen, last_seen: seen, api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629' },
  { id: 'agent-1', name: 'agent-01', kind: 'agent', role: '', status: 'online', joined_at: seen, last_seen: seen, api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629' },
]

async function fixture(page: Page, opts: { cluster?: boolean } = {}) {
  const reads: string[] = []
  await page.addInitScript(() => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem('sfpanel_language', 'en')
  })
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const p = url.pathname.replace('/api/v1', '')
    let data: unknown = {}
    if (p === '/auth/setup-status') data = { setup_required: false }
    else if (p === '/cluster/status') data = opts.cluster
      ? { enabled: true, name: 'lab', node_count: 2, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
      : { enabled: false }
    else if (p === '/cluster/nodes') {
      await new Promise((resolve) => setTimeout(resolve, 800))
      data = { nodes, local_id: 'm-1', is_leader: true }
    }
    else if (p === '/cluster/overview') data = { name: 'lab', node_count: 2, leader_id: 'm-1', nodes, metrics: [] }
    else if (p === '/cluster/events') data = { events: [] }
    else if (p === '/logs/sources') data = sources
    else if (p === '/logs/read') {
      reads.push(url.searchParams.get('source') ?? '')
      data = { lines: [], total_lines: 0 }
    }
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return reads
}

test('an old firewall-logs address opens the logs screen on the firewall source', async ({ page }) => {
  const reads = await fixture(page)
  await page.goto('/cluster/nodes')
  await page.goto('/firewall/logs')
  await expect(page).toHaveURL(/\/logs\?source=firewall$/)
  await expect.poll(() => reads).toEqual(['firewall'])
  // Replaced, not pushed: Back leaves the screen instead of bouncing off the
  // old address back onto it.
  await page.goBack()
  await expect(page).toHaveURL(/\/cluster\/nodes$/)
})

test('the firewall tabs have no logs tab', async ({ page }) => {
  await fixture(page)
  await page.goto('/firewall/rules')
  const main = page.getByRole('main')
  await expect(main.getByRole('link', { name: 'Firewall Rules', exact: true })).toBeVisible()
  await expect(main.getByRole('link', { name: 'Logs', exact: true })).toHaveCount(0)
})

test('an unknown source falls back without asking for it', async ({ page }) => {
  const reads = await fixture(page)
  await page.goto('/logs?source=nope')
  await expect.poll(() => reads).toEqual(['syslog'])
  await expect(page).toHaveURL(/source=syslog/)
})

test('a source this server does not have is not read', async ({ page }) => {
  const reads = await fixture(page)
  await page.goto('/logs?source=fail2ban')
  await expect.poll(() => reads).toEqual(['syslog'])
  expect(reads).not.toContain('fail2ban')
  await expect(page).toHaveURL(/source=syslog/)
})

test('choosing a source rewrites only that parameter', async ({ page }) => {
  const reads = await fixture(page)
  await page.goto('/logs?source=syslog&keep=1')
  await expect.poll(() => reads).toEqual(['syslog'])
  const before = await page.evaluate(() => history.length)
  await page.getByRole('main').getByRole('button', { name: /Firewall/ }).click()
  await expect.poll(() => reads).toEqual(['syslog', 'firewall'])
  await expect.poll(() => {
    const params = new URL(page.url()).searchParams
    return [params.get('source'), params.get('keep')]
  }).toEqual(['firewall', '1'])
  expect(await page.evaluate(() => history.length)).toBe(before)
})

test('a bare logs address takes back the source on screen', async ({ page }) => {
  const reads = await fixture(page)
  await page.goto('/logs?source=firewall')
  await expect.poll(() => reads).toEqual(['firewall'])
  const before = await page.evaluate(() => history.length)
  // The menu's own Logs link, not one in "Other records": it pushes a bare /logs.
  await page.getByRole('complementary').getByRole('navigation').getByRole('link', { name: 'Logs', exact: true }).click()
  await expect(page).toHaveURL(/\/logs\?source=firewall$/)
  // The link's own push is the one new entry; the source is written back in place.
  expect(await page.evaluate(() => history.length)).toBe(before + 1)
  // Firewall stays on screen: nothing else is read.
  await expect(page.getByRole('main').getByRole('button', { name: /Firewall/ })).toHaveClass(/bg-primary\/10/)
  expect(reads).toEqual(['firewall'])
})

test('on a phone a menu says which log is open and opens another', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const reads = await fixture(page)
  await page.goto('/logs?source=firewall&keep=1')
  await expect.poll(() => reads).toEqual(['firewall'])
  await page.getByRole('main').getByRole('button', { name: 'Firewall', exact: true }).click()
  await expect(page.getByRole('menuitem', { name: 'Fail2ban' })).toBeDisabled()
  await expect(page.getByRole('menuitem', { name: 'Containers', exact: true })).toHaveAttribute('href', '/docker/containers')
  await page.getByRole('menuitem', { name: 'System Log', exact: true }).click()
  await expect.poll(() => reads).toEqual(['firewall', 'syslog'])
  await expect(page).toHaveURL(/\/logs\?source=syslog&keep=1$/)
})

// A log of `lines`, oldest first, read as the server reads it. `searches`: a
// server that looks through the whole log, which one before 0.112 does not.
async function log(page: Page, lines: string[], searches = true) {
  await fixture(page)
  const asked: string[] = []
  await page.route('**/api/v1/logs/read**', (route) => {
    const q = new URL(route.request().url()).searchParams
    asked.push([...q].filter(([k]) => k !== 'source' && k !== 'node').map(([k, v]) => `${k}=${v}`).join('&'))
    const text = (q.get('q') ?? '').toLowerCase()
    const searched = searches && (q.has('q') || q.has('errors'))
    const found = searched ? lines.filter((l) => l.toLowerCase().includes(text) && (!q.has('errors') || /failed|error/i.test(l))) : lines
    return route.fulfill({ json: { success: true, data: { source: 'syslog', lines: found.slice(-Number(q.get('lines'))), total_lines: found.length, ...(searched ? { searched } : {}) } } })
  })
  return asked
}
const at = (n: number, text: string) => `2026-12-24T${String(Math.floor(n / 3600)).padStart(2, '0')}:${String(Math.floor(n / 60) % 60).padStart(2, '0')}:${String(n % 60).padStart(2, '0')}.000000+09:00 web-01 ${text}`
const night = [at(0, 'backup[7]: rsync failed: no space left'), ...Array.from({ length: 6000 }, (_, i) => at(i + 1, `cron[1]: ordinary ${i}`))]

// The page searched the lines it had loaded and called last night's error "no results".
test('looks through the whole log, and finds the errors of it with one press', async ({ page }) => {
  const asked = await log(page, night)
  await page.goto('/logs?source=syslog')
  const region = page.getByRole('region', { name: 'System Log' })
  await expect(region.getByText('ordinary 5999', { exact: true })).toBeVisible()
  await expect(region.getByText(/rsync failed/)).toHaveCount(0)

  await page.getByRole('button', { name: 'Errors only', exact: true }).click()
  await expect(region.getByText('rsync failed: no space left')).toBeVisible()
  await expect(page.getByRole('status').filter({ hasText: '1 line found' })).toBeVisible()
  expect(asked.at(-1)).toBe('lines=500&errors=1')
  await page.getByRole('button', { name: 'Errors only', exact: true }).click()

  const search = page.getByRole('searchbox', { name: 'Search the whole log…' })
  await page.keyboard.press('Control+f')
  await expect(search).toBeFocused()
  await search.fill('ordinary 1')
  await expect(page.getByRole('status').filter({ hasText: '1,111 lines found · the last 500 shown' })).toBeVisible()
  await expect(region.locator('mark').first()).toHaveText('ordinary 1')
  await search.fill('nothing like it')
  await expect(region.getByText('Not in this log')).toBeVisible()
})

test('a server that cannot search the whole log says so, and its last lines are searched here', async ({ page }) => {
  await log(page, night, false)
  await page.goto('/logs?source=syslog')
  await page.getByRole('searchbox', { name: 'Search the whole log…' }).fill('ordinary 5999')
  await expect(page.getByText(/This server searches its last lines only · 1 line\./)).toBeVisible()
  await expect(page.getByRole('region', { name: 'System Log' }).locator('[data-line]')).toHaveCount(1)
})

test('goes further back from the top of the log, and stays where the reader is', async ({ page }) => {
  const asked = await log(page, night)
  await page.goto('/logs?source=syslog')
  const region = page.getByRole('region', { name: 'System Log' })
  await expect(region.getByText('ordinary 5999', { exact: true })).toBeVisible()
  await region.evaluate((el) => { el.scrollTop = 0 })
  await page.getByRole('button', { name: 'Show earlier lines' }).click()
  await expect.poll(() => asked.at(-1)).toBe('lines=2000')
  // The first line there was is still in view, with earlier ones above it.
  await expect(region.getByText('ordinary 5500', { exact: true })).toBeInViewport()
  await expect.poll(() => region.evaluate((el) => el.scrollTop)).toBeGreaterThan(1000)
  await page.getByRole('button', { name: 'Latest', exact: true }).click()
  await expect(region.getByText('ordinary 5999', { exact: true })).toBeInViewport()
})

// The message is why the page is opened, and it was the part past the edge.
test('on a phone a line shows its message, wrapped and without the prefix', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  const message = 'Failed password for invalid user admin from 203.0.113.9 port 51234 ssh2, and more that takes a second line'
  await log(page, [at(1, `sshd[12]: ${message}`)])
  await page.goto('/logs?source=syslog')
  const region = page.getByRole('region', { name: 'System Log' })
  const line = region.getByText(message)
  await expect(line).toBeInViewport({ ratio: 1 })
  await expect(region.getByText('12-24 00:00:01 · sshd')).toBeVisible()
  await expect(region.getByText('web-01')).toHaveCount(0)
  expect(await region.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0)
  // Down to the bottom bar and not under it.
  const bottom = await region.evaluate((el) => el.getBoundingClientRect().bottom)
  const bar = (await page.getByRole('navigation').last().boundingBox())!
  expect(bottom).toBeLessThanOrEqual(bar.y)
})

test('other records are a link away', async ({ page }) => {
  await fixture(page)
  await page.goto('/logs')
  // The sidebar has links by the same names: only these three count.
  const other = page.getByRole('navigation', { name: 'Other records' })
  await expect(other.getByRole('link', { name: 'Containers', exact: true })).toHaveAttribute('href', '/docker/containers')
  await expect(other.getByRole('link', { name: 'Services', exact: true })).toHaveAttribute('href', '/services')
  await expect(other.getByRole('link', { name: 'Scheduled Tasks', exact: true })).toHaveAttribute('href', '/cron')
  await expect(other.getByRole('link', { name: 'Audit Log', exact: true })).toHaveAttribute('href', '/settings?tab=audit')
})

// Services, cron and the audit log are each server's own: in a cluster they
// open on the server shown, as the menu's links do. The links are drawn before
// the cluster status answers, bare until then, so each is read until it settles.
test('other records open on the server in the address', async ({ page }) => {
  await fixture(page, { cluster: true }); await page.goto('/logs?node=agent-1')
  const other = page.getByRole('navigation', { name: 'Other records' })
  for (const [name, path, tab] of [['Services', '/services', null], ['Scheduled Tasks', '/cron', null], ['Audit Log', '/settings', 'audit']] as const) {
    await expect.poll(async () => {
      const u = new URL((await other.getByRole('link', { name, exact: true }).getAttribute('href'))!, 'http://x')
      return [u.pathname, u.searchParams.get('node'), u.searchParams.get('tab')]
    }).toEqual([path, 'agent-1', tab])
  }
})
