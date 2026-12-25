import {
  Activity,
  Box,
  Boxes,
  Cable,
  Clock,
  Cog,
  Container,
  Cpu,
  Database,
  FileText,
  FolderOpen,
  Gauge,
  Globe,
  HardDrive,
  House,
  Image,
  Layers,
  LayoutDashboard,
  LayoutGrid,
  ListChecks,
  MemoryStick,
  Network,
  Package,
  PieChart,
  Radar,
  Router,
  Server,
  Settings,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Store,
  Terminal,
  Waypoints,
  type LucideIcon,
} from 'lucide-react'

/**
 * Where an entry sits in the menu, in the order every surface draws the
 * groups: the first screen, what the chosen server is opened for every day,
 * the rest of its pages, the pages about all servers, then settings. The menu
 * folds `manage` and `fleet`, each behind a row of its own (lib/menuGroups).
 */
export const GROUP_ORDER = ['home', 'server', 'manage', 'fleet', 'tail'] as const
export type NavGroup = (typeof GROUP_ORDER)[number]
/** What an entry acts on: one server, all of them, or both (settings holds account and server settings). */
export type NavScope = 'server' | 'fleet' | 'mixed'
/** The menu a rarely opened tab stands in; its name is layout.tabs.<fold>. */
export type NavFold = 'setup' | 'vpn' | 'resources'

export interface NavTab {
  to: string
  labelKey: string
  icon: LucideIcon
  /**
   * A screen of its own rather than a part of its entry's page: the browser
   * tab carries the tab's name, and a dashboard shortcut can point at it.
   */
  ownTitle?: boolean
  /**
   * Drawn in the tab strip inside the menu of this name, which stands where
   * the first of its tabs would; its address is its own. Lists that are not
   * the strip (the Android app's) show it as a tab.
   */
  fold?: NavFold
  /** In the strip only in a cluster: a single server has nothing to show there. */
  clusterOnly?: boolean
  /** In the strip only on a single server: a cluster shows the same for every server elsewhere. In a cluster the address opens under the tab's own name. */
  standaloneOnly?: boolean
  /**
   * Not a tab beside the others but a page opened from another one's menu: it
   * stands in no strip, and its head has its own name and the way back there.
   */
  back?: { to: string; labelKey: string }
}

export interface NavEntry {
  to: string
  labelKey: string
  icon: LucideIcon
  group: NavGroup
  scope: NavScope
  /** The tab strip at the top of the entry's pages; the first tab is where the entry leads. */
  tabs?: NavTab[]
  /** Only in a cluster: a single server has nothing to show there. */
  clusterOnly?: boolean
  /** Only on a single server: a cluster has its pages under names of their own. */
  standaloneOnly?: boolean
  /** Shown as one of the four mobile bottom-bar tabs. */
  bottomNav?: boolean
  /** Bottom-bar label when it differs from the sidebar label (shorter). */
  mobileLabelKey?: string
}

/**
 * The single menu registry. Every navigation surface (desktop sidebar, mobile
 * bottom bar, the More drawer, the tab strips, the dashboard shortcuts, the
 * page title) derives from this list, in this order.
 */
export const NAV_ITEMS: NavEntry[] = [
  // About every server, and in a group of its own: in the server's it would stand under one server's name.
  { to: '/home', labelKey: 'layout.nav.home', icon: House, group: 'home', scope: 'fleet', bottomNav: true },
  { to: '/terminal', labelKey: 'layout.nav.terminal', icon: Terminal, group: 'server', scope: 'server', bottomNav: true, mobileLabelKey: 'layout.mobileNav.terminal' },
  {
    to: '/docker', labelKey: 'layout.nav.docker', icon: Container, group: 'server', scope: 'server', bottomNav: true, mobileLabelKey: 'layout.mobileNav.docker',
    tabs: [
      { to: '/docker/stacks', labelKey: 'docker.sidebar.stacks', icon: Layers },
      { to: '/docker/containers', labelKey: 'docker.sidebar.containers', icon: Box },
      { to: '/docker/images', labelKey: 'docker.sidebar.images', icon: Image, fold: 'resources' },
      { to: '/docker/volumes', labelKey: 'docker.sidebar.volumes', icon: HardDrive, fold: 'resources' },
      { to: '/docker/networks', labelKey: 'docker.sidebar.networks', icon: Network, fold: 'resources' },
      { to: '/appstore', labelKey: 'layout.nav.appstore', icon: Store, ownTitle: true },
    ],
  },
  { to: '/files', labelKey: 'layout.nav.files', icon: FolderOpen, group: 'server', scope: 'server' },
  { to: '/logs', labelKey: 'layout.nav.logs', icon: FileText, group: 'server', scope: 'server', bottomNav: true },
  {
    to: '/dashboard', labelKey: 'layout.nav.dashboard', icon: LayoutDashboard, group: 'manage', scope: 'server',
    tabs: [
      { to: '/dashboard', labelKey: 'layout.tabs.summary', icon: LayoutDashboard },
      { to: '/running', labelKey: 'layout.tabs.runningHere', icon: Boxes, ownTitle: true, standaloneOnly: true },
    ],
  },
  {
    to: '/services', labelKey: 'layout.nav.system', icon: Cpu, group: 'manage', scope: 'server',
    tabs: [
      { to: '/services', labelKey: 'layout.nav.services', icon: Cog, ownTitle: true },
      { to: '/processes', labelKey: 'layout.nav.processes', icon: Activity, ownTitle: true },
      { to: '/cron', labelKey: 'layout.nav.cron', icon: Clock, ownTitle: true },
      { to: '/packages', labelKey: 'layout.nav.packages', icon: Package, ownTitle: true },
      { to: '/tuning', labelKey: 'layout.nav.tuning', icon: Gauge, ownTitle: true },
    ],
  },
  {
    to: '/network', labelKey: 'layout.nav.networkVpn', icon: Network, group: 'manage', scope: 'server',
    tabs: [
      { to: '/network/interfaces', labelKey: 'network.sidebar.interfaces', icon: Cable },
      { to: '/network/wireguard', labelKey: 'network.sidebar.wireguard', icon: Shield, fold: 'vpn' },
      { to: '/network/tailscale', labelKey: 'network.sidebar.tailscale', icon: Globe, fold: 'vpn' },
    ],
  },
  {
    to: '/firewall', labelKey: 'layout.nav.firewall', icon: Shield, group: 'manage', scope: 'server',
    tabs: [
      { to: '/firewall/rules', labelKey: 'firewall.tabs.rules', icon: ShieldCheck },
      { to: '/firewall/ports', labelKey: 'firewall.tabs.ports', icon: Network },
      { to: '/firewall/fail2ban', labelKey: 'firewall.tabs.fail2ban', icon: ShieldAlert },
      { to: '/firewall/docker', labelKey: 'firewall.tabs.docker', icon: Container },
    ],
  },
  {
    to: '/disk', labelKey: 'layout.nav.disk', icon: HardDrive, group: 'manage', scope: 'server',
    tabs: [
      { to: '/disk/overview', labelKey: 'disk.tabs.overview', icon: LayoutGrid },
      { to: '/disk/usage', labelKey: 'disk.tabs.usage', icon: PieChart },
      { to: '/disk/filesystems', labelKey: 'disk.tabs.filesystems', icon: Database },
      { to: '/disk/swap', labelKey: 'disk.tabs.swap', icon: MemoryStick },
      { to: '/disk/network-shares', labelKey: 'disk.tabs.shares', icon: Network },
      { to: '/disk/partitions', labelKey: 'disk.tabs.partitions', icon: HardDrive, fold: 'setup' },
      { to: '/disk/lvm', labelKey: 'disk.tabs.lvm', icon: Layers, fold: 'setup' },
      { to: '/disk/raid', labelKey: 'disk.tabs.raid', icon: Server, fold: 'setup' },
    ],
  },
  { to: '/cluster/running', labelKey: 'layout.nav.running', icon: Boxes, group: 'fleet', scope: 'fleet', clusterOnly: true },
  {
    to: '/cluster/nodes', labelKey: 'layout.nav.nodes', icon: Server, group: 'fleet', scope: 'fleet', clusterOnly: true,
    tabs: [
      { to: '/cluster/nodes', labelKey: 'layout.nav.nodes', icon: Server },
      { to: '/cluster/security', labelKey: 'cluster.nav.security', icon: ShieldCheck, back: { to: '/cluster/nodes', labelKey: 'cluster.nodes.backTo' } },
    ],
  },
  { to: '/cluster/tasks', labelKey: 'layout.nav.tasks', icon: ListChecks, group: 'fleet', scope: 'fleet', clusterOnly: true },
  {
    to: '/map', labelKey: 'layout.nav.map', icon: Waypoints, group: 'fleet', scope: 'fleet',
    tabs: [
      { to: '/map', labelKey: 'map.tabs.devices', icon: Router },
      { to: '/map/rack', labelKey: 'map.tabs.rack', icon: Server },
    ],
  },
  { to: '/agents', labelKey: 'layout.nav.agents', icon: Radar, group: 'fleet', scope: 'fleet', clusterOnly: true },
  // A cluster to create or to join. In one, the address leads to the servers.
  { to: '/cluster', labelKey: 'layout.nav.cluster', icon: Server, group: 'fleet', scope: 'fleet', standaloneOnly: true, tabs: [{ to: '/cluster/overview', labelKey: 'layout.nav.cluster', icon: Server }] },
  { to: '/settings', labelKey: 'layout.nav.settings', icon: Settings, group: 'tail', scope: 'mixed' },
]

/**
 * The menu for the panel's mode. A single server has no pages about all
 * servers to group: the two it has close its own list. Those are copies, so
 * entries are told apart by their address.
 */
export function navFor(cluster: boolean): NavEntry[] {
  if (cluster) return NAV_ITEMS.filter((e) => !e.standaloneOnly)
  return NAV_ITEMS.filter((e) => !e.clusterOnly).map((e) => (e.group === 'fleet' ? { ...e, group: 'manage' as const } : e))
}

/** Whether a path is the page itself or one below it — /services, not /servicesx. */
export function within(pathname: string, to: string): boolean {
  return pathname === to || pathname.startsWith(to + '/')
}

export interface NavOwner {
  entry: NavEntry
  tab?: NavTab
}

/**
 * The menu entry, and its tab, that a path belongs to: the longest entry or
 * tab address the path is within, the tab when an entry and its tab share one.
 * /cluster/tasks/runs/7 is group tasks', not the cluster's; null for a path no
 * entry claims.
 */
export function navOwner(pathname: string): NavOwner | null {
  let best: NavOwner | null = null
  let length = -1
  for (const entry of NAV_ITEMS) {
    if (within(pathname, entry.to) && entry.to.length > length) {
      best = { entry }
      length = entry.to.length
    }
    for (const tab of entry.tabs ?? []) {
      if (within(pathname, tab.to) && tab.to.length >= length) {
        best = { entry, tab }
        length = tab.to.length
      }
    }
  }
  return best
}

/** The label key for a page's title: its tab's when that tab is a screen of its own, else its entry's; null for a path no entry claims. */
export function pageTitleKey(pathname: string): string | null {
  const owner = navOwner(pathname)
  if (!owner) return null
  return owner.tab?.ownTitle || owner.tab?.back ? owner.tab.labelKey : owner.entry.labelKey
}

/** A tab in the shape SubNavTabs draws (label is the i18n key). */
export interface NavStripItem {
  to: string
  icon: LucideIcon
  label: string
  fold?: NavFold
}

const stripItem = (tab: NavTab): NavStripItem => ({ to: tab.to, icon: tab.icon, label: tab.labelKey, fold: tab.fold })

/** An entry's tabs, every one of them. What a page's strip draws of them is pageHead's to say. */
export function navTabs(entryTo: string): NavStripItem[] {
  return (NAV_ITEMS.find((e) => e.to === entryTo)?.tabs ?? []).map(stripItem)
}

export interface PageHead {
  /** i18n key of the page's one level-1 heading. */
  titleKey: string
  /** The strip under it; empty for a page that has none beside it. */
  tabs: NavStripItem[]
  back?: { to: string; labelKey: string }
}

/**
 * What stands at the head of the page at an address: its menu entry's name
 * and the entry's tabs, or the page's own name when no strip has it. Null for
 * a path no entry claims. While the panel's mode is not known (null) nothing
 * is drawn that the answer might take away again.
 */
export function pageHead(pathname: string, cluster: boolean | null): PageHead | null {
  const owner = navOwner(pathname)
  if (!owner) return null
  const { entry, tab } = owner
  const alone = (t: NavTab) => t.back !== undefined || (t.standaloneOnly === true && cluster !== false)
  if (tab && alone(tab)) return { titleKey: tab.labelKey, tabs: [], back: tab.back }
  const drawn = (entry.tabs ?? []).filter((t) => !alone(t) && (!t.clusterOnly || cluster === true))
  return { titleKey: entry.labelKey, tabs: drawn.length > 1 ? drawn.map(stripItem) : [] }
}

/** What the shell treats as one view: an entry's pages, whose tabs change it in place, and a page opened from one of them. */
export function viewKey(pathname: string): string {
  const owner = navOwner(pathname)
  if (!owner) return pathname
  return owner.tab?.back ? owner.tab.to : owner.entry.to
}

/**
 * Pages whose body is a full-bleed console with its own mobile key bar. The
 * app shell drops its padding and hides the bottom nav there, or the bottom
 * bar would sit on top of the key bar. Exact match — /terminal/x is not one.
 */
export const TERMINAL_ROUTES = ['/terminal']

export function isTerminalRoute(pathname: string): boolean {
  return TERMINAL_ROUTES.includes(pathname)
}

/** The four mobile bottom-bar tabs — explicit order (terminal before logs). */
const BOTTOM_NAV_ORDER = ['/home', '/docker', '/terminal', '/logs']
export const BOTTOM_NAV_ITEMS = BOTTOM_NAV_ORDER.map(
  (to) => NAV_ITEMS.find((i) => i.to === to)!
)

export interface NavShortcut {
  to: string
  labelKey: string
  icon: LucideIcon
}

/**
 * The pages a dashboard shortcut can open, in menu order: every entry, and
 * every tab that is a screen of its own — services, processes, scheduled tasks
 * and packages were menu entries before they were tabs, and a shortcut saved
 * to one of them must still open it. An entry whose address is its own tab's
 * is listed once; the dashboard does not link to itself, nor to the first
 * screen, which is always one press away.
 */
export function shortcutCandidates(cluster: boolean): NavShortcut[] {
  return navFor(cluster).flatMap((entry) => {
    const own = (entry.tabs ?? []).filter((tab) => tab.ownTitle)
    const self = !['/dashboard', '/home'].includes(entry.to) && !own.some((tab) => tab.to === entry.to) ? [entry] : []
    return [...self, ...own].map(({ to, labelKey, icon }) => ({ to, labelKey, icon }))
  })
}

/**
 * The More drawer: everything the bottom bar does not carry. The drawer is the
 * fold, so in it both groups are open: the chosen server's pages, then those
 * about all servers. Settings stands beside logging out (settingsEntry).
 */
export function moreMenu(cluster: boolean): { server: NavEntry[]; fleet: NavEntry[] } {
  const rest = navFor(cluster).filter((e) => !e.bottomNav)
  return { server: rest.filter((e) => e.group === 'server' || e.group === 'manage'), fleet: rest.filter((e) => e.group === 'fleet') }
}

export const settingsEntry = NAV_ITEMS.find((e) => e.group === 'tail')!

/** The tab title: the page, the server it acts on when there is one, then the product; the product alone without a page. */
export function documentTitle(page: string | null, server: string | null): string {
  if (!page) return 'SFPanel'
  return server ? `${page} · ${server} · SFPanel` : `${page} · SFPanel`
}
