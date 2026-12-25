import type { TFunction } from 'i18next'
import { STALE_MS } from '@/hooks/usePolledResource'
import { hrefWithNode } from '@/lib/serverScope'
import type { AttentionData, AttentionItem, AttentionReport, AttentionSession, MutedAttention } from '@/types/api'

// What needs the operator, as Home and the dashboard say it: every server's
// own answer put together, worded and linked in one place, so that two pages
// never say two things about one item. The panel's messages take their links
// from the same table (internal/notify/testdata/links.json).

/** How many problems a page draws before the rest folds: on a phone, and from `sm` up. */
export const SHOWN_NARROW = 3
export const SHOWN_WIDE = 5

/** What is known of one server's answer. old: its panel is from before the route. */
export type AttentionLoad =
  | { phase: 'loading' }
  /**
   * at: when the answer came, by this browser's clock. lag: what a moment
   * written by the server lacks to be one of this clock's, in ms.
   * refreshError: the last ask since then failed.
   */
  | { phase: 'ready'; report: AttentionReport; at: number; lag: number; refreshError?: string }
  /** why: the reason in the panel's own words, where it has some. The rest of what a server refuses with is English, and often a library's. */
  | { phase: 'error'; error: string; why?: string }
  | { phase: 'old' }

export interface ServerRef {
  /** '' on a panel that is one server: its links name none. */
  id: string
  name: string
}

export interface AttentionServer extends ServerRef {
  load: AttentionLoad | undefined
  /** The leader hears nothing from it: since when, and whether the operator put that aside. */
  silent?: { since: string; dismissed: boolean }
  /** Not a member yet: there is nothing to ask. */
  joining?: boolean
}

// ------------------------------------------------------------------ links --

const withQuery = (path: string, params: Record<string, string>) => `${path}?${new URLSearchParams(params)}`

type Linked = Pick<AttentionItem, 'kind' | 'subject' | 'data'>

function ownPath({ kind, subject, data }: Linked): string {
  switch (kind) {
    case 'container_failed':
    case 'container_restarting':
    case 'container_unhealthy':
      return data.container ? withQuery('/docker/containers', { container: data.container, tab: 'logs' }) : '/docker/containers'
    case 'service_failed': return withQuery('/services', { service: subject })
    case 'disk_full': return data.pool ? '/disk/overview' : withQuery('/disk/usage', { path: subject })
    case 'raid_degraded': return data.pool ? '/disk/overview' : '/disk/raid'
    case 'share_down': return '/disk/network-shares'
    case 'backup_failed':
    case 'no_backup':
      return '/settings?tab=system'
    case 'cert_expiring': return '/settings?tab=https'
    case 'alerts_failing':
    case 'no_alerts':
      return '/settings?tab=alerts'
    case 'no_2fa': return '/settings'
    case 'updates': return '/packages'
    case 'reboot_required': return '/terminal'
    case 'firewall_off': return '/firewall/rules'
    case 'server_offline': return '/cluster/nodes?status=offline'
    // server_unread, and a kind a newer server sends: the server's own page.
    default: return '/dashboard'
  }
}

/** Where an item is looked at: a page of its server, named in the address in a cluster. A server that is off has none. */
export function problemPath(item: Linked, node = ''): string {
  const path = ownPath(item)
  return node && item.kind !== 'server_offline' ? hrefWithNode(path, node) : path
}

/** The terminal, on that session. */
export function sessionPath(session: string, node = ''): string {
  const path = withQuery('/terminal', { session })
  return node ? hrefWithNode(path, node) : path
}

// ------------------------------------------------------------------ words --
// Each key written out: the check that every key exists cannot see one built
// at runtime, and a kind from a newer server must read as a sentence.

export interface ItemText {
  title: string
  /** What the title leaves out, where there is something: an exit code, a pool's state. */
  detail: string
}

const DAY_MS = 86_400_000

function exitText(data: AttentionData, t: TFunction): string {
  return data.code === undefined ? '' : t('home.problem.exitCode', { code: data.code })
}

function containerFailedText(data: AttentionData, t: TFunction): ItemText {
  // The code beside these says nothing more: 137 is what a kill leaves, 128 Docker's own.
  if (data.state === 'dead') return { title: t('home.problem.containerDead'), detail: '' }
  if (data.start_failed) return { title: t('home.problem.containerNotStarted'), detail: '' }
  if (data.oom) return { title: t('home.problem.containerOom'), detail: '' }
  return { title: t('home.problem.containerFailed'), detail: exitText(data, t) }
}

function fullText({ percent, pool }: AttentionData, t: TFunction): string {
  if (percent === undefined) return pool ? t('home.problem.poolFullBare') : t('home.problem.diskFullBare')
  const values = { percent: Math.round(percent) }
  return pool ? t('home.problem.poolFull', values) : t('home.problem.diskFull', values)
}

function certText(data: AttentionData, now: string, t: TFunction): string {
  const left = Date.parse(data.not_after ?? '') - Date.parse(now)
  if (Number.isNaN(left)) return t('home.problem.certSoon')
  if (left <= 0) return t('home.problem.certExpired')
  const days = Math.floor(left / DAY_MS)
  return days === 0 ? t('home.problem.certDay') : t('home.problem.certDays', { count: days })
}

/**
 * What an item says, a recommendation put aside included. `now` is its
 * server's clock. One hidden for good has a kind and a name and no data left:
 * it reads without the numbers.
 */
export function problemText({ kind, data = {} }: { kind: string; data?: AttentionData }, now: string, t: TFunction): ItemText {
  switch (kind) {
    case 'server_offline': return { title: t('home.problem.serverOffline'), detail: '' }
    case 'server_unread': return { title: t('home.problem.serverUnread'), detail: '' }
    case 'alerts_failing': return { title: t('home.problem.alertsFailing'), detail: '' }
    case 'raid_degraded':
      return data.pool
        ? { title: t('home.problem.poolDegraded'), detail: data.state ? t('home.problem.poolState', { state: data.state }) : '' }
        : { title: t('home.problem.raidDegraded'), detail: '' }
    case 'disk_full': return { title: fullText(data, t), detail: '' }
    case 'share_down': return { title: data.state === 'silent' ? t('home.problem.shareSilent') : t('home.problem.shareUnmounted'), detail: '' }
    case 'container_restarting': return { title: t('home.problem.containerRestarting'), detail: '' }
    case 'container_unhealthy': return { title: t('home.problem.containerUnhealthy'), detail: '' }
    case 'container_failed': return containerFailedText(data, t)
    case 'service_failed': return { title: t('home.problem.serviceFailed'), detail: exitText(data, t) }
    case 'backup_failed': return { title: t('home.problem.backupFailed'), detail: '' }
    case 'cert_expiring': return { title: certText(data, now, t), detail: data.restart_panel ? t('home.problem.certRestart') : '' }
    default: return { title: suggestionText({ kind, count: data.count ?? 0, security: data.security ?? 0 }, t).title, detail: '' }
  }
}

/** Why a session waits. */
export function sessionText({ reason, trailing }: Pick<AttentionSession, 'reason' | 'trailing'>, t: TFunction): string {
  switch (reason) {
    case 'permission': return t('home.session.permission')
    case 'question': return t('home.session.question')
    case 'error': return t('home.session.error')
    case 'done': return trailing ? t('home.session.doneTrailing') : t('home.session.done')
    default: return t('home.session.attention')
  }
}

/** The one line about sessions nothing better than a guess is known of; '' without any. */
export function guessingText(count: number, t: TFunction): string {
  return count > 0 ? t('home.session.guessing', { count }) : ''
}

/** The one line about servers whose sessions are not known, of `total` servers; '' without any. */
export function sessionsUnreadText(count: number, total: number, t: TFunction): string {
  if (count === 0) return ''
  return total === 1 ? t('home.session.unreadHere') : t('home.session.unread', { count })
}

/**
 * What stands in place of the sessions when none that waits is known. "None"
 * is a claim about every server there is: without the list of them only the
 * attached one was asked.
 */
export function noSessionsText({ unread, coverage: { total, waiting }, list }: { unread: number } & Pick<HeadlineState, 'coverage' | 'list'>, t: TFunction): string {
  if (list === 'loading') return t('home.session.checking')
  if (unread === 0 && list === 'ready') return t('home.session.none')
  if (unread < total) return t('home.session.noneKnown')
  return waiting ? t('home.session.checking') : t('home.session.unknown')
}

function sourceText(source: string, t: TFunction): string {
  switch (source) {
    case 'containers': return t('home.source.containers')
    case 'services': return t('home.source.services')
    case 'filesystems': return t('home.source.filesystems')
    case 'raid': return t('home.source.raid')
    case 'backup': return t('home.source.backup')
    case 'certificate': return t('home.source.certificate')
    case 'updates': return t('home.source.updates')
    case 'sessions': return t('home.source.sessions')
    default: return t('home.source.other')
  }
}

/** What a server could not read, by name. */
export function sourcesText(sources: string[], t: TFunction): string {
  return [...new Set(sources.map((source) => sourceText(source, t)))].join(', ')
}

export interface SuggestionText {
  /** What to do. */
  title: string
  /** Why; '' where there is nothing to add. */
  body: string
  /** The button. */
  action: string
}

export function suggestionText({ kind, count, security }: Pick<SuggestionGroup, 'kind' | 'count' | 'security'>, t: TFunction): SuggestionText {
  switch (kind) {
    case 'no_alerts': return { title: t('home.suggestion.alerts.title'), body: t('home.suggestion.alerts.body'), action: t('home.suggestion.alerts.action') }
    case 'no_2fa': return { title: t('home.suggestion.twoFactor.title'), body: t('home.suggestion.twoFactor.body'), action: t('home.suggestion.twoFactor.action') }
    case 'no_backup': return { title: t('home.suggestion.backup.title'), body: t('home.suggestion.backup.body'), action: t('home.suggestion.backup.action') }
    case 'updates':
      return {
        title: count > 0 ? t('home.suggestion.updates.title', { count }) : t('home.suggestion.updates.titleBare'),
        body: security > 0 ? t('home.suggestion.updates.security', { count: security }) : '',
        action: t('home.suggestion.updates.action'),
      }
    case 'reboot_required': return { title: t('home.suggestion.reboot.title'), body: t('home.suggestion.reboot.body'), action: t('home.suggestion.reboot.action') }
    case 'firewall_off': return { title: t('home.suggestion.firewall.title'), body: t('home.suggestion.firewall.body'), action: t('home.suggestion.firewall.action') }
    default: return { title: t('home.problem.other'), body: '', action: t('home.suggestion.otherAction') }
  }
}

// ------------------------------------------------- the servers' answers together --

/** The order of the lines. A loop and a failing health check are one sort of trouble; a kind not known comes last. */
const ORDER = new Map([
  ['server_offline'], ['alerts_failing'], ['raid_degraded'], ['disk_full'], ['share_down'], ['container_restarting', 'container_unhealthy'],
  ['container_failed'], ['service_failed'], ['backup_failed'], ['cert_expiring'],
  ['no_alerts'], ['no_2fa'], ['no_backup'], ['updates'], ['reboot_required'], ['firewall_off'],
].flatMap((sort, rank) => sort.map((kind) => [kind, rank] as const)))

const rankOf = (kind: string) => ORDER.get(kind) ?? ORDER.size

/** One for the whole cluster, and every manager answers for it: said once, and of no server. */
const SHARED = new Set(['alerts_failing', 'no_alerts', 'no_2fa'])
const RECOMMENDED = new Set(['no_alerts', 'no_2fa', 'no_backup', 'updates', 'reboot_required', 'firewall_off'])

/** Whether what a kind says is of the whole cluster rather than of the servers that say it. */
export const isShared = (kind: string) => SHARED.has(kind)

const REASONS = ['permission', 'question', 'error', 'attention', 'done']
/** A reason not known is one to look at. */
const reasonRank = (reason: string) => REASONS.indexOf(REASONS.includes(reason) ? reason : 'attention')

export interface ItemLine {
  /** The same for the same item over every refresh. */
  key: string
  server: ServerRef
  item: AttentionItem
  /** When it began, by this browser's clock; null when no one knows. */
  began: number | null
  /** The server's clock when it said so, for problemText. */
  now: string
  /**
   * The same as other servers say it, or the other containers of `stack`,
   * where that is one line here: what is done to the line is done to all of them.
   */
  others?: ItemLine[]
  /** The stack whose containers this line is about, when several are in trouble. */
  stack?: string
}

export interface SessionLine {
  key: string
  server: ServerRef
  session: AttentionSession
  began: number | null
}

/** One recommendation, and every server it is made for. */
export interface SuggestionGroup {
  kind: string
  lines: ItemLine[]
  /** Updates, over all of them. */
  count: number
  security: number
}

export interface MutedLine {
  key: string
  server: ServerRef
  item: MutedAttention
  others?: MutedLine[]
}

/** A line as each server says it. */
export const sayings = <T extends { others?: T[] }>(line: T): T[] => [line, ...(line.others ?? [])]

/** What a line is about and where: its subject, then its servers, each once; what there is not is left out. */
export function whereText(line: ItemLine | MutedLine, showServer = true): string[] {
  const { kind, subject } = line.item
  if ('stack' in line && line.stack) return [line.stack, showServer ? line.server.name : ''].filter(Boolean)
  const servers = showServer && !isShared(kind) ? [line, ...(line.others ?? [])].map((l) => l.server.name).join(', ') : ''
  return [...new Set([subject, servers])].filter(Boolean)
}

/** A moment a server wrote; null for none and for Go's zero time, which is a real date in year 1. */
function moment(value: string): number | null {
  const ms = Date.parse(value)
  return Number.isNaN(ms) || ms <= 0 ? null : ms
}

type Ready = Extract<AttentionLoad, { phase: 'ready' }>

/** By this browser's clock: the servers' own differ, and an age told by the wrong one can be hours off. */
function beganAt(since: string, { lag }: Ready): number | null {
  const then = moment(since)
  return then === null ? null : then + lag
}

const refOf = ({ id, name }: ServerRef): ServerRef => ({ id, name })

const byKey = (a: { key: string }, b: { key: string }) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0)
const newestFirst = (a: { began: number | null }, b: { began: number | null }) => (b.began ?? 0) - (a.began ?? 0)
const byOrder = (a: ItemLine, b: ItemLine) => rankOf(a.item.kind) - rankOf(b.item.kind) || newestFirst(a, b) || byKey(a, b)

/** Where a line leads. What is the whole cluster's opens on whatever server is picked. */
export function linePath({ item, server, stack }: ItemLine): string {
  if (stack) return server.id ? hrefWithNode(`/docker/stacks/${encodeURIComponent(stack)}`, server.id) : `/docker/stacks/${encodeURIComponent(stack)}`
  return problemPath(item, isShared(item.kind) ? '' : server.id)
}

/** Lines of which several servers say one thing, made one, where the first of them stands. */
function once<T extends ItemLine | MutedLine>(lines: T[], isOne: (kind: string) => boolean): T[] {
  const first = new Map<string, T[]>()
  const kept = lines.flatMap((line) => {
    const { kind, subject } = line.item
    const thing = `${kind}/${subject}`
    const others = isOne(kind) ? first.get(thing) : undefined
    if (others) {
      others.push(line)
      return []
    }
    const own: T[] = []
    first.set(thing, own)
    return [{ line, own }]
  })
  return kept.map(({ line, own }) => (own.length > 0 ? { ...line, others: own } : line))
}

/**
 * The containers of one stack made one line, where the worst of them stands: a
 * stack that did not come up is one thing to look at, and nine lines of it
 * pushed everything else off the page.
 */
function byStack(lines: ItemLine[]): ItemLine[] {
  const first = new Map<string, ItemLine[]>()
  const kept = lines.flatMap((line) => {
    const { kind, data } = line.item
    const stack = kind.startsWith('container_') ? data?.stack : undefined
    const thing = `${line.server.id}/stack/${stack}`
    const members = stack ? first.get(thing) : undefined
    if (members) {
      members.push(line)
      return []
    }
    const own: ItemLine[] = []
    if (stack) first.set(thing, own)
    return [{ line, own, stack, thing }]
  })
  return kept.map(({ line, own, stack, thing }) => (own.length > 0 ? { ...line, key: thing, others: own, stack } : line))
}

/** What a line says: of a stack how many of its containers, else its one item's words. */
export function lineText(line: ItemLine, t: TFunction): ItemText {
  return line.stack ? { title: t('home.problem.stack', { count: sayings(line).length }), detail: '' } : problemText(line.item, line.now, t)
}

const readyLoad = (server: AttentionServer): Ready | null => (server.load?.phase === 'ready' ? server.load : null)

/** Too old to speak for now: the page was out of sight, and asks again now that it is back. */
const isStale = ({ at }: Ready, now: number) => now - at >= STALE_MS

/**
 * What a server says of now: null until it has said something, when its last
 * ask failed, and when it said so too long ago. What it said last stays
 * drawn; that there is nothing more is claimed from this alone.
 */
function currentReport(server: AttentionServer, now: number): AttentionReport | null {
  const load = readyLoad(server)
  return load && !load.refreshError && !isStale(load, now) ? load.report : null
}

function itemLines(server: AttentionServer, list: 'problems' | 'suggestions' | 'dismissed'): ItemLine[] {
  const load = readyLoad(server)
  if (!load) return []
  return load.report[list].map((item) => ({
    key: `${server.id}/${item.id}`, server: refOf(server), item, began: beganAt(item.since, load), now: load.report.now,
  }))
}

/**
 * A server the leader hears nothing from, and that did not answer this page
 * either: it is asked all the same, and one that answers is not off.
 */
function isOff({ silent, load }: AttentionServer): boolean {
  const answers = load?.phase === 'old' || (load?.phase === 'ready' && !load.refreshError)
  return silent !== undefined && !answers
}

/** Not one still joining, nor one that is off and put aside: a claim about every server does not wait for those. */
const isExpected = (server: AttentionServer) => !server.joining && !(server.silent?.dismissed && isOff(server))

function offlineLine(server: AttentionServer): ItemLine | null {
  if (!server.silent || !isOff(server)) return null
  const item: AttentionItem = { id: 'server_offline', kind: 'server_offline', subject: server.name, since: server.silent.since, level: 'problem', data: {} }
  return { key: `${server.id}/${item.id}`, server: refOf(server), item, began: moment(item.since), now: '' }
}

/** Every server's problems, worst first; of one sort, the newest first. */
export function fleetProblems(servers: AttentionServer[]): ItemLine[] {
  const lines = servers
    .flatMap((server) => {
      const offline = server.silent?.dismissed ? null : offlineLine(server)
      return [...(offline ? [offline] : []), ...itemLines(server, 'problems')]
    })
  return byStack(once(lines.sort(byOrder), isShared))
}

export interface FleetSessions {
  /** The ones only the operator can move on first. */
  waiting: SessionLine[]
  working: number
  /** Nothing better than a guess is known of their state. */
  guessing: number
  /**
   * Servers whose sessions are not known: still asked, failing, too old a
   * panel, or an account's tmux did not answer. One may be waiting on any of
   * them, so that none does is said only without them.
   */
  unread: ServerRef[]
}

/** Every server's sessions, by this browser's clock now. */
export function fleetSessions(servers: AttentionServer[], now: number): FleetSessions {
  const all: FleetSessions = { waiting: [], working: 0, guessing: 0, unread: [] }
  for (const server of servers) {
    const report = currentReport(server, now)
    if (isExpected(server) && (!report || report.unread.includes('sessions'))) all.unread.push(refOf(server))
    const load = readyLoad(server)
    if (!load) continue
    all.working += load.report.working
    all.guessing += load.report.guessing
    for (const session of load.report.sessions) {
      all.waiting.push({ key: `${server.id}/${session.id}`, server: refOf(server), session, began: beganAt(session.since, load) })
    }
  }
  all.waiting.sort((a, b) => reasonRank(a.session.reason) - reasonRank(b.session.reason) || newestFirst(a, b) || byKey(a, b))
  return all
}

/** The recommendations, one per kind however many servers make it. */
export function fleetSuggestions(servers: AttentionServer[]): SuggestionGroup[] {
  const groups = new Map<string, SuggestionGroup>()
  for (const line of servers.flatMap((server) => itemLines(server, 'suggestions'))) {
    const { kind, data } = line.item
    const group = groups.get(kind) ?? { kind, lines: [], count: 0, security: 0 }
    group.lines.push(line)
    group.count += data.count ?? 0
    group.security += data.security ?? 0
    groups.set(kind, group)
  }
  return [...groups.values()].sort((a, b) => rankOf(a.kind) - rankOf(b.kind))
}

/**
 * What was put aside, and what is hidden for good, on every server. A
 * recommendation is one line, as it was when it was put aside.
 */
export function fleetAside(servers: AttentionServer[]): { dismissed: ItemLine[]; muted: MutedLine[] } {
  const dismissed = servers.flatMap((server) => {
    const offline = server.silent?.dismissed ? offlineLine(server) : null
    return [...(offline ? [offline] : []), ...itemLines(server, 'dismissed')]
  })
  const muted = servers.flatMap((server) => (readyLoad(server)?.report.muted ?? [])
    .map((item) => ({ key: `${server.id}/${item.kind}/${item.subject}`, server: refOf(server), item })))
  const isOne = (kind: string) => isShared(kind) || RECOMMENDED.has(kind)
  return { dismissed: byStack(once(dismissed.sort(byOrder), isOne)), muted: once(muted, isOne) }
}

// ------------------------------------------------------------ server by server --

export type ServerState =
  | { kind: 'joining' }
  /** Neither the leader nor this page hears from it. aside: the operator knows. */
  | { kind: 'offline'; since: number | null; aside: boolean }
  | { kind: 'asking' }
  | { kind: 'old' }
  /** The leader hears it, and it has not answered this page. */
  | { kind: 'failed'; why: string }
  /** missing: what it could not read. last: when it answered last, once it no longer does. */
  | { kind: 'answered'; problems: number; missing: string[]; last: number | null }

/** How a server is, as far as it is known. */
export function serverState(server: AttentionServer): ServerState {
  const { load, silent } = server
  if (server.joining) return { kind: 'joining' }
  if (silent && isOff(server)) return { kind: 'offline', since: moment(silent.since), aside: silent.dismissed }
  if (!load || load.phase === 'loading') return { kind: 'asking' }
  if (load.phase === 'old') return { kind: 'old' }
  if (load.phase === 'error') return { kind: 'failed', why: load.why ?? '' }
  return {
    kind: 'answered',
    problems: load.report.problems.length,
    // The updates are not in for the first minutes of every panel start.
    missing: load.report.unread.filter((source) => source !== 'updates'),
    last: load.refreshError ? load.at : null,
  }
}

export interface ServerText {
  /** The state its mark is drawn for (NodeStatusMark); '' while there is nothing to tell apart. */
  mark: 'online' | 'suspect' | 'offline' | ''
  text: string
  /** Since when, or what is not known; '' where the text says it all. */
  detail: string
  /** All is well: nothing to point out. */
  usual?: boolean
}

/** A server's state in words; ago puts a moment of this browser's clock into some. */
export function serverText(state: ServerState, ago: (at: number) => string, t: TFunction): ServerText {
  switch (state.kind) {
    case 'joining': return { mark: '', text: t('home.server.joining'), detail: '' }
    case 'offline':
      return {
        mark: state.aside ? '' : 'offline',
        text: t('home.server.offline'),
        detail: state.since === null ? t('home.server.neverHeard') : t('home.server.lastHeard', { ago: ago(state.since) }),
      }
    case 'asking': return { mark: '', text: t('home.server.asking'), detail: '' }
    case 'old': return { mark: '', text: t('home.server.old'), detail: '' }
    case 'failed': return { mark: 'suspect', text: t('home.server.noAnswer'), detail: state.why }
    case 'answered': {
      if (state.last !== null) return { mark: 'suspect', text: t('home.server.noAnswer'), detail: t('home.server.lastAnswer', { ago: ago(state.last) }) }
      const detail = state.missing.length > 0 ? t('home.server.missing', { sources: sourcesText(state.missing, t) }) : ''
      if (state.problems > 0) return { mark: 'suspect', text: t('home.server.problems', { count: state.problems }), detail }
      return detail ? { mark: 'suspect', text: t('home.server.partly'), detail } : { mark: 'online', text: t('home.server.well'), detail: '', usual: true }
    }
  }
}

// --------------------------------------------------------------- the headline --

/** How much of the panel the problems speak for. */
export interface Coverage {
  /** The servers an answer is expected of: not one still joining, nor one that is off and put aside. */
  total: number
  /** Answered the last ask, just now, and could read everything a problem comes from. */
  checked: number
  /** Some server's answer is still on its way: its first, or a new one for one too old to count. */
  waiting: boolean
  /** Their panel is too old to say. */
  old: number
  /** Of the checked ones, those that could not read their sessions. */
  sessionsUnread: number
}

/** What a server can fail to read without missing a problem. The sessions, the other half of the page, are told of apart. */
const NO_PROBLEM_FROM = ['updates', 'sessions']

/** By this browser's clock now: what was said an hour ago speaks for no server. */
export function coverage(servers: AttentionServer[], now: number): Coverage {
  const asked = servers.filter(isExpected)
  const checked = asked.flatMap((s) => currentReport(s, now) ?? []).filter((r) => r.unread.every((source) => NO_PROBLEM_FROM.includes(source)))
  return {
    total: asked.length,
    checked: checked.length,
    waiting: asked.some(({ load }) => !load || load.phase === 'loading' || (load.phase === 'ready' && !load.refreshError && isStale(load, now))),
    old: asked.filter((s) => s.load?.phase === 'old').length,
    sessionsUnread: checked.filter((r) => r.unread.includes('sessions')).length,
  }
}

function coverageText({ total, checked, waiting, old }: Coverage, t: TFunction): string {
  if ((total > 0 && checked === total) || (waiting && checked === 0)) return ''
  if (total === 1) return old > 0 ? t('home.headline.oneOld') : t('home.headline.oneUnread')
  return t('home.headline.partial', { total, checked })
}

export interface HeadlineState {
  problems: number
  coverage: Coverage
  /**
   * The list of servers. noLeader: the panel answered that it has no leader
   * to ask. notStarted: it is a member, and its cluster did not start. One
   * server has no list to wait for: ready.
   */
  list: 'loading' | 'ready' | 'failed' | 'noLeader' | 'notStarted'
}

/**
 * The first line of the page, and under it what it does not speak for: how
 * many servers were checked where that is not all of them, and whose sessions
 * could not be read. "Nothing" is said only when every server has said so
 * itself, just now: one that is slow, failing or too old is not one without
 * problems.
 */
export function headline({ problems, coverage: of, list }: HeadlineState, t: TFunction): { title: string; note: string } {
  const checked = coverageText(of, t)
  const sessions = sessionsUnreadText(of.sessionsUnread, of.total, t)
  const together = (...notes: string[]) => notes.filter(Boolean).join(' · ')
  const note = together(checked, sessions)
  const checking = t('home.headline.checking')
  if (list === 'noLeader') return { title: t('home.headline.noLeader'), note }
  if (list === 'notStarted') return { title: t('home.headline.notStarted'), note: together(t('home.headline.othersUnchecked'), note) }
  if (problems > 0) {
    const title = t('home.headline.problems', { count: problems })
    // They are the attached server's alone.
    if (list === 'failed') return { title, note: together(t('home.headline.noList'), note) }
    // Counted before any server has answered: from what they said last, or from the leader's word on one.
    return { title, note: note || (of.waiting ? checking : '') }
  }
  if (list === 'failed') return { title: t('home.headline.noList'), note: '' }
  if (list === 'loading' || of.waiting) return { title: checking, note }
  return { title: checked || t('home.headline.clear'), note: sessions }
}
