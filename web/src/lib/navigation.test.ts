import { describe, expect, it } from 'vitest'
import ko from '../i18n/locales/ko.json'
import en from '../i18n/locales/en.json'
import addresses from './addresses.json'
import { BOTTOM_NAV_ITEMS, GROUP_ORDER, NAV_ITEMS, TERMINAL_ROUTES, documentTitle, isTerminalRoute, moreMenu, navFor, navOwner, navTabs, pageHead, pageTitleKey, settingsEntry, viewKey } from './navigation'

const at = (tree: unknown, key: string): unknown =>
  key.split('.').reduce<unknown>((n, p) => (n && typeof n === 'object' ? (n as Record<string, unknown>)[p] : undefined), tree)

const DAILY = ['/terminal', '/docker', '/files', '/logs']
const MANAGE = ['/dashboard', '/services', '/network', '/firewall', '/disk']
const FLEET = ['/cluster/running', '/cluster/nodes', '/cluster/tasks', '/map', '/agents']

describe('the menu', () => {
  const byGroup = (cluster: boolean) => GROUP_ORDER.map((group) => navFor(cluster).filter((e) => e.group === group).map((e) => e.to))

  // Eight rows with both groups closed: five of its own, the first screen and settings among them, are always there.
  it('keeps what is opened daily in sight, and groups the rest of a server and the pages about all of them', () => {
    expect(byGroup(true)).toEqual([['/home'], DAILY, MANAGE, FLEET, ['/settings']])
    const rows = navFor(true).filter((e) => e.group !== 'manage' && e.group !== 'fleet').length + 2
    expect(rows).toBe(8)
  })

  it('has no pages about all servers to group on a single one: the two it has close its own list', () => {
    expect(byGroup(false)).toEqual([['/home'], DAILY, [...MANAGE, '/map', '/cluster'], [], ['/settings']])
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

  it('gives system five tabs ending in performance tuning, the servers two, the dashboard two, Docker six ending in the app store', () => {
    expect(navTabs('/services').map((t) => t.to)).toEqual(['/services', '/processes', '/cron', '/packages', '/tuning'])
    expect(navOwner('/tuning')?.entry.to).toBe('/services')
    expect(pageTitleKey('/tuning')).toBe('layout.nav.tuning')
    expect(navTabs('/cluster/nodes').map((t) => t.to)).toEqual(['/cluster/nodes', '/cluster/security'])
    expect(navTabs('/dashboard').map((t) => t.to)).toEqual(['/dashboard', '/running'])
    expect(navTabs('/docker').map((t) => t.to).at(-1)).toBe('/appstore')
    expect(navTabs('/docker')).toHaveLength(6)
  })

  it('puts the disk setup work last', () => {
    expect(navTabs('/disk').map((t) => t.to)).toEqual(['/disk/overview', '/disk/usage', '/disk/filesystems', '/disk/swap', '/disk/network-shares', '/disk/partitions', '/disk/lvm', '/disk/raid'])
  })

  it('folds the rare tabs into a menu named for what it holds, and performance tuning into none', () => {
    const folds = Object.fromEntries(NAV_ITEMS.flatMap((e) => e.tabs ?? []).filter((t) => t.fold).map((t) => [t.to, t.fold]))
    expect(folds).toEqual({
      '/docker/images': 'resources', '/docker/volumes': 'resources', '/docker/networks': 'resources',
      '/network/wireguard': 'vpn', '/network/tailscale': 'vpn',
      '/disk/partitions': 'setup', '/disk/lvm': 'setup', '/disk/raid': 'setup',
    })
    // The menu stands where its first tab would, so its tabs stand together.
    for (const { tabs = [] } of NAV_ITEMS) {
      const runs = tabs.map((t) => t.fold).filter((fold, i, all) => fold && fold !== all[i - 1])
      expect(new Set(runs).size).toBe(runs.length)
    }
    for (const tree of [ko, en]) expect(Object.values(folds).filter((fold) => typeof at(tree, `layout.tabs.${fold}`) !== 'string')).toEqual([])
  })

  it('finds the owner by the longest match', () => {
    expect(navOwner('/processes')).toMatchObject({ entry: { to: '/services' }, tab: { to: '/processes' } })
    expect(navOwner('/cluster/running')?.entry.to).toBe('/cluster/running')
    expect(navOwner('/cluster/tasks/runs/7')?.entry.to).toBe('/cluster/tasks')
    expect(navOwner('/cluster/nodes')).toMatchObject({ entry: { to: '/cluster/nodes' }, tab: { to: '/cluster/nodes' } })
    expect(navOwner('/cluster/overview')?.entry.to).toBe('/cluster')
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

describe('the head of a page', () => {
  const head = (pathname: string, cluster: boolean | null) => {
    const h = pageHead(pathname, cluster)
    return h && { title: h.titleKey, tabs: h.tabs.map((t) => t.to), back: h.back?.to }
  }

  it("is its menu entry's name and the entry's tabs, and no strip for a page that has none beside it", () => {
    expect(head('/processes', true)).toEqual({ title: 'layout.nav.system', tabs: ['/services', '/processes', '/cron', '/packages', '/tuning'], back: undefined })
    expect(head('/docker/stacks/web', false)).toMatchObject({ title: 'layout.nav.docker', tabs: navTabs('/docker').map((t) => t.to) })
    expect(head('/files', true)).toEqual({ title: 'layout.nav.files', tabs: [], back: undefined })
    expect(head('/cluster/tasks/runs/7', true)).toEqual({ title: 'layout.nav.tasks', tabs: [], back: undefined })
    expect(head('/no-such-page', true)).toBeNull()
  })

  // In a cluster the running board shows the same for every server.
  it('puts what runs here beside the dashboard on a single server only', () => {
    expect(head('/running', false)).toEqual({ title: 'layout.nav.dashboard', tabs: ['/dashboard', '/running'], back: undefined })
    for (const cluster of [true, null]) {
      expect(head('/dashboard', cluster)).toEqual({ title: 'layout.nav.dashboard', tabs: [], back: undefined })
      expect(head('/running', cluster)).toEqual({ title: 'layout.tabs.runningHere', tabs: [], back: undefined })
    }
  })

  it('leads from key rotation back to the server list, whose menu it is opened from', () => {
    expect(head('/cluster/security', true)).toEqual({ title: 'cluster.nav.security', tabs: [], back: '/cluster/nodes' })
    expect(head('/cluster/nodes', true)).toEqual({ title: 'layout.nav.nodes', tabs: [], back: undefined })
    // A single server has a cluster to create or join and nothing beside it.
    expect(head('/cluster/overview', false)).toEqual({ title: 'layout.nav.cluster', tabs: [], back: undefined })
    // Its name is the browser tab's too, and the app's list still has it as a tab.
    expect(pageTitleKey('/cluster/security')).toBe('cluster.nav.security')
    expect(navTabs('/cluster/nodes').map((t) => t.to)).toContain('/cluster/security')
  })

  // The shell takes the focus to a new view and lets it rise; a tab pressed in
  // the strip keeps the focus and is there at once.
  it('tells a move to another view from a tab of the same one', () => {
    expect(viewKey('/services')).toBe(viewKey('/cron'))
    expect(viewKey('/cluster/nodes')).not.toBe(viewKey('/cluster/security'))
    expect(viewKey('/cluster/nodes')).not.toBe(viewKey('/cluster/tasks'))
    expect(viewKey('/no-such-page')).toBe('/no-such-page')
  })

  it('names every way back in ko and en', () => {
    const keys = NAV_ITEMS.flatMap((e) => e.tabs ?? []).flatMap((t) => (t.back ? [t.back.labelKey] : []))
    expect(keys).toHaveLength(1)
    for (const tree of [ko, en]) expect(keys.filter((key) => typeof at(tree, key) !== 'string')).toEqual([])
  })
})

// Bookmarks, links in messages and the pages an Android app remembers hold
// these addresses. The list is frozen: an address may come to lead somewhere
// else (its value is where it lands) and is never taken out. A page the menu
// gains joins it, and the count goes up with it, never down.
// e2e/tests/server-url.spec.ts opens every one of them.
describe('the addresses that have to go on opening', () => {
  const registry = [...new Set(NAV_ITEMS.flatMap((e) => [e.to, ...(e.tabs ?? []).map((t) => t.to)]))]
  const kept = Object.keys(addresses)

  it('are the 45 of 0.108 and the first screen, and none of the menu is missing', () => {
    expect(kept).toHaveLength(46)
    expect(registry.filter((to) => !kept.includes(to))).toEqual([])
  })

  it('belong to an entry of the menu, and land on a page it still has', () => {
    expect(kept.filter((to) => navOwner(to) === null)).toEqual([])
    expect(Object.entries(addresses).filter(([, lands]) => !registry.includes(lands))).toEqual([])
  })
})

describe('moreMenu', () => {
  const view = (cluster: boolean) => { const { server, fleet } = moreMenu(cluster); return { server: server.map((e) => e.to), fleet: fleet.map((e) => e.to) } }

  it("holds what the bottom bar does not: the server's pages, then those about all servers", () => {
    expect(view(true)).toEqual({ server: ['/files', ...MANAGE], fleet: FLEET })
    expect(view(false)).toEqual({ server: ['/files', ...MANAGE, '/map', '/cluster'], fleet: [] })
  })

  it('with the bottom bar and settings has every entry once', () => {
    for (const cluster of [true, false]) {
      const { server, fleet } = view(cluster)
      expect([...BOTTOM_NAV_ITEMS.map((e) => e.to), ...server, ...fleet, settingsEntry.to].sort()).toEqual(navFor(cluster).map((e) => e.to).sort())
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
