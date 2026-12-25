import type { Page, WebSocketRoute } from '@playwright/test'

// A cluster as its pages ask for it: its status, its servers, and the leader's
// overview, both read and pushed over the socket. Shared by the specs of the
// server list; what one of them changes, it changes in `cluster`.

export interface Reply { status: number; body: unknown }
export const ok = (data: unknown): Reply => ({ status: 200, body: { success: true, data } })
export const fail = (status: number, code: string, message: string): Reply => ({ status, body: { success: false, error: { code, message } } })

export interface MockNode {
  id: string
  name: string
  kind?: 'manager' | 'agent'
  role: string
  status: string
  api_address: string
  grpc_address: string
  labels?: Record<string, string>
  joined_at: string
  last_seen: string
  silent_since?: string
}

const node = (id: string, name: string, over: Partial<MockNode>): MockNode => ({
  id, name, role: '', status: 'online', api_address: '', grpc_address: '', joined_at: '2026-01-01T00:00:00Z', last_seen: new Date().toISOString(), ...over,
})
export const manager = (i: number, name: string, over: Partial<MockNode> = {}) =>
  node(`m-${i}`, name, { kind: 'manager', role: 'voter', api_address: `192.0.2.${i}:3628`, grpc_address: `192.0.2.${i}:3629`, ...over })
export const agent = (i: number, name: string, over: Partial<MockNode> = {}) =>
  node(`a-${i}`, name, { kind: 'agent', api_address: `198.51.100.${i}:3628`, grpc_address: `198.51.100.${i}:3629`, ...over })

export interface Cluster {
  name: string
  nodes: MockNode[]
  /** Versions by server id; the rest run `version`. */
  versions: Record<string, string>
  version: string
  /** The newest release the leader knows of. */
  latest?: string
  /** The release the leader says it is updating to. */
  updating?: string
  events: unknown[]
  leaderId: string
  localId: string
  /** The status says this server is in no cluster (`configured`: its cluster did not start). */
  standalone?: boolean | 'configured'
  /** What reads of the list answer instead: the leader is not there or cannot be reached. */
  listRefused?: Reply
  /** What a request answers, by "METHOD path"; an array answers in order, its last entry for good. */
  replies: Record<string, Reply | Reply[]>
}

export interface Call { method: string; path: string; body: unknown }

export interface Mock {
  cluster: Cluster
  calls: Call[]
  /** Pushes the list over the socket, as the leader has it now or with these fields. */
  push: (over?: Record<string, unknown>) => Promise<void>
}

export function overviewOf(c: Cluster) {
  return {
    name: c.name, node_count: c.nodes.length, leader_id: c.leaderId, nodes: c.nodes, latest_version: c.latest, updating: c.updating, events: c.events,
    metrics: c.nodes.map((n) => ({
      node_id: n.id, cpu_percent: 1, memory_percent: 1, disk_percent: 1, container_count: 0, uptime_seconds: 1, version: c.versions[n.id] ?? c.version, timestamp: 0,
    })),
  }
}

export async function mockCluster(page: Page, over: Partial<Cluster> = {}, lang = 'en'): Promise<Mock> {
  const cluster: Cluster = {
    name: 'lab', nodes: [manager(1, 'node-a'), manager(2, 'node-b'), manager(3, 'node-c')], versions: {}, version: '0.80.0', events: [],
    leaderId: 'm-1', localId: 'm-1', replies: {}, ...over,
  }
  const calls: Call[] = []
  const asked: Record<string, number> = {}
  const sockets: WebSocketRoute[] = []
  await page.addInitScript((language) => {
    sessionStorage.setItem('token', 'fixture-token')
    localStorage.setItem('sfpanel_language', language)
    // What the page told the shell: the menu reads the cluster again on this event.
    const w = window as unknown as { clusterChanged: number }
    w.clusterChanged = 0
    window.addEventListener('sfpanel:cluster-changed', () => { w.clusterChanged++ })
  }, lang)
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace('/api/v1', '')
    const method = req.method()
    if (method !== 'GET') calls.push({ method, path: path + url.search, body: req.postData() ? req.postDataJSON() : null })
    const send = (r: Reply) => (typeof r.body === 'string'
      ? route.fulfill({ status: r.status, headers: { 'Content-Type': 'text/event-stream' }, body: r.body })
      : route.fulfill({ status: r.status, json: r.body }))
    const set = cluster.replies[`${method} ${path}`]
    if (set) {
      const list = Array.isArray(set) ? set : [set]
      const at = asked[path] = (asked[path] ?? 0) + 1
      return send(list[Math.min(at, list.length) - 1])
    }
    if (cluster.listRefused && (path === '/cluster/overview' || path === '/cluster/nodes')) return send(cluster.listRefused)
    const isLeader = cluster.leaderId === cluster.localId
    let data: unknown = {}
    if (path === '/auth/setup-status') data = { setup_required: false }
    else if (path === '/auth/ws-ticket') data = { ticket: 'fixture-ticket' }
    else if (path === '/cluster/status') {
      data = cluster.standalone
        ? { enabled: false, ...(cluster.standalone === 'configured' ? { configured: true } : {}) }
        : { enabled: true, name: cluster.name, node_count: cluster.nodes.length, leader_id: cluster.leaderId, local_id: cluster.localId, is_leader: isLeader, stale: !cluster.leaderId }
    } else if (path === '/cluster/nodes') data = { nodes: cluster.nodes, local_id: cluster.localId, is_leader: isLeader }
    else if (path === '/cluster/overview') data = overviewOf(cluster)
    else if (path === '/cluster/events') data = { events: cluster.events }
    else if (path === '/cluster/interfaces') data = { interfaces: [{ name: 'eth0', address: '192.0.2.10' }, { name: 'eth1', address: '198.51.100.20' }] }
    else if (path === '/cluster/name') { cluster.name = (req.postDataJSON() as { name: string }).name; data = { name: cluster.name } }
    return send(ok(data))
  })
  await page.routeWebSocket(/\/ws\//, (socket) => { if (socket.url().includes('/ws/cluster/overview')) sockets.push(socket) })
  const push: Mock['push'] = async (fields = {}) => {
    for (let i = 0; sockets.length === 0 && i < 200; i++) await page.waitForTimeout(50)
    sockets.at(-1)!.send(JSON.stringify({ enabled: true, local_id: cluster.localId, is_leader: cluster.leaderId === cluster.localId, stale: false, ...overviewOf(cluster), ...fields }))
  }
  return { cluster, calls, push }
}

/** The body of an update's event stream. */
export const sse = (...events: unknown[]) => events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('')

/** One server's row, in the table of a wide window. */
export const row = (page: Page, name: string) => page.getByRole('table').locator('tbody tr').filter({ has: page.locator('[data-node-name]').getByText(name, { exact: true }) })
export const rows = (page: Page) => page.getByRole('table').locator('tbody tr')

/** What is done to one server, or to the cluster, from its menu. */
export async function choose(page: Page, name: string, item: string | RegExp) {
  await row(page, name).getByRole('button', { name: `Node actions for ${name}` }).click()
  await page.getByRole('menuitem', { name: item }).click()
}
export async function chooseForCluster(page: Page, item: string | RegExp) {
  await page.getByRole('button', { name: 'Cluster actions' }).click()
  await page.getByRole('menuitem', { name: item }).click()
}
