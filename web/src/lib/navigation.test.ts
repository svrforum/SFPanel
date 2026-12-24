import { describe, expect, it } from 'vitest'
import ko from '../i18n/locales/ko.json'
import en from '../i18n/locales/en.json'
import { BOTTOM_NAV_ITEMS, GROUP_ORDER, NAV_ITEMS, TERMINAL_ROUTES, documentTitle, isTerminalRoute, moreMenuGroups, navFor, navOwner, navTabs, pageTitleKey } from './navigation'

const at = (tree: unknown, key: string): unknown =>
  key.split('.').reduce<unknown>((n, p) => (n && typeof n === 'object' ? (n as Record<string, unknown>)[p] : undefined), tree)

const CLUSTER = ['/home', '/terminal', '/dashboard', '/docker', '/files', '/logs', '/services', '/network', '/firewall', '/disk', '/cluster/running', '/map', '/cluster/tasks', '/agents', '/cluster', '/settings']

describe('the menu', () => {
  it('lists 16 entries in a cluster and 13 on a single server, in sidebar order', () => {
    expect(navFor(true).map((e) => e.to)).toEqual(CLUSTER)
    expect(navFor(false).map((e) => e.to)).toEqual(CLUSTER.filter((to) => to !== '/cluster/running' && to !== '/cluster/tasks' && to !== '/agents'))
  })

  it('groups the first screen by itself, nine server entries, then five for all servers, then settings', () => {
    expect(navFor(true).map((e) => e.group)).toEqual(['home', ...Array(9).fill('server'), 'fleet', 'fleet', 'fleet', 'fleet', 'fleet', 'tail'])
  })

  // The sidebar, the More drawer and the app draw group by group: an entry
  // listed among another group's would be drawn elsewhere than it is listed.
  it('lists its entries group by group, in the order the groups are drawn', () => {
    const order = NAV_ITEMS.map((e) => GROUP_ORDER.indexOf(e.group))
    expect(order).toEqual([...order].sort((a, b) => a - b))
    expect(new Set(order).size).toBe(GROUP_ORDER.length)
  })

  // About every server: in the server's own group it would stand under one
  // server's name, and its address would carry that server.
  it('opens on a page about every server, in both modes', () => {
    for (const cluster of [true, false]) expect(navFor(cluster)[0]).toMatchObject({ to: '/home', labelKey: 'layout.nav.home', group: 'home', scope: 'fleet' })
    expect(pageTitleKey('/home')).toBe('layout.nav.home')
  })

  it('gives the map its devices and rack tabs, owned by the map', () => {
    expect(navTabs('/map').map((t) => t.to)).toEqual(['/map', '/map/rack'])
    expect(navOwner('/map/rack')).toMatchObject({ entry: { to: '/map' }, tab: { to: '/map/rack' } })
    expect(pageTitleKey('/map/rack')).toBe('layout.nav.map')
    expect(navFor(true).find((e) => e.to === '/map')?.scope).toBe('fleet')
  })

  it('keeps the bottom bar and its order', () => {
    expect(BOTTOM_NAV_ITEMS.map((e) => e.to)).toEqual(['/home', '/docker', '/terminal', '/logs'])
  })

  it('gives system five tabs ending in performance tuning, the cluster three, the dashboard two, Docker six ending in the app store', () => {
    expect(navTabs('/services').map((t) => t.to)).toEqual(['/services', '/processes', '/cron', '/packages', '/tuning'])
    expect(navOwner('/tuning')?.entry.to).toBe('/services')
    expect(pageTitleKey('/tuning')).toBe('layout.nav.tuning')
    expect(navTabs('/cluster').map((t) => t.to)).toEqual(['/cluster/overview', '/cluster/nodes', '/cluster/security'])
    expect(navTabs('/dashboard').map((t) => t.to)).toEqual(['/dashboard', '/running'])
    expect(navTabs('/docker').map((t) => t.to).at(-1)).toBe('/appstore')
    expect(navTabs('/docker')).toHaveLength(6)
  })

  it('puts the disk setup work last, folded', () => {
    const tabs = navTabs('/disk')
    expect(tabs.map((t) => t.to)).toEqual(['/disk/overview', '/disk/usage', '/disk/filesystems', '/disk/swap', '/disk/network-shares', '/disk/partitions', '/disk/lvm', '/disk/raid'])
    expect(tabs.filter((t) => t.fold === 'setup').map((t) => t.to)).toEqual(['/disk/partitions', '/disk/lvm', '/disk/raid'])
  })

  it('finds the owner by the longest match', () => {
    expect(navOwner('/processes')).toMatchObject({ entry: { to: '/services' }, tab: { to: '/processes' } })
    expect(navOwner('/cluster/running')?.entry.to).toBe('/cluster/running')
    expect(navOwner('/cluster/tasks/runs/7')?.entry.to).toBe('/cluster/tasks')
    expect(navOwner('/cluster/nodes')).toMatchObject({ entry: { to: '/cluster' }, tab: { to: '/cluster/nodes' } })
    expect(navOwner('/docker/stacks/web')?.tab?.to).toBe('/docker/stacks')
    // An entry that leads to its own first tab: the tab, so the page is titled by it.
    expect(navOwner('/services')).toMatchObject({ entry: { to: '/services' }, tab: { to: '/services' } })
    expect(navOwner('/servicesx')).toBeNull()
    expect(navOwner('/no-such-page')).toBeNull()
  })

  it('titles a page by its own tab where it has one, otherwise by its section', () => {
    expect(pageTitleKey('/processes')).toBe('layout.nav.processes')
    expect(pageTitleKey('/services')).toBe('layout.nav.services')
    expect(pageTitleKey('/running')).toBe('layout.tabs.runningHere')
    expect(pageTitleKey('/appstore/x')).toBe('layout.nav.appstore')
    expect(pageTitleKey('/network/wireguard')).toBe('layout.nav.networkVpn')
    expect(pageTitleKey('/dashboard')).toBe('layout.nav.dashboard')
    expect(pageTitleKey('/cluster/running')).toBe('layout.nav.running')
    expect(pageTitleKey('/')).toBeNull()
  })

  it('puts the agents page after group tasks, about every server, in a cluster only', () => {
    const agents = NAV_ITEMS.find((e) => e.to === '/agents')
    expect(agents).toMatchObject({ labelKey: 'layout.nav.agents', group: 'fleet', scope: 'fleet', clusterOnly: true })
    expect(navOwner('/agents')?.entry.to).toBe('/agents')
    expect(pageTitleKey('/agents')).toBe('layout.nav.agents')
  })

  it('resolves every label key in ko and en', () => {
    const keys = NAV_ITEMS.flatMap((e) => [e.labelKey, ...(e.mobileLabelKey ? [e.mobileLabelKey] : []), ...(e.tabs ?? []).map((t) => t.labelKey)])
    for (const tree of [ko, en]) expect(keys.filter((key) => typeof at(tree, key) !== 'string')).toEqual([])
  })
})

describe('moreMenuGroups', () => {
  const view = (cluster: boolean) => moreMenuGroups(cluster).map((g) => [g.group, g.items.map((e) => e.to)])

  it('groups what the bottom bar does not carry: the server pages, all servers, then settings', () => {
    expect(view(true)).toEqual([
      ['server', ['/dashboard', '/files', '/services', '/network', '/firewall', '/disk']],
      ['fleet', ['/cluster/running', '/map', '/cluster/tasks', '/agents', '/cluster']],
      ['tail', ['/settings']],
    ])
    expect(view(false)).toEqual([
      ['server', ['/dashboard', '/files', '/services', '/network', '/firewall', '/disk']],
      ['fleet', ['/map', '/cluster']],
      ['tail', ['/settings']],
    ])
  })

  it('leaves out the bottom bar, and with it holds every entry once', () => {
    for (const cluster of [true, false]) {
      const more = moreMenuGroups(cluster).flatMap((g) => g.items.map((e) => e.to))
      const bottom = BOTTOM_NAV_ITEMS.map((e) => e.to)
      expect(more.filter((to) => bottom.includes(to))).toEqual([])
      expect([...bottom, ...more].sort()).toEqual(navFor(cluster).map((e) => e.to).sort())
    }
  })
})

describe('isTerminalRoute', () => {
  // The one console page hosts the xterm and its own input area; the shell
  // has to drop its padding and hide the bottom nav there.
  it('covers the terminal page, and the retired AI route is no longer one', () => {
    expect(isTerminalRoute('/terminal')).toBe(true)
    expect(isTerminalRoute('/ai')).toBe(false)
    expect(TERMINAL_ROUTES).toEqual(['/terminal'])
  })

  it('matches exactly, so a child route is an ordinary page', () => {
    expect(isTerminalRoute('/terminal/x')).toBe(false)
    expect(isTerminalRoute('/docker')).toBe(false)
    expect(isTerminalRoute('')).toBe(false)
  })

  it('names routes that exist in the registry, and the registry has no AI entry', () => {
    const routes = new Set(NAV_ITEMS.map((i) => i.to))
    for (const r of TERMINAL_ROUTES) expect(routes.has(r)).toBe(true)
    expect(routes.has('/ai')).toBe(false)
  })
})

describe('documentTitle', () => {
  it('names the page, the server, then the product', () => expect(documentTitle('Docker', 'node-b')).toBe('Docker · node-b · SFPanel'))
  it('leaves the server out when there is none', () => expect(documentTitle('Docker', null)).toBe('Docker · SFPanel'))
  it('is the product alone without a page', () => expect(documentTitle(null, 'node-b')).toBe('SFPanel'))
})
