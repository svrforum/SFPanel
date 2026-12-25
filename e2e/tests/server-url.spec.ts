import { test, expect, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { settled } from './helpers'

// In a cluster the address names the server a page acts on: ?node=<id>, the
// attached server by its own id too, so a bookmark, a new tab or a reload opens
// the same server. The address wins over the server stored from an earlier
// visit; a link without ?node= gets the stored one back by replace; a server
// the node list no longer has falls back to the attached one; a single server
// never carries ?node=. Mocked API: managers m-1 (attached, leader) and m-2,
// agents agent-1 (group web) and agent-2 (offline). `requests` records each
// API path with its query; `window.__urls` each history entry the page pushed
// or replaced, as the address it left.
test.use({ viewport: { width: 1280, height: 800 }, locale: 'en-US' })

const base = { role: 'voter', status: 'online', joined_at: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z' }
const nodes = [
  { ...base, id: 'm-1', name: 'm-1', kind: 'manager', api_address: '192.0.2.1:3628', grpc_address: '192.0.2.1:3629' },
  { ...base, id: 'm-2', name: 'm-2', kind: 'manager', api_address: '192.0.2.2:3628', grpc_address: '192.0.2.2:3629' },
  { ...base, id: 'agent-1', name: 'agent-1', kind: 'agent', role: '', labels: { group: 'web' }, api_address: '198.51.100.1:3628', grpc_address: '198.51.100.1:3629' },
  { ...base, id: 'agent-2', name: 'agent-2', kind: 'agent', role: '', status: 'offline', api_address: '198.51.100.2:3628', grpc_address: '198.51.100.2:3629' },
]
const owner = { uid: 1000, gid: 1000, user: 'tester', group: 'tester' }
const sources = [
  { id: 'syslog', name: 'System Log', path: '/var/log/syslog', size: 4096, exists: true, custom: false },
  { id: 'firewall', name: 'Firewall', path: '/var/log/ufw.log', size: 2048, exists: true, custom: false },
]

interface MockOptions {
  /** Written to localStorage on the first load only: a reload finds what the page stored. */
  storage?: Record<string, string>
  /** How long the node list takes to answer, in ms (600 unless given). */
  nodesDelay?: number
  /** The node list answers 503, as a follower does with the leader unreachable. */
  nodesDown?: boolean
  /** A single server: cluster status says not enabled. */
  standalone?: boolean
  /** The stacks each server runs, by node id (agent-1 runs demo unless given). */
  compose?: Record<string, string[]>
  /** Folders the file listing refuses, with the status: 404 NOT_FOUND, 403 PERMISSION_DENIED. */
  files?: Record<string, 404 | 403>
  /** The node list's answers in the order asked: how long each takes, a server it leaves out, or a 503. Later asks answer as usual. */
  nodesAnswers?: { delay: number; without?: string; down?: boolean }[]
}

async function mock(page: Page, opts: MockOptions = {}) {
  const requests: string[] = []
  let nodesAsked = 0
  await page.addInitScript((storage) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('i18nextLng', 'en')
    const w = window as unknown as { __urls: string[] }
    w.__urls = []
    const push = history.pushState.bind(history)
    const replace = history.replaceState.bind(history)
    history.pushState = (...args: Parameters<History['pushState']>) => {
      push(...args)
      w.__urls.push(`push ${location.pathname}${location.search}`)
    }
    history.replaceState = (...args: Parameters<History['replaceState']>) => {
      replace(...args)
      w.__urls.push(`replace ${location.pathname}${location.search}`)
    }
    if (sessionStorage.getItem('fixture-seeded')) return
    sessionStorage.setItem('fixture-seeded', '1')
    for (const [k, v] of Object.entries(storage)) localStorage.setItem(k, v)
  }, opts.storage ?? {})
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    requests.push(path + url.search)
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/cluster/status') data = opts.standalone
      ? { enabled: false }
      : { enabled: true, name: 'lab', node_count: 4, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/nodes') {
      const answer = opts.nodesAnswers?.[nodesAsked++]
      if (opts.nodesDown || answer?.down) {
        if (answer) await new Promise((resolve) => setTimeout(resolve, answer.delay))
        await route.fulfill({ status: 503, json: { success: false, error: { code: 'CLUSTER_NOT_LEADER', message: 'leader unreachable' } } })
        return
      }
      await new Promise((resolve) => setTimeout(resolve, answer?.delay ?? opts.nodesDelay ?? 600))
      data = { nodes: nodes.filter((n) => n.id !== answer?.without), local_id: 'm-1', is_leader: true }
    }
    else if (path === '/cluster/overview') data = { name: 'lab', node_count: 4, leader_id: 'm-1', nodes, metrics: [] }
    else if (path === '/cluster/events') data = { events: [] }
    else if (path === '/cluster/rotation') data = {
      jwt: { generation: 1, managers: [] }, proxy: { generation: 1, managers: [] }, agent_keys: { generation: 1, pending: 0, agents: [] }, ca: { current_pin: 'c'.repeat(64), raft_tls: true },
    }
    // Nobody has saved the connection values, and no server has an agent.
    else if (path === '/agents/settings') data = { zabbix: { server: '', server_active: '', host_metadata: '' }, wazuh: { manager: '', groups: '', version: '4.14.10' }, saved: false }
    else if (path === '/agents/status') data = {
      os: { id: 'debian', version_id: '13', codename: 'trixie', pretty: 'Debian GNU/Linux 13' }, zabbix: { state: 'none' }, wazuh: { state: 'none' }, checked_at: base.last_seen,
    }
    // Whole enough for the dashboard to draw rather than its error screen.
    else if (path === '/system/overview') data = {
      version: '0.94.0', host: { hostname: 'm-1-host', os: 'linux', platform: 'debian', platform_version: '13', kernel: '6.12', uptime: 3600, num_cpu: 4 },
      metrics: { cpu: 12, mem_total: 8 * 1024 ** 3, mem_used: 2 * 1024 ** 3, mem_percent: 25, swap_total: 0, swap_used: 0, swap_percent: 0, disk_total: 100 * 1024 ** 3, disk_used: 30 * 1024 ** 3, disk_percent: 30, net_bytes_sent: 0, net_bytes_recv: 0, timestamp: 0 },
      metrics_history: [],
    }
    else if (/^\/(system\/processes|system\/portmap|filesystems|network\/interfaces|cron|appstore\/categories|appstore\/apps|disks\/overview|disks\/iostat|docker\/volumes|docker\/images|docker\/networks|cluster\/tasks|cluster\/task-runs|raid)$/.test(path) || /history/.test(path) && path !== '/alerts/history') data = []
    else if (path === '/system/services') data = { services: [], total: 0 }
    else if (path === '/system/tuning') data = { categories: [], total_params: 0, applied: 0, pending_rollback: false, rollback_remaining: 0, system_info: { cpu_cores: 2, total_ram: 2147483648, kernel: '6.12' } }
    else if (path === '/disks/network-shares') data = { shares: [] }
    else if (path === '/disks/network-shares/tools') data = { nfs: { installed: true, package: 'nfs-common' }, cifs: { installed: true, package: 'cifs-utils' } }
    else if (path === '/files/trash') data = { entries: [], retentionDays: 7 }
    else if (path === '/files' && opts.files?.[url.searchParams.get('path') ?? '']) {
      const status = opts.files[url.searchParams.get('path') ?? '']
      const code = status === 404 ? 'NOT_FOUND' : 'PERMISSION_DENIED'
      await route.fulfill({ status, json: { success: false, error: { code, message: code } } })
      return
    }
    else if (path === '/files') data = url.searchParams.get('path') === '/srv'
      ? [{ name: 'app', path: '/srv/app', isDir: true, size: 4096, modTime: '2026-01-01T00:00:00Z', mode: 'drwxr-xr-x', kind: 'dir', owner }]
      : []
    else if (path === '/logs/sources') data = sources
    else if (path === '/logs/read') data = { lines: [], total_lines: 0 }
    // agent-1 runs one stack, demo, unless the test says otherwise; the other servers none.
    else if (path === '/docker/compose') data = (opts.compose ?? { 'agent-1': ['demo'] })[url.searchParams.get('node') ?? '']
      ?.map((name) => ({ name, compose_file: 'compose.yaml', has_env: false, path: `/opt/stacks/${name}`, service_count: 1, running_count: 1, real_status: 'running' })) ?? []
    else if (/^\/docker\/compose\/[^/]+$/.test(path)) data = { name: path.split('/')[3], yaml: 'services:\n  web:\n    image: nginx\n' }
    else if (/^\/docker\/compose\/[^/]+\/env$/.test(path)) data = { content: '' }
    else if (/^\/docker\/compose\/[^/]+\/services$/.test(path) || path === '/docker/containers') data = []
    else if (path === '/alerts/history') data = { items: [], total: 0 }
    // The terminal's own reads, so it draws instead of the error screen.
    else if (path === '/ai/sessions') data = []
    else if (path === '/ai/tools') data = { tmux: { installed: true, supported: true, version: '3.4', min_version: '3.2' }, systemd_run: true, accounts: ['tester'], panel_account: 'tester', account: 'tester', tools: {} }
    else if (path === '/terminal/info') data = { shell_user: 'tester', is_root: false, hostname: 'fixture' }
    else if (path === '/terminal/sessions') data = { sessions: [] }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/alerts/channels' || path === '/alerts/rules') data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return requests
}

const stored = (page: Page) => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))
const historyUrls = (page: Page) => page.evaluate(() => (window as unknown as { __urls: string[] }).__urls)

test('the address wins over the stored server, from the first request', async ({ page }) => {
  const requests = await mock(page, { storage: { sfpanel_current_node: 'm-2', 'sfpanel-cluster-mode': 'true', 'sfpanel-cluster-local-id': 'm-1' } })
  await page.goto('/services?node=agent-1')
  await expect.poll(() => requests.filter((r) => r.startsWith('/system/services')).length).toBeGreaterThan(0)
  expect(requests.filter((r) => r.startsWith('/system/services')).every((r) => r.includes('node=agent-1'))).toBe(true)
  // Not one request, the first ones before any page included, asked the stored server.
  expect(requests.filter((r) => r.includes('node=m-2'))).toEqual([])
  expect(await stored(page)).toBe('agent-1')
})

test('a link without ?node= gets the selected server back, by replace', async ({ page }) => {
  await mock(page, { storage: { sfpanel_current_node: 'agent-1' } })
  await page.goto('/services?node=agent-1')
  const before = await page.evaluate(() => history.length)
  // The way the app's own navigate() moves: a new entry, then the router reads it.
  await page.evaluate(() => { history.pushState({}, '', '/docker/stacks'); dispatchEvent(new PopStateEvent('popstate')) })
  await expect(page).toHaveURL(/\/docker\/stacks\?node=agent-1$/)
  expect(await page.evaluate(() => history.length)).toBe(before + 1)
})

test('the attached server is named by its own id, and the store keeps null', async ({ page }) => {
  const requests = await mock(page)
  await page.goto('/docker/stacks')
  await expect(page).toHaveURL(/\/docker\/stacks\?node=m-1$/)
  expect(await stored(page)).toBeNull()
  await expect.poll(() => requests.filter((r) => r.startsWith('/docker/compose')).length).toBeGreaterThan(0)
  expect(requests.filter((r) => r.startsWith('/docker/compose')).some((r) => r.includes('node='))).toBe(false)
})

test('a single server never carries ?node=', async ({ page }) => {
  const requests = await mock(page, { standalone: true })
  await page.goto('/services')
  await expect.poll(() => requests.includes('/cluster/status')).toBe(true)
  await page.waitForTimeout(1000)
  expect(page.url()).not.toContain('node=')
})

test('back and forward follow the server in the address', async ({ page }) => {
  const requests = await mock(page)
  await page.goto('/services?node=agent-1')
  await page.evaluate(() => { history.pushState({}, '', '/services?node=m-2'); dispatchEvent(new PopStateEvent('popstate')) })
  await expect.poll(() => requests.some((r) => r.startsWith('/system/services') && r.includes('node=m-2'))).toBe(true)
  const mark = requests.length
  await page.goBack()
  await expect(page).toHaveURL(/node=agent-1$/)
  await expect.poll(() => requests.slice(mark).some((r) => r.startsWith('/system/services') && r.includes('node=agent-1'))).toBe(true)
  expect(await stored(page)).toBe('agent-1')
})

test('an unknown server falls back to the attached one once the list says so', async ({ page }) => {
  const requests = await mock(page, { nodesDelay: 800 })
  await page.goto('/services?node=gone')
  // Before the list answers, the page asks the server the address names.
  await expect.poll(() => requests.some((r) => r.startsWith('/system/services') && r.includes('node=gone'))).toBe(true)
  await expect(page).toHaveURL(/\/services\?node=m-1$/)
  expect(await stored(page)).toBeNull()
})

// The node list is asked for by a poll, on every open of the picker and when
// a page changes the cluster, and the answers can land out of order. An
// answer asked before the newest one may not know a server the newer one
// does: it must not judge the server shown missing and switch away from it.
const nodesAnswered = (page: Page) => {
  const answered = { count: 0 }
  page.on('requestfinished', (r) => { if (new URL(r.url()).pathname === '/api/v1/cluster/nodes') answered.count++ })
  return answered
}
const askNodesAgain = async (page: Page, requests: string[]) => {
  await expect.poll(() => requests.filter((r) => r === '/cluster/nodes').length).toBe(1)
  await page.evaluate(() => window.dispatchEvent(new Event('sfpanel:cluster-changed')))
  await expect.poll(() => requests.filter((r) => r === '/cluster/nodes').length).toBe(2)
}

test('an older node list that lands last is dropped', async ({ page }) => {
  // The first ask, from before agent-1 joined, answers after the second.
  const requests = await mock(page, { storage: CLUSTER, nodesAnswers: [{ delay: 2500, without: 'agent-1' }, { delay: 200 }] })
  const answered = nodesAnswered(page)
  await page.goto('/services?node=agent-1')
  await askNodesAgain(page, requests)
  await expect.poll(() => answered.count, { timeout: 5000 }).toBe(2)
  await page.waitForTimeout(500)
  await expect(page).toHaveURL(/\/services\?node=agent-1$/)
  expect(await stored(page)).toBe('agent-1')
  await expect(page.getByText('Server not found')).toHaveCount(0)
  // The newer list is the one shown: it knows agent-1's role.
  await expect(page.getByRole('button', { name: 'Choose a server: agent-1' })).toHaveAccessibleDescription(/^Agent \(group web\)/)
})

test('an older failure that lands last leaves the newer list', async ({ page }) => {
  const requests = await mock(page, { storage: CLUSTER, nodesAnswers: [{ delay: 2500, down: true }, { delay: 200 }] })
  const answered = nodesAnswered(page)
  await page.goto('/services?node=m-1')
  await expect.poll(() => requests.filter((r) => r === '/cluster/nodes').length).toBe(1)
  // Opening the picker asks again.
  await page.getByRole('button', { name: /Choose a server/ }).click()
  const pop = page.getByRole('dialog')
  await expect(pop.getByRole('button', { name: /^agent-1\b/ })).toBeVisible()
  await expect.poll(() => answered.count, { timeout: 5000 }).toBe(2)
  await page.waitForTimeout(300)
  await expect(pop.getByText('Server list unavailable')).toHaveCount(0)
})

test('an older node list that lands while a newer one is asked judges nothing', async ({ page }) => {
  const requests = await mock(page, { storage: CLUSTER, nodesAnswers: [{ delay: 1200, without: 'agent-1' }, { delay: 2500 }] })
  const answered = nodesAnswered(page)
  await page.goto('/services?node=agent-1')
  await askNodesAgain(page, requests)
  await expect.poll(() => answered.count, { timeout: 5000 }).toBe(1)
  await page.waitForTimeout(500)
  await expect(page).toHaveURL(/\/services\?node=agent-1$/)
  expect(await stored(page)).toBe('agent-1')
  await expect.poll(() => answered.count, { timeout: 5000 }).toBe(2)
  await expect(page.getByRole('button', { name: 'Choose a server: agent-1' })).toBeVisible()
  expect(await stored(page)).toBe('agent-1')
})

test('a list that cannot be had judges nothing', async ({ page }) => {
  const requests = await mock(page, { nodesDown: true })
  await page.goto('/services?node=gone')
  await expect.poll(() => requests.filter((r) => r === '/cluster/nodes').length).toBeGreaterThan(0)
  await page.waitForTimeout(1500)
  await expect(page).toHaveURL(/node=gone$/)
  expect(await stored(page)).toBe('gone')
})

test("a page's own parameters survive the server in the address", async ({ page }) => {
  await mock(page, { storage: { sfpanel_current_node: 'agent-1' } })
  await page.goto('/settings?tab=alerts')
  await expect(page).toHaveURL(/\/settings\?tab=alerts&node=agent-1$/)
  // The account half acts on no one server: nothing is added.
  await page.goto('/settings?tab=account')
  await page.waitForTimeout(800)
  await expect(page).toHaveURL(/\/settings\?tab=account$/)
})

test('the file manager steps into a folder carrying the server', async ({ page }) => {
  await mock(page, { storage: { sfpanel_current_node: 'm-2' } })
  await page.goto('/files?path=%2Fsrv&node=m-2')
  await page.locator('table [data-row-open]').filter({ hasText: /^app$/ }).click()
  await expect(page).toHaveURL(/path=%2Fsrv%2Fapp/)
  const urls = await historyUrls(page)
  // One entry for the step, already naming the server: none put it back afterwards.
  const push = urls.findLastIndex((u) => u.startsWith('push') && u.includes('path=%2Fsrv%2Fapp'))
  expect(push).toBeGreaterThanOrEqual(0)
  expect(urls[push]).toContain('node=m-2')
  expect(urls.slice(push + 1).filter((u) => u.startsWith('replace'))).toEqual([])
})

test('clearing ?new=1 keeps the server', async ({ page }) => {
  await mock(page, { storage: { sfpanel_current_node: 'm-2' } })
  await page.goto('/docker/stacks?new=1&node=m-2')
  await expect(page).toHaveURL(/\/docker\/stacks\?node=m-2$/)
  const urls = await historyUrls(page)
  expect(urls.filter((u) => u.startsWith('replace')).every((u) => u.includes('node=m-2'))).toBe(true)
})

test('an old address that redirects keeps the server it named', async ({ page }) => {
  // The old firewall-logs address redirects to /logs?source=firewall and drops
  // ?node=: the boot adoption and the re-attach put it back.
  const requests = await mock(page)
  await page.goto('/firewall/logs?node=agent-1')
  await expect(page).toHaveURL(/\/logs\?source=firewall&node=agent-1$/)
  await expect.poll(() => requests.some((r) => r.startsWith('/logs/read') && r.includes('node=agent-1'))).toBe(true)
})

test('an old cluster stack address opens the stack screen on its server through the address', async ({ page }) => {
  const requests = await mock(page)
  await page.goto('/cluster/stacks/agent-1/demo')
  await expect(page).toHaveURL(/\/docker\/stacks\/demo\?node=agent-1$/)
  await expect.poll(() => requests.some((r) => r.startsWith('/docker/compose/demo') && r.includes('node=agent-1'))).toBe(true)
  // The shell was told: the old address pointed the client at the server
  // without a word, and the picker went on naming the attached one.
  await expect(page.getByRole('button', { name: /Choose a server: agent-1/ })).toBeVisible()
  const main = page.getByRole('navigation', { name: 'Main menu' })
  await main.getByRole('button', { name: 'All servers' }).click()
  await main.getByRole('link', { name: 'Nodes' }).click()
  await expect(page).toHaveURL(/\/cluster\/nodes$/)
  // Leaving does not put the server back: it is the one chosen now.
  expect(await stored(page)).toBe('agent-1')
})

// An entry's own address (/docker, /network, /firewall, /disk) and some old
// ones redirect to a tab inside the page. The redirect moves the address in
// the same commit as the shell's own check of it: the shell must not write the
// address it no longer shows back over the redirect, or the page draws its
// heading and tab row with no tab and nothing under them.
const CLUSTER = { 'sfpanel-cluster-mode': 'true', 'sfpanel-cluster-local-id': 'm-1' }
// The way the Android app moves, old and new: a new entry, then the router reads it.
const moveTo = (page: Page, to: string) => page.evaluate((path) => { history.pushState({}, '', path); dispatchEvent(new PopStateEvent('popstate')) }, to)
const tab = (page: Page, name: string) => page.getByRole('main').getByRole('link', { name, exact: true })

test("the menu's Docker opens its first tab with the server", async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/services?node=m-1')
  await page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name: 'Docker' }).click()
  await expect(page).toHaveURL(/\/docker\/stacks\?node=m-1$/)
  await expect(tab(page, 'Stacks')).toHaveAttribute('aria-current', 'page')
})

test('an entry or an old address opened cold lands on its tab with the server', async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/disk')
  await expect(page).toHaveURL(/\/disk\/overview\?node=m-1$/)
  await expect(tab(page, 'Overview')).toHaveAttribute('aria-current', 'page')
  await page.goto('/firewall/portmap')
  await expect(page).toHaveURL(/\/firewall\/ports\?node=m-1$/)
  await expect(tab(page, 'Open Ports')).toHaveAttribute('aria-current', 'page')
})

test("the app's move to an entry lands on its tab with the server", async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/services?node=m-1')
  await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
  await moveTo(page, '/network')
  await expect(page).toHaveURL(/\/network\/interfaces\?node=m-1$/)
  await expect(tab(page, 'Interfaces')).toHaveAttribute('aria-current', 'page')
})

// Every address the menu had in 0.108 is still a drawn page: the address it
// lands on, the page's own heading rather than the error screen's (the
// terminal's is for screen readers: its chrome is what shows), and on a page
// with a tab strip, one tab open. The list is frozen (navigation.test.ts
// keeps it): the fifteen paths of the first Android app's feature sheet, the
// bookmarks and the links in old messages are all in it.
const ADDRESSES: Record<string, string> = JSON.parse(readFileSync(resolve(__dirname, '../../web/src/lib/addresses.json'), 'utf8'))
const SECTIONS: { name: string; at: RegExp; heading: string; tabbed?: boolean }[] = [
  { name: 'the terminal', at: /^\/terminal$/, heading: 'Terminal' },
  // Alone in a cluster, where the running board shows every server's: no strip.
  { name: 'the dashboard', at: /^\/dashboard$/, heading: 'Dashboard' },
  // In a cluster, that server's part of the running board.
  { name: 'what runs here', at: /^\/running$/, heading: 'Running' },
  { name: 'Docker', at: /^\/(docker|appstore)\b/, heading: 'Docker', tabbed: true },
  { name: 'files', at: /^\/files$/, heading: 'Files' },
  { name: 'logs', at: /^\/logs$/, heading: 'Logs' },
  { name: 'system', at: /^\/(services|processes|cron|packages|tuning)$/, heading: 'System', tabbed: true },
  { name: 'the network', at: /^\/network\b/, heading: 'Network / VPN', tabbed: true },
  { name: 'the firewall', at: /^\/firewall\b/, heading: 'Firewall', tabbed: true },
  { name: 'the disks', at: /^\/disk\b/, heading: 'Disks', tabbed: true },
  { name: 'the running board', at: /^\/cluster\/running$/, heading: 'Running' },
  { name: 'the map', at: /^\/map\b/, heading: 'Network Map', tabbed: true },
  { name: 'group tasks', at: /^\/cluster\/tasks$/, heading: 'Group Tasks' },
  { name: 'the monitoring agents', at: /^\/agents$/, heading: 'Monitoring Agents' },
  { name: 'home', at: /^\/home$/, heading: 'Home' },
  { name: 'the server list', at: /^\/cluster(\/(overview|nodes))?$/, heading: 'Nodes' },
  { name: 'key rotation', at: /^\/cluster\/security$/, heading: 'Key Rotation' },
  { name: 'settings', at: /^\/settings$/, heading: 'Settings' },
]
// The pages about all servers name none, and neither does the account.
const NAMES_NO_SERVER = /^\/(home|cluster|map|agents|settings)\b/

test('every address of the list belongs to one section here', () => {
  expect(Object.keys(ADDRESSES).filter((path) => SECTIONS.filter((s) => s.at.test(path)).length !== 1)).toEqual([])
})

for (const { name, at, heading, tabbed } of SECTIONS) {
  test(`the addresses of ${name} each open a drawn page`, async ({ page }) => {
    test.setTimeout(90000)
    const requests = await mock(page, { storage: CLUSTER })
    for (const [path, lands] of Object.entries(ADDRESSES).filter(([to]) => at.test(to))) {
      // From a page about all servers each time: a page that broke would keep
      // its error screen through the next move and hide whether that one drew.
      await page.goto('/cluster/nodes')
      await expect(page.getByRole('heading', { level: 1, name: 'Nodes' })).toBeVisible()
      await moveTo(page, path)
      // Soft: one path that fails does not hide the others.
      await expect.configure({ soft: true }).poll(() => {
        const url = new URL(page.url())
        return `${url.pathname} ${url.searchParams.get('node')}`
      }, path).toBe(`${lands} ${NAMES_NO_SERVER.test(lands) ? null : 'm-1'}`)
      await settled(() => requests.length)
      const main = page.getByRole('main')
      await expect.soft(main.getByRole('heading', { level: 1, name: heading }), path).toBeAttached()
      await expect.soft(main.getByRole('heading', { level: 1 }), path).toHaveCount(1)
      if (path === '/terminal') await expect.soft(page.locator('[data-ai-workspace]'), path).toBeVisible()
      else await expect.soft(main.getByRole('heading', { level: 1 }), path).toBeVisible()
      // A strip is the thumb and its tabs; an open tab inside a fold lights the fold's button.
      if (tabbed) await expect.soft(main.locator('[data-tab-thumb]').locator('..').locator('[aria-current="page"]'), path).toHaveCount(1)
      else await expect.soft(main.locator('header [data-tab-thumb]'), path).toHaveCount(0)
    }
  })
}

// A menu link that left the server out led to an address the page did not
// show: pressing the open entry or tab again added a history entry each time
// (Back seemed to do nothing), and a link opened in a new tab took whichever
// server any tab stored last. In a cluster a server page's link names the
// server shown; the pages about all servers and settings keep their own.
test('the menu and the tabs name the server shown', async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/services?node=m-1')
  const menu = page.getByRole('navigation', { name: 'Main menu' })
  await expect(menu.getByRole('link', { name: 'Files' })).toHaveAttribute('href', '/files?node=m-1')
  await expect(page.getByRole('navigation', { name: 'System' }).getByRole('link', { name: 'Processes' })).toHaveAttribute('href', '/processes?node=m-1')
  await menu.getByRole('button', { name: 'All servers' }).click()
  await expect(menu.getByRole('link', { name: 'Nodes' })).toHaveAttribute('href', '/cluster/nodes')
  await expect(menu.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings')
  await page.getByRole('button', { name: /Choose a server/ }).click()
  await page.getByRole('dialog').getByRole('button', { name: /^agent-1\b/ }).click()
  await expect(page).toHaveURL(/\/services\?node=agent-1$/)
  await expect(menu.getByRole('link', { name: 'Files' })).toHaveAttribute('href', '/files?node=agent-1')
})

// The disk's Setup menu holds tabs folded out of the strip, so its pages name
// the server shown like the tabs beside it.
test('the disk Setup menu names the server shown, like the tabs', async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/disk/overview?node=m-1')
  const strip = page.getByRole('navigation', { name: 'Disks' })
  await expect(strip.getByRole('link', { name: 'Usage' })).toHaveAttribute('href', '/disk/usage?node=m-1')
  await strip.getByRole('button', { name: 'Setup', exact: true }).click()
  await expect(page.getByRole('menuitem', { name: 'RAID' })).toHaveAttribute('href', '/disk/raid?node=m-1')
})

// The dashboard's lines open what they say of the server they read it from,
// in this tab or a new one: every Needs Attention line, the backup and the
// update. A bare link got the server back only from the shell, after the page
// had opened, and a new tab opened whichever server was stored last.
test('the dashboard lines name the server shown', async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  const answer = (path: string, data: unknown) => page.route((url) => url.pathname === `/api/v1${path}`, (route) => route.fulfill({ json: { success: true, data } }))
  const item = (kind: string, subject: string, data: object = {}) => ({ id: kind, kind, subject, since: new Date().toISOString(), level: 'problem', data })
  await answer('/system/attention', {
    now: new Date().toISOString(), suggestions: [], dismissed: [], sessions: [], working: 0, guessing: 0, muted: [], unread: [],
    problems: [item('raid_degraded', 'md0'), item('container_unhealthy', 'api-service', { container: 'unhealthy-id' }), item('disk_full', '/data', { percent: 92 }), item('backup_failed', '')],
  })
  await answer('/system/backup/schedule', { schedule: { enabled: true, last_status: 'error', last_run: '2026-09-23T00:00:00Z' }, files: [] })
  await answer('/system/overview', {
    version: '0.94.0', host: { hostname: 'agent-1-host', os: 'linux', platform: 'debian', platform_version: '13', kernel: '6.12', uptime: 3600, num_cpu: 4 },
    metrics: { cpu: 12, mem_total: 8 * 1024 ** 3, mem_used: 2 * 1024 ** 3, mem_percent: 25, swap_total: 0, swap_used: 0, swap_percent: 0, disk_total: 100 * 1024 ** 3, disk_used: 30 * 1024 ** 3, disk_percent: 30, net_bytes_sent: 0, net_bytes_recv: 0, timestamp: 0 },
    metrics_history: [], update_info: { update_available: true, latest_version: '99.0' },
  })
  await page.goto('/dashboard?node=agent-1')
  const issues = page.getByRole('region', { name: 'Needs attention', exact: true })
  await expect(issues.getByRole('link', { name: /md0/ })).toHaveAttribute('href', '/disk/raid?node=agent-1')
  await expect(issues.getByRole('link', { name: /api-service/ })).toHaveAttribute('href', '/docker/containers?container=unhealthy-id&tab=logs&node=agent-1')
  await expect(issues.getByRole('link', { name: /\/data/ })).toHaveAttribute('href', '/disk/usage?path=%2Fdata&node=agent-1')
  await expect(issues.getByRole('link', { name: /scheduled backup failed/ })).toHaveAttribute('href', '/settings?tab=system&node=agent-1')
  const backup = page.getByRole('region', { name: 'Backup', exact: true })
  await expect(backup.getByRole('link', { name: /^Backup · failed/ })).toHaveAttribute('href', '/settings?tab=system&node=agent-1')
  await expect(backup.getByRole('link', { name: /v99\.0/ })).toHaveAttribute('href', '/settings?tab=system&node=agent-1')
})

test('pressing the open entry or tab again adds no history', async ({ page }) => {
  await mock(page, { storage: CLUSTER })
  await page.goto('/services?node=m-1')
  await expect(page.getByRole('heading', { level: 1, name: 'System' })).toBeVisible()
  const before = await page.evaluate(() => history.length)
  const system = page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name: 'System' })
  await system.click()
  await system.click()
  await page.getByRole('navigation', { name: 'System' }).getByRole('link', { name: 'Services' }).click()
  await expect(page).toHaveURL(/\/services\?node=m-1$/)
  expect(await page.evaluate(() => history.length)).toBe(before)
  expect((await historyUrls(page)).filter((u) => u.startsWith('push'))).toEqual([])
})

test('the old cluster Docker opens the running board', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/stacks')
  await expect(page).toHaveURL(/\/cluster\/running$/)
})

// A page keeps its place across a switch: a detail the server has stays open,
// one it lacks gives way to the list, judged on the first list the page loads.
test('a stack the server does not have opens the stack list', async ({ page }) => {
  await mock(page, { compose: { 'agent-1': [] } })
  await page.goto('/docker/stacks/photos?node=agent-1')
  await expect(page).toHaveURL(/\/docker\/stacks\?node=agent-1$/)
})

test('a stack the server has stays open', async ({ page }) => {
  await mock(page, { compose: { 'agent-1': ['photos'] } })
  await page.goto('/docker/stacks/photos?node=agent-1')
  await page.waitForTimeout(1000)
  await expect(page).toHaveURL(/\/docker\/stacks\/photos\?node=agent-1$/)
})

test('a container the server does not have drops the parameter', async ({ page }) => {
  await mock(page)
  await page.goto('/docker/containers?container=zzz&tab=logs&node=agent-1')
  await expect(page).toHaveURL(/\/docker\/containers\?node=agent-1$/)
  // The address let go of it; the page still says why nothing opened.
  await expect(page.getByText(/The selected container was not found/)).toBeVisible()
})

test('a folder the server does not have opens the root; a forbidden one does not', async ({ page }) => {
  await mock(page, { files: { '/gone': 404, '/root': 403 } })
  await page.goto('/files?path=%2Fgone&node=agent-1')
  await expect(page).toHaveURL(/\/files\?node=agent-1$/)
  await page.goto('/files?path=%2Froot&node=agent-1')
  await page.waitForTimeout(800)
  await expect(page).toHaveURL(/path=%2Froot/)
})

test.describe('phone', () => {
  test.use({ viewport: { width: 412, height: 860 }, hasTouch: true })

  // A pick on a page about all servers opens the server's dashboard; More
  // stayed open over it. On a server page the pick stays where it is, and so
  // does More, its menu now under the new server's name.
  test('a pick that opens a dashboard closes More; one that stays keeps it', async ({ page }) => {
    await mock(page, { storage: CLUSTER })
    await page.goto('/cluster/nodes')
    await page.getByRole('button', { name: 'More', exact: true }).tap()
    const drawer = page.getByRole('dialog')
    await drawer.getByRole('button', { name: /^m-1/ }).tap()
    await drawer.getByRole('button', { name: /^agent-1/ }).tap()
    await expect(page).toHaveURL(/\/dashboard\?node=agent-1$/)
    await expect(drawer).toHaveCount(0)

    await page.getByRole('button', { name: 'More', exact: true }).tap()
    await drawer.getByRole('button', { name: /^agent-1/ }).tap()
    await drawer.getByRole('button', { name: /^m-2/ }).tap()
    await expect(page).toHaveURL(/\/dashboard\?node=m-2$/)
    // Past the drawer's closing slide: a drawer on its way out still shows.
    await page.waitForTimeout(1000)
    await expect(drawer).toHaveAttribute('data-state', 'open')
    await expect(drawer.getByRole('region', { name: 'm-2' })).toBeVisible()
  })

  test("the bottom bar's open tab, tapped again, adds no history; the bar and More name the server", async ({ page }) => {
    await mock(page, { storage: CLUSTER })
    await page.goto('/home')
    const bar = page.getByRole('navigation').filter({ has: page.getByRole('button', { name: 'More', exact: true }) })
    await expect(bar.getByRole('link', { name: 'Docker' })).toHaveAttribute('href', '/docker?node=m-1')
    // About every server: its address names none, before a tap or after.
    const home = bar.getByRole('link', { name: 'Home' })
    await expect(home).toHaveAttribute('href', '/home')
    const before = await page.evaluate(() => history.length)
    await home.tap()
    await home.tap()
    await expect(page).toHaveURL(/\/home$/)
    expect(await page.evaluate(() => history.length)).toBe(before)
    await page.getByRole('button', { name: 'More', exact: true }).tap()
    const drawer = page.getByRole('dialog')
    await expect(drawer.getByRole('link', { name: 'Dashboard' })).toHaveAttribute('href', '/dashboard?node=m-1')
    await expect(drawer.getByRole('link', { name: 'Files' })).toHaveAttribute('href', '/files?node=m-1')
    await expect(drawer.getByRole('link', { name: 'Nodes' })).toHaveAttribute('href', '/cluster/nodes')
  })

  test('a switch stays on the page and replaces the address', async ({ page }) => {
    const requests = await mock(page)
    await page.goto('/services?node=m-1')
    const before = await page.evaluate(() => history.length)
    await page.getByRole('button', { name: 'More', exact: true }).tap()
    const drawer = page.getByRole('dialog')
    await drawer.getByRole('button', { name: /^m-1/ }).tap()
    await drawer.getByRole('button', { name: /^agent-1/ }).tap()
    await expect(page).toHaveURL(/\/services\?node=agent-1$/)
    expect(await page.evaluate(() => history.length)).toBe(before)
    await expect.poll(() => requests.some((r) => r.startsWith('/system/services') && r.includes('node=agent-1'))).toBe(true)
  })
})
