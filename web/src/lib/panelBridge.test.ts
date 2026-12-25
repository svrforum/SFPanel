import { describe, expect, it } from 'vitest'
import type { ClusterNode } from '@/types/api'
import { SERVER_EVENT, bridgeServer, buildBridge, publishBridge, type PanelBridge } from './panelBridge'

const t = (k: string) => `T(${k})`

function node(over: Partial<ClusterNode> & { id: string }): ClusterNode {
  return { name: over.id, api_address: '', grpc_address: '', role: 'voter', status: 'online', joined_at: '', last_seen: '', ...over }
}

describe('the menu the app draws', () => {
  const agent = { name: 'agent-1', role: 'agent', attached: false } as const

  it('builds the five groups with every tab', () => {
    const b = buildBridge(true, agent, 'agent-1', t)
    expect(b.v).toBe(1)
    expect(b.nav.map((g) => g.group)).toEqual(['home', 'server', 'manage', 'fleet', 'tail'])
    // A group without a title gets no heading in the app: the first screen is under no server's name.
    expect(b.nav.map((g) => g.title)).toEqual(['', 'agent-1', 'T(layout.groups.manage)', 'T(layout.groups.fleet)', ''])
    expect(b.nav[0].items).toEqual([{ label: 'T(layout.nav.home)', path: '/home', tabs: [] }])
    expect(b.nav[1].items.map((i) => i.path)).toEqual(['/terminal', '/docker', '/files', '/logs'])
    const system = b.nav[2].items.find((i) => i.path === '/services')!
    expect(system.label).toBe('T(layout.nav.system)')
    expect(system.tabs.map((x) => x.path)).toEqual(['/services', '/processes', '/cron', '/packages', '/tuning'])
    expect(system.tabs.map((x) => x.label)).toEqual(['T(layout.nav.services)', 'T(layout.nav.processes)', 'T(layout.nav.cron)', 'T(layout.nav.packages)', 'T(layout.nav.tuning)'])
  })

  // The app's search looks through the tabs: without them "Alerts" found nothing.
  it('lists the tabs of settings, each by an address that opens it', () => {
    const settings = buildBridge(true, null, '', t).nav.at(-1)!.items[0]
    expect(settings.tabs).toHaveLength(5)
    expect(settings.tabs).toContainEqual({ label: 'T(settings.tabAlerts)', path: '/settings?tab=alerts' })
  })

  it('a single server has one heading and no pages about all servers', () => {
    const b = buildBridge(false, null, 'host', t)
    expect(b.server).toBeNull()
    expect(b.nav.map((g) => [g.group, g.title])).toEqual([['home', ''], ['server', ''], ['manage', 'T(layout.groups.manage)'], ['tail', '']])
    expect(b.nav.flatMap((g) => g.items).map((i) => i.path)).toHaveLength(13)
    expect(b.nav.flatMap((g) => g.items).map((i) => i.path)).not.toContain('/cluster/running')
  })

  // The title bar named the server chosen last over a page about all of them.
  it('names no server over a page about all of them, and still heads the menu with the chosen one', () => {
    const b = buildBridge(true, null, 'agent-1', t)
    expect(b.server).toBeNull()
    expect(b.nav[1]).toMatchObject({ group: 'server', title: 'agent-1' })
  })

  it('every path is a same-origin path', () => {
    for (const cluster of [true, false]) for (const g of buildBridge(cluster, null, '', t).nav) for (const i of g.items)
      for (const p of [i.path, ...i.tabs.map((x) => x.path)]) expect(p).toMatch(/^\/(?!\/)/)
  })
})

describe('the server the app names', () => {
  it('names the server only in a cluster with a known node', () => {
    const agent = node({ id: 'agent-1', kind: 'agent', role: '' })
    const manager = node({ id: 'm-1' })
    expect(bridgeServer({ clusterEnabled: false, current: manager, selected: null })).toBeNull()
    expect(bridgeServer({ clusterEnabled: null, current: manager, selected: null })).toBeNull()
    expect(bridgeServer({ clusterEnabled: true, current: undefined, selected: 'agent-1' })).toBeNull()
    expect(bridgeServer({ clusterEnabled: true, current: agent, selected: 'agent-1' })).toEqual({ name: 'agent-1', role: 'agent', attached: false })
    expect(bridgeServer({ clusterEnabled: true, current: manager, selected: null })).toEqual({ name: 'm-1', role: 'manager', attached: true })
  })

  it('announces a new server once, not a relabelled one', () => {
    const sent: Event[] = []
    const target = { dispatchEvent: (e: Event) => (sent.push(e), true) } as { __sfpanel?: PanelBridge; dispatchEvent(e: Event): boolean }
    const s = { name: 'm-1', role: 'manager', attached: true } as const
    publishBridge(target, buildBridge(true, s, 'm-1', t))
    publishBridge(target, buildBridge(true, s, 'm-1', (k) => k))
    publishBridge(target, buildBridge(true, { ...s, name: 'm-2', attached: false }, 'm-2', t))
    expect(sent.map((e) => (e as CustomEvent).detail?.name)).toEqual(['m-1', 'm-2'])
    expect(sent.map((e) => e.type)).toEqual([SERVER_EVENT, SERVER_EVENT])
    expect(target.__sfpanel?.server?.name).toBe('m-2')
  })

  it('keeps the relabelled menu even when it announces nothing', () => {
    const target = { dispatchEvent: () => true } as { __sfpanel?: PanelBridge; dispatchEvent(e: Event): boolean }
    const s = { name: 'm-1', role: 'manager', attached: true } as const
    publishBridge(target, buildBridge(true, s, 'm-1', t))
    publishBridge(target, buildBridge(true, s, 'm-1', (k) => `ko:${k}`))
    expect(target.__sfpanel?.nav[3].title).toBe('ko:layout.groups.fleet')
  })
})
