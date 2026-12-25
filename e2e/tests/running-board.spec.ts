import { test, expect, type Page } from '@playwright/test'
import { comeBack, moreAction } from './helpers'

// The running board: what runs on every node, with what needs looking at on
// top. Mocked API only: a cluster of an attached manager with stacks, an
// offline agent and a manager without Docker that is older than the guest
// list (and, for the failure case, an agent whose first container read fails;
// for the guests, a Proxmox host one of whose VMs is that manager), or one
// server with no cluster.
test.use({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })

const PROJECT = 'com.docker.compose.project'
const port = (PublicPort: number, IP = '0.0.0.0', Type = 'tcp') => ({ IP, PrivatePort: PublicPort, PublicPort, Type })
const ctr = (name: string, State: string, Status: string, project?: string, Ports: unknown[] = []) => ({
  Id: `${name}-id`, Names: [`/${name}`], Image: `example/${name}:latest`, State, Status, Ports, Created: 1,
  Labels: project ? { [PROJECT]: project } : {},
})
const managed = (name: string) => ({ name, compose_file: 'compose.yaml', has_env: false, path: `/opt/stacks/${name}`, service_count: 0, running_count: 0, real_status: 'stopped' })

// The attached manager: a stack running, one in part with a restarting
// container, one in part with a killed one, one stopped on purpose, and
// standalone containers running, exited long ago and exited just now.
const ALPHA = {
  projects: ['media', 'photos', 'wiki', 'monitoring'].map(managed),
  containers: [
    ctr('media-player-1', 'running', 'Up 3 hours', 'media', [port(8096), port(8096, '::')]),
    ctr('media-indexer-1', 'running', 'Up 3 hours', 'media', [port(9117, '127.0.0.1')]),
    // A job that ran once and ended with code 0: how this stack is meant to look.
    ctr('media-init-1', 'exited', 'Exited (0) 3 days ago', 'media'),
    ctr('photos-server-1', 'running', 'Up 2 hours', 'photos', [port(2283)]),
    ctr('photos-web-1', 'running', 'Up 2 hours', 'photos'),
    ctr('photos-redis-1', 'running', 'Up 2 hours', 'photos'),
    ctr('photos-ml-1', 'restarting', 'Restarting (1) 4 seconds ago', 'photos'),
    ctr('wiki-app-1', 'running', 'Up 5 hours', 'wiki', [port(3000), port(53, '0.0.0.0', 'udp')]),
    // Killed: the stack runs in part, and its line says what ended.
    ctr('wiki-db-1', 'exited', 'Exited (137) 2 days ago', 'wiki'),
    ctr('monitoring-prom-1', 'exited', 'Exited (0) 5 days ago', 'monitoring'),
    ctr('monitoring-grafana-1', 'exited', 'Exited (0) 5 days ago', 'monitoring'),
    ctr('speedtest', 'running', 'Up 2 days', undefined, [port(8765)]),
    ctr('old-test', 'exited', 'Exited (1) 3 days ago'),
    ctr('backup-agent', 'exited', 'Exited (1) 2 hours ago'),
  ],
}
const BRAVO = {
  projects: [managed('cloud')],
  containers: [ctr('cloud-app-1', 'running', 'Up 1 hour', 'cloud', [port(8080)]), ctr('agent-tool', 'running', 'Up 1 hour')],
}

const base = { role: 'voter', joined_at: '2026-01-01T00:00:00Z', grpc_address: '192.0.2.1:3629' }
const LAST_SEEN = new Date(Date.now() - 5 * 60_000).toISOString()
const alpha = { ...base, id: 'm-1', name: 'alpha-node', kind: 'manager', status: 'online', api_address: '192.0.2.1:3628', last_seen: LAST_SEEN }
const charlie = { ...base, id: 'a-2', name: 'charlie-agent', kind: 'agent', role: '', status: 'offline', api_address: '198.51.100.9:3628', last_seen: LAST_SEEN }
const delta = { ...base, id: 'm-2', name: 'delta-node', kind: 'manager', status: 'online', api_address: '192.0.2.2:3628', last_seen: LAST_SEEN }
const bravo = { ...base, id: 'a-1', name: 'bravo-agent', kind: 'agent', role: '', status: 'online', api_address: '198.51.100.7:3628', last_seen: LAST_SEEN }
const pve = { ...base, id: 'p-1', name: 'pve-host', kind: 'agent', role: '', status: 'online', api_address: '198.51.100.20:3628', last_seen: LAST_SEEN }

// The Proxmox host's guests: a VM that is delta-node (by its NIC address,
// which delta-node reports in lower case), an LXC container that is none of
// the nodes, and a VM that is stopped. Docker's example address range only.
const GiB = 1024 ** 3
const guest = (vmid: number, name: string, kind: string, status: string, macs: string[], extra = {}) => ({
  vmid, name, kind, status, cpus: 2, mem: status === 'running' ? GiB : 0, maxmem: 4 * GiB, uptime: 0, tags: [], macs, ...extra,
})
const GUESTS = [
  guest(101, 'delta-vm', 'qemu', 'running', ['02:42:AC:11:00:02'], { tags: ['prod'] }),
  guest(102, 'dns', 'lxc', 'running', ['02:42:AC:11:00:30'], { cpus: 0.5, mem: 256 * 1024 ** 2, maxmem: GiB }),
  guest(103, 'old-win', 'qemu', 'stopped', []),
]
const iface = (name: string, mac_address: string) => ({ name, type: 'ethernet', state: 'up', mac_address, mtu: 1500, speed: 0, addresses: [], is_default: false, driver: '' })
const INTERFACES: Record<string, unknown[]> = {
  'm-1': [iface('lo', ''), iface('eth0', '02:42:ac:11:00:10')],
  'm-2': [iface('lo', ''), iface('eth0', '02:42:ac:11:00:02')],
  'p-1': [iface('lo', ''), iface('vmbr0', '02:42:ac:11:00:20')],
}

const metrics = (id: string, cpu: number) => ({ node_id: id, cpu_percent: cpu, memory_percent: 61, disk_percent: 72, container_count: 0, uptime_seconds: 1, version: '0.88.0', timestamp: 0 })

interface Opts {
  cluster?: boolean
  /** Adds bravo-agent, whose container read fails until `state.bravoFails` is cleared. */
  bravo?: boolean
  /** Adds pve-host, a Proxmox host without Docker, with three guests. */
  pve?: boolean
  /** A node whose guest list Proxmox fails to give. */
  guestsFail?: string
  /** The node the node menu is on (node scope). */
  current?: string
  language?: 'en' | 'ko'
  /** Containers the attached node runs besides its own. */
  extra?: ReturnType<typeof ctr>[]
  /** localStorage the first load finds (a returning operator's). */
  storage?: Record<string, string>
}

async function mock(page: Page, opts: Opts = {}) {
  const cluster = opts.cluster ?? true
  const nodes = [alpha, charlie, delta, ...(opts.bravo ? [bravo] : []), ...(opts.pve ? [pve] : [])]
  const state = { bravoFails: true, portmap: [] as string[], asked: [] as string[], interfaces: [] as string[] }
  await page.addInitScript(({ language, current, storage }) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', language)
    if (current) localStorage.setItem('sfpanel_current_node', current)
    // Only on the first load: a later one must find what the page itself stored.
    if (sessionStorage.getItem('fixture-seeded')) return
    sessionStorage.setItem('fixture-seeded', '1')
    for (const [k, v] of Object.entries(storage)) localStorage.setItem(k, v)
  }, { language: opts.language ?? 'en', current: opts.current ?? '', storage: opts.storage ?? {} })
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace('/api/v1', '')
    const node = url.searchParams.get('node') ?? 'm-1'
    const fail = (status: number, code: string, message: string) =>
      route.fulfill({ status, json: { success: false, error: { code, message } } })
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') data = cluster
      ? { enabled: true, name: 'lab', node_count: nodes.length, leader_id: 'm-1', local_id: 'm-1', is_leader: true }
      : { enabled: false }
    else if (path === '/cluster/nodes') data = { nodes, local_id: 'm-1', is_leader: true }
    else if (path === '/cluster/overview') data = {
      name: 'lab', node_count: nodes.length, leader_id: 'm-1', nodes,
      metrics: [metrics('m-1', 23), metrics('m-2', 6), ...(opts.bravo ? [metrics('a-1', 41)] : []), ...(opts.pve ? [metrics('p-1', 17)] : [])],
    }
    else if (path === '/cluster/events') data = { events: [] }
    else if (path === '/system/overview') data = {
      host: { hostname: 'solo-server', os: 'linux', platform: 'debian', platform_version: '13', kernel: '6.12', uptime: 1, num_cpu: 4 },
      metrics: { cpu: 12, mem_percent: 40, disk_percent: 55 }, version: '0.88.0', metrics_history: [],
    }
    else if (path === '/system/portmap') {
      state.portmap.push(node)
      data = [
        { port: 22, proto: 'tcp', state: 'listening', firewall: null, containers: [], process: { pid: 1, name: 'sshd' } },
        { port: 8096, proto: 'tcp', state: 'listening', firewall: null, containers: [{ id: 'media-player-1-id', name: 'media-player-1', stack: 'media' }], process: null },
        { port: 41641, proto: 'udp', state: 'bound', firewall: null, containers: [], process: { pid: 2, name: 'tailscaled' } },
      ]
    }
    else if (path === '/system/guests') {
      if (node === opts.guestsFail) return fail(500, 'PVE_GUESTS_ERROR', 'pvesh failed: ipcc_send_rec[1] failed: Connection refused')
      // delta-node is older than the route.
      if (node === 'm-2') return fail(404, 'NOT_FOUND', 'Not Found')
      data = node === 'p-1' ? GUESTS : []
    }
    else if (path === '/network/interfaces') {
      state.interfaces.push(node)
      data = INTERFACES[node] ?? []
    }
    else if (path === '/docker/compose' || path === '/docker/containers') {
      state.asked.push(`${path}?${node}`)
      if (node === 'm-2' || node === 'p-1') return fail(503, 'DOCKER_UNAVAILABLE', 'Docker is not available on this node')
      if (node === 'a-1' && path === '/docker/containers' && state.bravoFails) return fail(500, 'INTERNAL_ERROR', 'docker: daemon timed out')
      const fixture = node === 'a-1' ? BRAVO : ALPHA
      data = path === '/docker/compose' ? fixture.projects : node === 'a-1' ? fixture.containers : [...fixture.containers, ...(opts.extra ?? [])]
    }
    else if (path.endsWith('/inspect')) data = { state: 'running', hostname: 'h', image: 'i', ports: [], mounts: [], networks: [], env: [] }
    else if (/batch|history|events|metrics/.test(path)) data = []
    await route.fulfill({ json: { success: true, data } })
  })
  await page.routeWebSocket(/\/ws\//, () => {})
  return state
}

const region = (page: Page, name: string) => page.getByRole('region', { name, exact: true })

// The ports are links lifted over their tile's own; they were lifted over the
// line at the top of the page as well, which names the servers.
test('what scrolls away goes under the line that names the servers', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 420 }) // low enough for the board to scroll that far
  // The line is drawn beside a folded menu: the open one says it itself.
  await page.addInitScript(() => localStorage.setItem('sfpanel-sidebar-collapsed', 'true'))
  await mock(page)
  await page.goto('/cluster/running')
  const chip = page.getByRole('link', { name: /8096/ }).first()
  await expect(chip).toBeVisible()
  await chip.evaluate((el) => { document.querySelector('main')!.scrollTop += el.getBoundingClientRect().top - 12 })
  // What is seen where the port is.
  await expect.poll(() => chip.evaluate((el) => {
    const port = el.getBoundingClientRect()
    const y = port.y + port.height / 2
    const line = document.querySelector('[data-scope-bar]')!
    const { top, bottom } = line.getBoundingClientRect()
    if (y <= top || y >= bottom) return `not under it: ${y} of ${top} to ${bottom}`
    const seen = document.elementFromPoint(port.x + port.width / 2, y)
    return line.contains(seen) ? 'the line' : `over it: ${seen?.outerHTML.slice(0, 160)}`
  })).toBe('the line')
})

test('datacenter scope: totals, what needs attention in order, and links that lead somewhere', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/running')
  await expect(page.getByRole('heading', { name: 'Running', level: 1 })).toBeVisible()

  await expect(page.getByTestId('total-nodes')).toContainText('2 / 3')
  await expect(page.getByTestId('total-stacks')).toContainText('4')
  await expect(page.getByTestId('total-running')).toContainText('7')
  await expect(page.getByTestId('total-attention')).toContainText('5')

  const attention = region(page, 'Needs attention 5')
  const lines = attention.getByRole('listitem')
  await expect(lines).toHaveCount(5)
  await expect(lines.nth(0)).toContainText(/^charlie-agent — Offline, last seen 5 minutes ago\. View nodes/)
  await expect(lines.nth(1)).toContainText('photos · alpha-node — 3 of 4 services running. ml keeps restarting. Open stack')
  await expect(lines.nth(2)).toContainText('wiki · alpha-node — 1 of 2 services running. db exited 2 days ago (exit code 137). Open stack')
  await expect(lines.nth(3)).toContainText('backup-agent · alpha-node — Exited 2 hours ago (exit code 1). View logs')
  // However long ago it failed: the dashboard counts it too.
  await expect(lines.nth(4)).toContainText('old-test · alpha-node — Exited 3 days ago (exit code 1). View logs')
  await expect(lines.nth(0).getByRole('link', { name: 'View nodes (charlie-agent)' })).toHaveAttribute('href', '/cluster/nodes?status=offline')
  // Every line leads to a screen whose address names the line's server, so a
  // new tab opens it on that server too.
  await expect(lines.nth(1).getByRole('link', { name: 'Open stack (photos)' })).toHaveAttribute('href', '/docker/stacks/photos?node=m-1')
  await expect(lines.nth(3).getByRole('link', { name: 'View logs (backup-agent)' })).toHaveAttribute('href', '/docker/containers?container=backup-agent-id&tab=logs&node=m-1')
  // Stopped on purpose is a tile, not a line.
  await expect(attention).not.toContainText('monitoring')

  const alphaRegion = region(page, 'alpha-node')
  await expect(alphaRegion).toContainText('Leader')
  await expect(alphaRegion).toContainText('CPU23%')
  await expect(alphaRegion.getByRole('heading', { name: 'Stacks 4', level: 3 })).toBeVisible()
  await expect(alphaRegion.getByRole('heading', { name: 'Standalone containers 3', level: 3 })).toBeVisible()
  await expect(alphaRegion.getByText('Partly running 3/4')).toBeVisible()
  await expect(alphaRegion.getByText('ml Restarting')).toBeVisible()
  await expect(alphaRegion.getByText('Stopped 0/2')).toBeVisible()

  // A stack whose only idle container ended with code 0 says its count and
  // how that container ended, and is no warning: not in the list above, and
  // not drawn as one. The stack with a killed container is both.
  const tileOf = (name: string) => alphaRegion.getByRole('listitem').filter({ has: page.getByRole('link', { name, exact: true }) })
  await expect(tileOf('media')).toContainText('Partly running 2/3')
  await expect(tileOf('media')).toContainText('init Exited 3 days ago')
  await expect(tileOf('media')).not.toHaveClass(/border-destructive/)
  await expect(tileOf('wiki')).toContainText('Partly running 1/2')
  await expect(tileOf('wiki')).toHaveClass(/border-destructive/)
  await expect(attention).not.toContainText('media')

  // A port chip is a tint of its own, not one laid over the tile: over a
  // warning tile's red tint the blue letters fell to 4.41:1.
  const chipBackground = await tileOf('photos').getByRole('link', { name: '2283 (opens in a new tab)' }).evaluate((el) => getComputedStyle(el).backgroundColor)
  expect(chipBackground, 'the chip paints an opaque colour').not.toMatch(/\/|rgba/)

  // The attached node's ports open on the browser's own host, in a new tab.
  const player = alphaRegion.getByRole('link', { name: '8096 (opens in a new tab)' })
  await expect(player).toHaveAttribute('href', 'http://localhost:8096/')
  await expect(player).toHaveAttribute('target', '_blank')
  await expect(player).toHaveAttribute('rel', /noopener/)
  // Loopback-bound and UDP ports are words, not links.
  await expect(alphaRegion.getByText('9117 internal')).toBeVisible()
  await expect(alphaRegion.getByRole('link', { name: /9117/ })).toHaveCount(0)
  await expect(alphaRegion.getByText('53/udp')).toBeVisible()
  await expect(alphaRegion.getByRole('link', { name: /^53/ })).toHaveCount(0)

  // A stack tile opens the stack on its node.
  await expect(alphaRegion.getByRole('link', { name: 'media', exact: true })).toHaveAttribute('href', '/docker/stacks/media?node=m-1')

  // The offline node is not asked; the node without Docker says so calmly.
  await expect(region(page, 'charlie-agent')).toContainText('A node that is not answering is not asked.')
  await expect(region(page, 'delta-node')).toContainText('Docker is not installed here, or not running.')
  await expect(region(page, 'delta-node').getByRole('alert')).toHaveCount(0)
})

// The containers page and the dashboard read the same row, so the board has to
// agree with them about a container somebody stopped, whatever its code.
test('a container somebody stopped is no finding, in a stack or by itself', async ({ page }) => {
  const stopped = { State: 'exited', Status: 'Exited (137) 2 hours ago', stop_requested: true }
  await mock(page, { extra: [
    ctr('cache-web-1', 'running', 'Up 1 hour', 'cache'), { ...ctr('cache-redis-1', '', '', 'cache'), ...stopped }, { ...ctr('drawer', '', ''), ...stopped },
  ] })
  await page.goto('/cluster/running')
  await expect(page.getByTestId('total-attention')).toContainText('5')
  const alphaRegion = region(page, 'alpha-node')
  const tileOf = (name: string) => alphaRegion.getByRole('listitem').filter({ has: page.getByRole('link', { name, exact: true }) })
  await expect(tileOf('cache')).toContainText('redis Exited 2 hours ago')
  await expect(tileOf('cache')).not.toHaveClass(/border-destructive/)
  await expect(tileOf('drawer')).not.toHaveClass(/border-destructive/)
  await expect(region(page, 'Needs attention 5')).not.toContainText(/cache|drawer/)
})

// Docker lists one whose port was taken as created, or with the end of the run
// before: seven days ago here, for a start that failed just now.
test('a container that could not be started is a finding, in words of its own', async ({ page }) => {
  await mock(page, { extra: [
    ctr('shop-web-1', 'running', 'Up 1 hour', 'shop'), { ...ctr('shop-db-1', 'created', 'Created', 'shop'), start_failed: true },
    { ...ctr('drawer', 'exited', 'Exited (128) 7 days ago'), start_failed: true },
  ] as ReturnType<typeof ctr>[] })
  await page.goto('/cluster/running')
  const attention = region(page, 'Needs attention 7')
  await expect(attention).toContainText('shop · alpha-node — 1 of 2 services running. db could not start. Open stack')
  await expect(attention).toContainText('drawer · alpha-node — Could not start. View logs')
  const alphaRegion = region(page, 'alpha-node')
  const tileOf = (name: string) => alphaRegion.getByRole('listitem').filter({ has: page.getByRole('link', { name, exact: true }) })
  await expect(tileOf('shop')).toContainText('db Could not start')
  await expect(tileOf('shop')).toHaveClass(/border-destructive/)
  await expect(tileOf('drawer')).toContainText('Could not start')
  await expect(tileOf('drawer')).not.toContainText('ago')
  await expect(tileOf('drawer')).toHaveClass(/border-destructive/)
})

test('a node whose containers fail shows why and a retry, and the others stay drawn', async ({ page }) => {
  const state = await mock(page, { bravo: true })
  await page.goto('/cluster/running')
  const bravoRegion = region(page, 'bravo-agent')
  const error = bravoRegion.getByRole('alert')
  await expect(error).toContainText('Could not load what runs here')
  await expect(error).toContainText('docker: daemon timed out')
  // The others are drawn, and the failed node is left out of the totals, which say so.
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
  await expect(page.getByTestId('total-stacks')).toContainText('4')
  await expect(page.getByText('1 node could not be loaded and is left out of the totals.')).toBeVisible()

  state.bravoFails = false
  await error.getByRole('button', { name: 'Retry' }).click()
  await expect(bravoRegion.getByRole('link', { name: 'cloud', exact: true })).toBeVisible()
  await expect(bravoRegion.getByRole('link', { name: '8080 (opens in a new tab)' })).toHaveAttribute('href', 'http://198.51.100.7:8080/')
  await expect(page.getByTestId('total-stacks')).toContainText('5')
  await expect(page.getByText(/could not be loaded/)).toHaveCount(0)
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()

  // A container opens on its own node's containers screen, which the address names.
  await bravoRegion.getByRole('link', { name: 'agent-tool', exact: true }).click()
  await expect(page).toHaveURL(/\/docker\/containers\?container=agent-tool-id&node=a-1$/)
  await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))).toBe('a-1')
})

// The page's own line said "Loading…" for as long as the page stayed open
// when the first read failed, above a body saying it could not be loaded.
test('a first load that fails is said once, where the list would be', async ({ page }) => {
  const state = await mock(page, { bravo: true, current: 'a-1' })
  await page.goto('/running')
  const main = page.getByRole('main')
  const error = main.getByRole('alert')
  await expect(error).toContainText('docker: daemon timed out')
  await expect(main.getByText('Loading…')).toHaveCount(0)
  // Nothing was ever read, so there is no older list to warn about.
  await expect(main.getByText('Could not refresh')).toHaveCount(0)
  // Its retry asks again, and then there is nothing left to say.
  state.bravoFails = false
  await error.getByRole('button', { name: 'Retry' }).click()
  await expect(main.getByRole('link', { name: 'cloud', exact: true })).toBeVisible()
  await expect(error).toHaveCount(0)
})

// The board is kept when the list of servers cannot be read again: the page's
// first line says so, where it stood in the heading before.
test('a board that could not be read again says so above it', async ({ page }) => {
  await mock(page)
  let down = false
  await page.route('**/api/v1/cluster/overview', (route) => down
    ? route.fulfill({ status: 503, json: { success: false, error: { code: 'INTERNAL_ERROR', message: 'leader unreachable' } } })
    : route.fallback())
  await page.goto('/cluster/running')
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
  down = true
  await comeBack(page)
  const note = page.getByRole('main').getByRole('status').filter({ hasText: 'Could not refresh' })
  await expect(note).toBeVisible()
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
  down = false
  await note.getByRole('button', { name: 'Retry' }).click()
  await expect(note).toHaveCount(0)
})

test('a node list that answers after the page was left asks no node', async ({ page }) => {
  const state = await mock(page)
  let release!: () => void
  const held = new Promise<void>((resolve) => { release = resolve })
  // Registered after the mock's, so tried first: the node list is held back.
  await page.route('**/api/v1/cluster/overview', async (route) => {
    await held
    await route.fallback()
  })
  await page.goto('/cluster/running')
  const title = page.getByRole('main').getByRole('heading', { name: 'Running', exact: true })
  await expect(title).toBeVisible()
  await page.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name: 'Settings' }).click()
  // Left, and not only by the address: the page itself is gone.
  await expect(page).toHaveURL(/\/settings$/)
  await expect(title).toHaveCount(0)
  release()
  await page.waitForTimeout(800)
  expect(state.asked).toEqual([])
})

test('node scope on a single server: no node header, the same tiles', async ({ page }) => {
  await mock(page, { cluster: false })
  await page.goto('/running')
  // A tab beside the dashboard's summary, which only a single server has.
  await expect(page.getByRole('heading', { name: 'Dashboard', level: 1 })).toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Dashboard' }).getByRole('link', { name: 'Running here' })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByTestId('total-nodes')).toHaveCount(0)
  await expect(page.getByTestId('total-stacks')).toContainText('4')
  await expect(page.getByTestId('total-running')).toContainText('7')
  await expect(page.getByTestId('total-attention')).toContainText('4')
  // No node header: nothing to fold, no section named for the server.
  await expect(page.getByRole('button', { name: 'solo-server' })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'solo-server' })).toHaveCount(0)

  await expect(page.getByRole('heading', { name: 'Stacks 4', level: 2 })).toBeVisible()
  const lines = region(page, 'Needs attention 4').getByRole('listitem')
  await expect(lines.nth(0)).toContainText(/^photos — 3 of 4 services running/)
  await expect(lines.nth(0).getByRole('link', { name: 'Open stack (photos)' })).toHaveAttribute('href', '/docker/stacks/photos')
  await expect(page.getByRole('link', { name: 'media', exact: true })).toHaveAttribute('href', '/docker/stacks/media')
  await expect(page.getByRole('link', { name: '8096 (opens in a new tab)' })).toHaveAttribute('href', 'http://localhost:8096/')
  await expect(page.getByRole('link', { name: 'speedtest', exact: true })).toHaveAttribute('href', '/docker/containers?container=speedtest-id')

  // "View logs" opens the container on its logs.
  await region(page, 'Needs attention 4').getByRole('link', { name: 'View logs (backup-agent)' }).click()
  await expect(page).toHaveURL(/\/docker\/containers\?container=backup-agent-id&tab=logs$/)
  await expect(page.getByRole('dialog').getByRole('tab', { name: 'Logs' })).toHaveAttribute('aria-selected', 'true')
})

// A project started by hand has no stack screen: its tile opens the node's
// containers, searched by the project. Its containers are often named
// without it (container_name: grafana), and a search over names and images
// alone opened an empty list.
test('a project the panel does not manage opens its containers, whatever they are named', async ({ page }) => {
  await mock(page, { cluster: false, extra: [ctr('grafana', 'running', 'Up 1 hour', 'observ'), ctr('prom', 'running', 'Up 1 hour', 'observ')] })
  await page.goto('/running')
  const tile = page.getByRole('main').getByRole('link', { name: 'observ', exact: true })
  await expect(tile).toHaveAttribute('href', '/docker/containers?search=observ')
  await tile.click()
  await expect(page).toHaveURL(/\/docker\/containers\?search=observ$/)
  // The containers screen, with the project in its search field.
  await expect(page.getByRole('searchbox', { name: 'Search name, image or port' })).toHaveValue('observ')
  const main = page.getByRole('main')
  await expect(main.getByRole('button', { name: 'grafana', exact: true })).toBeVisible()
  await expect(main.getByRole('button', { name: 'prom', exact: true })).toBeVisible()
  await expect(main.getByTitle('media-player-1', { exact: true })).toHaveCount(0)
})

test('a Proxmox host lists its guests, and a VM that is one of the nodes leads to it', async ({ page }) => {
  const state = await mock(page, { pve: true })
  await page.goto('/cluster/running')
  const pveRegion = region(page, 'pve-host')
  await expect(pveRegion.getByRole('heading', { name: 'VMs and LXC containers 3', level: 3 })).toBeVisible()
  // The guests come above what Docker would have to say, which here is that it is not there.
  await expect(pveRegion).toContainText('Docker is not installed here, or not running.')

  const tiles = pveRegion.getByRole('list').filter({ hasText: 'delta-vm' }).locator(':scope > li')
  await expect(tiles).toHaveCount(3)
  await expect(tiles.nth(0)).toContainText('delta-vm')
  await expect(tiles.nth(0)).toContainText('Running')
  await expect(tiles.nth(0)).toContainText('VM 101 · CPU 2 · Memory 1.0 GB / 4.0 GB')
  await expect(tiles.nth(0).getByRole('list', { name: 'Tags' })).toHaveText('prod')
  await expect(tiles.nth(0)).toContainText('Cluster node delta-node')
  await expect(tiles.nth(1)).toContainText('LXC 102 · CPU 0.5 · Memory 256.0 MB / 1.0 GB')
  await expect(tiles.nth(1)).not.toContainText('Cluster node')
  await expect(tiles.nth(2)).toContainText('old-win')
  await expect(tiles.nth(2)).toContainText('Stopped')
  await expect(tiles.nth(2)).toContainText('VM 103 · CPU 2 · Memory 4.0 GB')

  // A stopped guest is not news, and guests add nothing to the totals.
  await expect(page.getByTestId('total-attention')).toContainText('5')
  await expect(region(page, 'Needs attention 5')).not.toContainText('old-win')
  await expect(page.getByTestId('total-stacks')).toContainText('4')
  // Interfaces are asked of the online nodes only: not of charlie-agent.
  expect([...new Set(state.interfaces)].sort()).toEqual(['m-1', 'm-2', 'p-1'])

  // The VM's node link brings delta-node's section into view, its header in focus.
  const toNode = tiles.nth(0).getByRole('link', { name: 'delta-node' })
  await expect(toNode).toHaveAttribute('href', '#running-node-m-2')
  await toNode.click()
  const deltaToggle = region(page, 'delta-node').getByRole('button', { name: 'delta-node' })
  await expect(deltaToggle).toBeFocused()
  await expect(deltaToggle).toBeInViewport()

  // The search finds a guest by its name and by its vmid.
  const search = page.getByRole('searchbox', { name: 'Find by stack, container or service name' })
  await search.fill('dns')
  await expect(pveRegion.getByRole('heading', { name: 'VMs and LXC containers 1' })).toBeVisible()
  await expect(region(page, 'alpha-node')).toHaveCount(0)
  await search.fill('103')
  await expect(pveRegion.getByText('old-win')).toBeVisible()
  await expect(pveRegion.getByText('delta-vm')).toHaveCount(0)
})

test('guests that could not be listed say so beside the stacks, and an older node shows no guests', async ({ page }) => {
  const state = await mock(page, { guestsFail: 'm-1' })
  await page.goto('/cluster/running')
  const alphaRegion = region(page, 'alpha-node')
  await expect(alphaRegion.getByRole('heading', { name: 'VMs and LXC containers', exact: true, level: 3 })).toBeVisible()
  const line = alphaRegion.getByRole('alert')
  await expect(line).toContainText('Could not load the list.')
  await expect(line).toContainText('pvesh failed: ipcc_send_rec[1] failed: Connection refused')
  await expect(alphaRegion.getByRole('link', { name: 'photos', exact: true })).toBeVisible()
  await expect(page.getByTestId('total-stacks')).toContainText('4')

  // delta-node answers 404: no group, and no error.
  const deltaRegion = region(page, 'delta-node')
  await expect(deltaRegion).toContainText('Docker is not installed here, or not running.')
  await expect(deltaRegion.getByRole('heading', { name: /VMs and LXC/ })).toHaveCount(0)
  await expect(deltaRegion.getByRole('alert')).toHaveCount(0)
  // No node has guests, so no node is asked for its interfaces.
  expect(state.interfaces).toEqual([])
})

test("node scope: a Proxmox host's VM that is another node leads to that node's board", async ({ page }) => {
  await mock(page, { pve: true, current: 'p-1' })
  await page.goto('/running')
  await expect(page.getByRole('heading', { name: 'VMs and LXC containers 3', level: 2 })).toBeVisible()
  // In the page, not the server picker beside it.
  const toNode = page.getByRole('main').getByRole('link', { name: 'delta-node' })
  await toNode.click()
  await expect(page).toHaveURL(/\/running\?node=m-2$/)
  await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel_current_node'))).toBe('m-2')
  await expect(page.getByText('Docker is not installed here, or not running.')).toBeVisible()
  await expect(page.getByRole('heading', { name: /VMs and LXC/ })).toHaveCount(0)
})

test('the search narrows the tiles, and a search with no match offers to clear it', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/running')
  const alphaRegion = region(page, 'alpha-node')
  await expect(alphaRegion.getByRole('link', { name: 'photos', exact: true })).toBeVisible()

  const search = page.getByRole('searchbox', { name: 'Find by stack, container or service name' })
  await search.fill('indexer')
  await expect(alphaRegion.getByRole('heading', { name: 'Stacks 1' })).toBeVisible()
  await expect(alphaRegion.getByRole('link', { name: 'media', exact: true })).toBeVisible()
  await expect(alphaRegion.getByRole('link', { name: 'photos', exact: true })).toHaveCount(0)
  await expect(alphaRegion.getByRole('heading', { name: /Standalone containers/ })).toHaveCount(0)

  await search.fill('no-such-thing')
  await expect(page.getByText('Nothing matches “no-such-thing”.')).toBeVisible()
  await expect(region(page, 'alpha-node')).toHaveCount(0)
  // The sentence brings its own way back, beside the one in the box.
  await page.getByText('Nothing matches “no-such-thing”.').locator('..').getByRole('button', { name: 'Clear search' }).click()
  await expect(search).toHaveValue('')
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
})

test('a node section folds, and stays folded on the next visit', async ({ page }) => {
  await mock(page)
  await page.goto('/cluster/running')
  const toggle = region(page, 'alpha-node').getByRole('button', { name: 'alpha-node' })
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toHaveCount(0)
  await page.reload()
  // A reload fetches the app and the lazy page again, which a dev server on a
  // busy host can take longer than one assertion's wait for.
  await expect(page.getByRole('heading', { name: 'Running', level: 1 })).toBeVisible({ timeout: 20_000 })
  await expect(region(page, 'alpha-node').getByRole('button', { name: 'alpha-node' })).toHaveAttribute('aria-expanded', 'false')
})

test('the host listeners are asked for only when opened', async ({ page }) => {
  const state = await mock(page)
  await page.goto('/cluster/running')
  const alphaRegion = region(page, 'alpha-node')
  await expect(alphaRegion.getByRole('link', { name: 'photos', exact: true })).toBeVisible()
  expect(state.portmap).toEqual([])
  await alphaRegion.getByText('Services listening on the host').click()
  await expect(alphaRegion.getByText('Services listening on the host 2')).toBeVisible()
  await expect(alphaRegion.getByText('sshd :22')).toBeVisible()
  await expect(alphaRegion.getByText('tailscaled :41641/udp')).toBeVisible()
  expect(state.portmap).toEqual(['m-1'])
})

test('both routes are titled by the screen', async ({ page }) => {
  await mock(page, { language: 'ko' })
  await page.goto('/cluster/running')
  await expect(page.getByRole('heading', { name: '실행 현황', level: 1 })).toBeVisible()
  await expect(page).toHaveTitle('실행 현황 · SFPanel')
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
  await page.goto('/running')
  // In a cluster no strip has it: it is headed by its own name.
  await expect(page.getByRole('heading', { name: '실행 중인 항목', level: 1 })).toBeVisible()
  await expect(page.getByRole('main').locator('[data-tab-thumb]')).toHaveCount(0)
  await expect(page).toHaveTitle('실행 중인 항목 · alpha-node · SFPanel')
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
})

for (const width of [360, 320]) {
  test(`phone ${width}px: one column and no sideways scroll`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 })
    await mock(page)
    await page.goto('/cluster/running')
    const tiles = region(page, 'alpha-node').getByRole('list').filter({ has: page.getByRole('link', { name: 'photos', exact: true }) }).locator(':scope > li')
    await expect(tiles).toHaveCount(4)
    const xs = await tiles.evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().left)))
    expect(new Set(xs).size).toBe(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(await page.evaluate(() => {
      const main = document.querySelector('main')!
      return main.scrollWidth <= main.clientWidth
    })).toBe(true)
  })
}

// The network and rack views became the map's devices and rack tabs. A view
// kept from before opens the map once, by replace, and the board from then on.
test('a view kept as network opens the map, once', async ({ page }) => {
  await mock(page, { storage: { 'sfpanel-running-view': 'network' } })
  await page.goto('/dashboard'); const before = await page.evaluate(() => history.length)
  await page.goto('/cluster/running')
  await expect(page).toHaveURL(/\/map$/)
  expect(await page.evaluate(() => history.length)).toBe(before + 1)
  await expect.poll(() => page.evaluate(() => localStorage.getItem('sfpanel-running-view'))).toBe('board')
  // No loop between the board and the map: Back leaves both.
  await page.goBack(); await expect(page).toHaveURL(/\/dashboard/)
  await page.goto('/cluster/running'); await expect(page).toHaveURL(/\/cluster\/running$/)
  await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
})

test('a view kept as rack opens the rack, even while the shell puts the server in the address', async ({ page }) => {
  // A returning operator: the cached mode and server id let the shell put
  // ?node= in the address in its first commit.
  await mock(page, { storage: { 'sfpanel-running-view': 'rack', 'sfpanel-cluster-mode': 'true', 'sfpanel-cluster-local-id': 'm-1' } })
  await page.goto('/running')
  await expect(page).toHaveURL(/\/map\/rack$/)
  await expect(page.getByTestId('rack-view')).toBeVisible()
})

test('the board has two views, and its menu offers the one it is not in', async ({ page }) => {
  await mock(page); await page.goto('/cluster/running')
  await page.getByRole('button', { name: 'More actions' }).click()
  await expect(page.getByRole('menuitem')).toHaveText(['Show as canvas'])
})

// The canvas: the same data as a map. Its chunk (with the library) is asked
// for only once the canvas is chosen: by its module path on the dev server,
// by its chunk name in a build.
const canvasChunk = /RunningCanvas|@xyflow|xyflow_react/
const canvas = (page: Page) => page.getByRole('application', { name: 'Running canvas' })
const box = (page: Page, name: string) => canvas(page).getByRole('group', { name, exact: true })

async function chooseCanvas(page: Page) {
  await moreAction(page, 'Show as canvas')
  await expect(canvas(page)).toBeVisible({ timeout: 20_000 })
}

test.describe('canvas', () => {
  test('is fetched only when chosen, and the choice is kept', async ({ page }) => {
    const asked: string[] = []
    page.on('request', (r) => { if (canvasChunk.test(r.url())) asked.push(r.url()) })
    await mock(page)
    await page.goto('/cluster/running')
    await expect(region(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })).toBeVisible()
    expect(asked).toEqual([])

    await chooseCanvas(page)
    expect(asked.length).toBeGreaterThan(0)
    await expect(page.getByTestId('total-stacks')).toHaveCount(0)

    await page.reload()
    await expect(canvas(page)).toBeVisible({ timeout: 20_000 })
    await moreAction(page, 'Show as board')
    await expect(canvas(page)).toHaveCount(0)
    await expect(page.getByTestId('total-stacks')).toContainText('4')
  })

  test('draws a box per server and an edge from a VM to the server it is', async ({ page }) => {
    await mock(page, { pve: true })
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    for (const name of ['alpha-node', 'charlie-agent', 'delta-node', 'pve-host']) await expect(box(page, name)).toBeVisible()
    const pveBox = box(page, 'pve-host')
    await expect(pveBox.getByRole('heading', { name: 'VMs and LXC containers 3' })).toBeVisible()
    await expect(pveBox.getByText('delta-vm')).toBeVisible()
    await expect(pveBox).toContainText('Running')
    await expect(pveBox).toContainText('Stopped')
    await expect(box(page, 'alpha-node').getByText('Partly running 3/4')).toBeVisible()
    await expect(box(page, 'delta-node')).toContainText('Docker is not installed here, or not running.')

    // The one guest that is a server is the one edge, named for what it joins.
    const edge = canvas(page).getByRole('img', { name: 'VM delta-vm on pve-host → delta-node' })
    await expect(edge).toHaveCount(1)
    await expect(canvas(page).locator('.react-flow__edge')).toHaveCount(1)
    await expect(canvas(page).locator('.react-flow__edge.animated')).toHaveCount(0)

    // A search draws only what it finds; a box with nothing left is its header.
    await page.getByRole('searchbox', { name: 'Find by stack, container or service name' }).fill('dns')
    await expect(pveBox.getByText('dns')).toBeVisible()
    await expect(pveBox.getByText('delta-vm')).toHaveCount(0)
    await expect(canvas(page).locator('.react-flow__edge')).toHaveCount(0)
    await expect(box(page, 'alpha-node')).toBeVisible()
    await expect(box(page, 'alpha-node').getByRole('link')).toHaveCount(0)
    await expect(box(page, 'alpha-node').getByRole('heading')).toHaveCount(1)
  })

  // Which guest is which server is learnt from a second round of reads (every
  // node's interfaces), which on a real cluster comes back after the boxes
  // are drawn and measured. The edge has to appear then too: its end is a
  // handle the box did not have when the library first measured it.
  test('an edge appears when the answer that makes it comes after the boxes were drawn', async ({ page }) => {
    await mock(page, { pve: true })
    let release!: () => void
    const held = new Promise<void>((resolve) => { release = resolve })
    await page.route('**/api/v1/network/interfaces*', async (route) => {
      await held
      await route.fallback()
    })
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'pve-host').getByRole('heading', { name: 'VMs and LXC containers 3' })).toBeVisible()
    await expect(box(page, 'delta-node')).toBeVisible()
    await expect(canvas(page).getByRole('img', { name: /delta-vm/ })).toHaveCount(0)
    // Drawn and settled before the answer comes.
    await page.waitForTimeout(1500)
    release()
    await expect(canvas(page).getByRole('img', { name: 'VM delta-vm on pve-host → delta-node' })).toHaveCount(1)
    await expect(canvas(page).locator('.react-flow__edge-path')).toHaveCount(1)
  })

  // On a real cluster the canvas is up before the nodes have answered: the
  // boxes are first drawn empty, and fill in over the next second. A view
  // fitted to the empty boxes showed the full ones cut off at the edges.
  const allBoxesInView = (page: Page) => page.evaluate(() => {
    const frame = document.querySelector('.react-flow')!.getBoundingClientRect()
    return Array.from(document.querySelectorAll('.react-flow__node')).every((node) => {
      const r = node.getBoundingClientRect()
      return r.left >= frame.left - 1 && r.right <= frame.right + 1 && r.top >= frame.top - 1 && r.bottom <= frame.bottom + 1
    })
  })
  const viewportOf = (page: Page) => page.locator('.react-flow__viewport').evaluate((el) => getComputedStyle(el).transform)
  const tall = { extra: Array.from({ length: 16 }, (_, i) => ctr(`tool-${i + 1}`, 'running', 'Up 1 hour')) }
  async function holdDocker(page: Page) {
    let release!: () => void
    const held = new Promise<void>((resolve) => { release = resolve })
    await page.route('**/api/v1/docker/**', async (route) => {
      await held
      await route.fallback()
    })
    return release
  }

  test('the view is fitted again to what the boxes hold once it arrives', async ({ page }) => {
    await mock(page, tall)
    const release = await holdDocker(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'alpha-node')).toBeVisible()
    await page.waitForTimeout(1000)
    expect(await allBoxesInView(page)).toBe(true)
    release()
    await expect(box(page, 'alpha-node').getByRole('link', { name: 'tool-16', exact: true })).toBeAttached()
    await expect.poll(() => allBoxesInView(page)).toBe(true)
  })

  test('and is left where the operator put it', async ({ page }) => {
    await mock(page, tall)
    const release = await holdDocker(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'alpha-node')).toBeVisible()
    await page.waitForTimeout(1000)
    // The background dragged: the operator has taken hold of the view.
    const frame = (await canvas(page).boundingBox())!
    await page.mouse.move(frame.x + frame.width - 60, frame.y + frame.height - 60)
    await page.mouse.down()
    await page.mouse.move(frame.x + frame.width - 160, frame.y + frame.height - 120, { steps: 8 })
    await page.mouse.up()
    const moved = await viewportOf(page)
    release()
    await expect(box(page, 'alpha-node').getByRole('link', { name: 'tool-16', exact: true })).toBeAttached()
    await page.waitForTimeout(800)
    expect(await viewportOf(page)).toBe(moved)
    // Auto arrange is how to ask for the fitted view back.
    await canvas(page).getByRole('button', { name: 'Auto arrange' }).click()
    await expect.poll(() => allBoxesInView(page)).toBe(true)
  })

  test('zoomed with the buttons, the view is the operator\'s too', async ({ page }) => {
    await mock(page, tall)
    const release = await holdDocker(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'alpha-node')).toBeVisible()
    await page.waitForTimeout(1000)
    await canvas(page).getByRole('button', { name: 'Zoom in' }).click()
    await page.waitForTimeout(500)
    const zoomed = await viewportOf(page)
    release()
    await expect(box(page, 'alpha-node').getByRole('link', { name: 'tool-16', exact: true })).toBeAttached()
    await page.waitForTimeout(800)
    expect(await viewportOf(page)).toBe(zoomed)
  })

  // The canvas is fitted to its area, so its letters are as large as the
  // area allows. On the page it has what the page leaves it; expanded, the
  // whole window.
  test('expanded, the canvas has the whole window to itself, and Escape gives it back', async ({ page }) => {
    await mock(page, { pve: true })
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'pve-host')).toBeVisible()
    const rect = async () => {
      const b = (await canvas(page).boundingBox())!
      return [Math.round(b.x), Math.round(b.y), Math.round(b.width), Math.round(b.height)]
    }
    const onPage = await rect()
    const size = page.viewportSize()!
    // On the page it takes the page's whole width, not the board's column.
    expect(onPage[2]).toBeGreaterThan(size.width - 400)

    await canvas(page).getByRole('button', { name: 'Expand', exact: true }).click()
    await expect.poll(rect).toEqual([0, 0, size.width, size.height])
    await expect.poll(() => allBoxesInView(page)).toBe(true)
    await expect(canvas(page).getByRole('button', { name: 'Restore size' })).toBeFocused()
    // What is behind it cannot be reached: Tab stays in the canvas.
    for (let i = 0; i < 14; i++) {
      await page.keyboard.press('Tab')
      expect(await page.evaluate(() => {
        const el = document.activeElement
        return !el || el === document.body || !!el.closest('.running-canvas')
      }), `focus after ${i + 1} Tab presses`).toBe(true)
    }

    await page.keyboard.press('Escape')
    await expect.poll(rect).toEqual(onPage)
    await expect.poll(() => allBoxesInView(page)).toBe(true)
    await expect(canvas(page).getByRole('button', { name: 'Expand', exact: true })).toBeVisible()
    // And the page is there again.
    await page.getByRole('button', { name: 'More actions' }).focus()
    await expect(page.getByRole('button', { name: 'More actions' })).toBeFocused()
  })

  // The canvas has no list of what needs attention above it: a tile says so
  // itself, in words and a mark, not by its red edge alone.
  test('a tile that needs attention says so, not only by its colour', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const tile = (name: string) => box(page, 'alpha-node').getByRole('listitem').filter({ hasText: name })
    await expect(tile('backup-agent')).toContainText('Crashed')
    await expect(tile('backup-agent')).toContainText('Needs attention')
    await expect(tile('photos')).toContainText('Needs attention')
    await expect(tile('old-test')).toContainText('Crashed')
    await expect(tile('old-test')).toContainText('Needs attention')
    await expect(tile('media')).not.toContainText('Needs attention')
  })

  // A node that answered once and then stops answering keeps its box as it
  // was last seen. It has to say so: a container that died since would
  // otherwise go on reading "Running".
  test('a box whose node could not be refreshed says how old it is', async ({ page }) => {
    const state = await mock(page, { bravo: true })
    state.bravoFails = false
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const bravoBox = box(page, 'bravo-agent')
    await expect(bravoBox.getByRole('link', { name: 'cloud', exact: true })).toBeVisible()
    await expect(bravoBox).not.toContainText('Could not refresh')
    state.bravoFails = true
    await comeBack(page)
    await expect(bravoBox).toContainText(/Could not refresh; showing what was seen at /)
    await expect(bravoBox.getByRole('link', { name: 'cloud', exact: true })).toBeVisible()
  })

  test('a tile leads where it does on the board', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const photos = box(page, 'alpha-node').getByRole('link', { name: 'photos', exact: true })
    await expect(photos).toHaveAttribute('href', '/docker/stacks/photos?node=m-1')
    await photos.click()
    await expect(page).toHaveURL(/\/docker\/stacks\/photos\?node=m-1$/)
  })

  test("node scope: the server's one box, its tiles leading to this server's screens", async ({ page }) => {
    await mock(page, { cluster: false })
    await page.goto('/running')
    await chooseCanvas(page)
    const solo = box(page, 'solo-server')
    await expect(solo.getByRole('heading', { name: 'solo-server', level: 2 })).toBeVisible()
    await expect(solo).toContainText('CPU 12%')
    await expect(solo.getByRole('link', { name: 'photos', exact: true })).toHaveAttribute('href', '/docker/stacks/photos')
    await expect(canvas(page).locator('.react-flow__node')).toHaveCount(1)
  })

  test('a moved box stays where it was put, and auto arrange puts it back', async ({ page }) => {
    await mock(page, { pve: true })
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const node = canvas(page).locator('.react-flow__node[data-id="m-2"]')
    const where = () => node.evaluate((el) => (el as HTMLElement).style.transform)
    await expect(node).toBeVisible()
    const before = await where()

    // Dragged by its header: the name is no link, so pressing it starts a drag.
    const handle = box(page, 'delta-node').getByRole('heading', { name: 'delta-node' })
    const at = (await handle.boundingBox())!
    await page.mouse.move(at.x + 10, at.y + at.height / 2)
    await page.mouse.down()
    await page.mouse.move(at.x + 90, at.y + 120, { steps: 12 })
    await page.mouse.up()
    await expect.poll(where).not.toBe(before)
    const moved = await where()
    const stored = await page.evaluate(() => JSON.parse(localStorage.getItem('sfpanel-running-canvas:cluster') ?? '{}'))
    expect(Object.keys(stored)).toEqual(['m-2'])

    await page.reload()
    await expect(node).toBeVisible({ timeout: 20_000 })
    await expect.poll(where).toBe(moved)

    await canvas(page).getByRole('button', { name: 'Auto arrange' }).click()
    await expect.poll(where).toBe(before)
    expect(await page.evaluate(() => localStorage.getItem('sfpanel-running-canvas:cluster'))).toBeNull()
  })

  test('pressing a tile neither drags its box nor pans the canvas', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const node = canvas(page).locator('.react-flow__node[data-id="m-1"]')
    const viewport = canvas(page).locator('.react-flow__viewport')
    await expect(node).toBeVisible()
    const [boxBefore, viewBefore] = [await node.getAttribute('style'), await viewport.getAttribute('style')]
    const tile = (await box(page, 'alpha-node').getByRole('link', { name: 'media', exact: true }).boundingBox())!
    await page.mouse.move(tile.x + 4, tile.y + 4)
    await page.mouse.down()
    await page.mouse.move(tile.x + 80, tile.y + 60, { steps: 8 })
    await page.mouse.up()
    expect(await node.getAttribute('style')).toBe(boxBefore)
    expect(await viewport.getAttribute('style')).toBe(viewBefore)
  })

  test('a tile reached with Tab is brought into view', async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const last = box(page, 'alpha-node').getByRole('link', { name: 'speedtest', exact: true })
    await expect(last).toBeVisible()
    // The background dragged up and to the side: the box goes out of view.
    const frame = (await canvas(page).boundingBox())!
    await page.mouse.move(frame.x + frame.width - 40, frame.y + frame.height - 40)
    await page.mouse.down()
    await page.mouse.move(frame.x + 40, frame.y + 40, { steps: 12 })
    await page.mouse.up()
    await expect(last).not.toBeInViewport()
    await last.focus()
    await expect(last).toBeInViewport()
  })

  test("follows the app's theme while open, and names its controls", async ({ page }) => {
    await mock(page)
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    const flow = page.locator('.react-flow')
    await expect(flow).toHaveClass(/\blight\b/)
    await page.evaluate(() => {
      document.documentElement.classList.add('dark')
      window.dispatchEvent(new CustomEvent('sfpanel:themechange'))
    })
    await expect(flow).toHaveClass(/\bdark\b/)
    for (const name of ['Zoom in', 'Zoom out', 'Fit to screen', 'Auto arrange']) {
      await expect(canvas(page).getByRole('button', { name })).toBeVisible()
    }
    await expect(canvas(page).getByRole('button', { name: 'Toggle Interactivity' })).toHaveCount(0)
  })

  test('phone 360px: the canvas fills the screen below the header, and the page does not scroll sideways', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await mock(page, { pve: true })
    await page.goto('/cluster/running')
    await chooseCanvas(page)
    await expect(box(page, 'pve-host')).toBeVisible()
    const size = (await canvas(page).boundingBox())!
    expect(size.width).toBeLessThanOrEqual(360)
    expect(size.height).toBeGreaterThanOrEqual(740 * 0.7 - 1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    expect(await page.evaluate(() => {
      const main = document.querySelector('main')!
      return main.scrollWidth <= main.clientWidth
    })).toBe(true)
  })
})
