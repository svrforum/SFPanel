import type { AttentionLoad, AttentionServer } from '@/lib/attention'
import { isSilent, sortNodes } from '@/lib/clusterNodes'
import type { AttentionItem, AttentionReport, ClusterNode, ClusterNodeMetrics } from '@/types/api'

// What is known of each server's answer while asks, answers and dismissals
// cross on the way. The page counts moments up by one: an ask is of the
// moment it was sent, the answer to something done of the moment it came, as
// it was worked out after everything the server had taken by then.

interface Entry {
  load: AttentionLoad
  /** The moment of the answer shown: one of an earlier moment is dropped. */
  moment: number
  /** Items put aside whose server has not answered yet: whatever it still lists, they are off the page. */
  leaving: readonly string[]
  /** Items seen to from here, by the time from which an answer that still lists them is believed. */
  seen: Readonly<Record<string, number>>
}

/** By server id. */
export type Answers = Readonly<Record<string, Entry>>

const NEW: Entry = { load: { phase: 'loading' }, moment: 0, leaving: [], seen: {} }

const change = (answers: Answers, server: string, to: Partial<Entry>): Answers => ({ ...answers, [server]: { ...(answers[server] ?? NEW), ...to } })

/**
 * A server is being asked. A periodic ask redraws nothing until it has its
 * answer; only a first one, or one the operator pressed for (again) after a
 * failure, shows that it is waiting.
 */
export function asking(answers: Answers, server: string, again = false): Answers {
  const was = answers[server]
  return !was || (again && was.load.phase === 'error') ? change(answers, server, { load: { phase: 'loading' } }) : answers
}

/** Two lags further apart than this are not one clock's: it was set in between. */
const CLOCK_SET_MS = 60_000

/**
 * How far a server's clock is from this one, as its answers tell. Each says
 * so with the time it took to come, and with the ten seconds a server keeps
 * one ready: the least of them is nearest. Told by the last one alone, what
 * began at one time on two servers would change places with every refresh.
 */
function lagOf(report: AttentionReport, at: number, was: AttentionLoad | undefined): number {
  const lag = at - Date.parse(report.now)
  if (Number.isNaN(lag)) return 0
  return was?.phase === 'ready' && Math.abs(lag - was.lag) < CLOCK_SET_MS ? Math.min(lag, was.lag) : lag
}

/** report null: the server's panel is older than the route. */
export function answered(answers: Answers, server: string, moment: number, report: AttentionReport | null, at: number): Answers {
  const was = answers[server]
  if (was && moment < was.moment) return answers
  return change(answers, server, { moment, load: report ? { phase: 'ready', report, at, lag: lagOf(report, at, was?.load) } : { phase: 'old' } })
}

/** A refresh that fails keeps what was last seen, and says so; a first ask that fails is an error, never nothing to say. */
export function failed(answers: Answers, server: string, moment: number, error: string, why?: string): Answers {
  const was = answers[server] ?? NEW
  if (moment < was.moment) return answers
  return change(answers, server, { load: was.load.phase === 'ready' ? { ...was.load, refreshError: error } : { phase: 'error', error, why } })
}

/** An item was put aside here: it is off the page before the server has said a word. */
export function leaving(answers: Answers, server: string, item: string): Answers {
  return change(answers, server, { leaving: [...(answers[server] ?? NEW).leaving, item] })
}

/** The server has answered to that, or would not take it: what it lists counts again. */
export function settled(answers: Answers, server: string, item: string): Answers {
  return change(answers, server, { leaving: (answers[server] ?? NEW).leaving.filter((id) => id !== item) })
}

/** How long a server keeps an answer ready: one that came sooner after a change may be from before it. */
const KEPT_MS = 10_000

/** What an item asked for was done from here, at a time of this browser's clock: the item is over, and an answer kept from before that does not bring it back. */
export function seenTo(answers: Answers, server: string, item: string, at: number): Answers {
  return change(answers, server, { seen: { ...(answers[server] ?? NEW).seen, [item]: at + KEPT_MS } })
}

/** What to draw of a server. */
export function loadOf(answers: Answers, server: string): AttentionLoad | undefined {
  const entry = answers[server]
  if (entry?.load.phase !== 'ready') return entry?.load
  const { report, at } = entry.load
  const isOver = (item: AttentionItem) => at < (entry.seen[item.id] ?? 0)
  const goes = (item: AttentionItem) => entry.leaving.includes(item.id)
  const listed = [...report.problems, ...report.suggestions]
  if (!listed.some((item) => isOver(item) || goes(item))) return entry.load
  const stays = (item: AttentionItem) => !isOver(item) && !goes(item)
  return {
    ...entry.load,
    report: {
      ...report,
      problems: report.problems.filter(stays),
      suggestions: report.suggestions.filter(stays),
      dismissed: [...report.dismissed, ...listed.filter(goes)],
    },
  }
}

/**
 * One thing at a time per server: the second is sent when the first has been
 * answered, so no answer leaves out what was pressed before it.
 */
export function createTurns() {
  const last = new Map<string, Promise<unknown>>()
  return <T>(server: string, act: () => Promise<T>): Promise<T> => {
    const turn = (last.get(server) ?? Promise.resolve()).then(act)
    // Whoever pressed hears of a refusal; the next in turn goes ahead.
    last.set(server, turn.catch(() => {}))
    return turn
  }
}

export interface FleetServer extends AttentionServer {
  /** Absent while there is no list: the attached server, asked by its id alone. */
  node?: ClusterNode
  /** Its last heartbeat's numbers, while it is online. */
  metrics?: ClusterNodeMetrics
}

/**
 * The leader's word that a server is silent. silent_since is a judgement:
 * believed at once. A status alone is not: a leader of half a minute calls
 * every server offline that has not reported to it yet, so it waits for that
 * server's own answer to this page.
 */
function silenceOf(node: ClusterNode, load: AttentionLoad | undefined, asideHere: boolean): AttentionServer['silent'] {
  if (!isSilent(node)) return undefined
  if (!node.silent_since && (!load || load.phase === 'loading')) return undefined
  return { since: node.silent_since ?? node.last_seen, dismissed: asideHere || node.silent_dismissed === true }
}

/**
 * The cluster's servers with what each has answered: managers, then agents, by
 * name. Not the leader first: it changes with every update, and the rows would
 * change places under a finger.
 */
export function fleetServers(
  nodes: ClusterNode[], metrics: ClusterNodeMetrics[], load: (id: string) => AttentionLoad | undefined, asideHere: (id: string) => boolean,
): FleetServer[] {
  const numbers = new Map(metrics.map((m) => [m.node_id, m]))
  return sortNodes(nodes, '').map((node) => {
    const answer = load(node.id)
    return {
      id: node.id,
      name: node.name,
      node,
      load: answer,
      // A dead server's last numbers stay in the leader's list.
      metrics: node.status === 'online' && !isSilent(node) ? numbers.get(node.id) : undefined,
      silent: silenceOf(node, answer, asideHere(node.id)),
      joining: node.status === 'joining',
    }
  })
}
