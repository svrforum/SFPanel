import type { ClusterEvent, ClusterNode, ClusterNodeMetrics, ClusterOverview } from '@/types/api'
import { isAgent, settleNodes } from '@/lib/clusterNodes'

/** What /ws/cluster/overview pushes every five seconds: the leader's overview and which server this is. */
export interface ClusterSnapshot extends Partial<ClusterOverview> {
  enabled: boolean
  local_id?: string
  is_leader?: boolean
  /** This manager got no answer from the leader: what it sends is its own copy. */
  stale?: boolean
}

export interface ClusterList {
  name: string
  leaderId: string
  nodes: ClusterNode[]
  metrics: ClusterNodeMetrics[]
  /** The newest release the leader knows of. */
  latest?: string
  /** The release the leader is bringing the cluster to, while it is. */
  updating?: string
  events: ClusterEvent[]
  /** Whether the leader answered: it did, it did not, or there is none to ask. */
  leader: 'heard' | 'unreachable' | 'none'
  /**
   * Whether the servers' states are the leader's word. Nobody else hears them:
   * a manager's own copy says who is in the cluster, not how they are.
   */
  statesKnown: boolean
}

export function fromLeader(o: Partial<ClusterOverview>): ClusterList {
  return {
    name: o.name ?? '',
    leaderId: o.leader_id ?? '',
    nodes: settleNodes(o).nodes ?? [],
    metrics: o.metrics ?? [],
    latest: o.latest_version,
    updating: o.updating,
    events: o.events ?? [],
    leader: 'heard',
    statesKnown: true,
  }
}

/** The list after a push. The page keeps nothing of the one before, but for a leader that was not reached. */
export function withSnapshot(prev: ClusterList | null, snap: ClusterSnapshot): ClusterList {
  const next = fromLeader(snap)
  if (!snap.stale) return next
  // What the leader last said is more than this copy has.
  if (next.leaderId && prev?.statesKnown) return { ...prev, leader: 'unreachable' }
  return { ...next, updating: undefined, leader: next.leaderId ? 'unreachable' : 'none', statesKnown: false }
}

/** The same list once it is known that nobody leads: who is in the cluster still stands. */
export function withoutLeader(prev: ClusterList | null): ClusterList | null {
  return prev && { ...prev, leaderId: '', updating: undefined, leader: 'none', statesKnown: false }
}

/** How many managers vote, and how many of them must be up for one to lead. */
export function votersNeeded(nodes: ClusterNode[]): { total: number; need: number } {
  const total = nodes.filter((n) => !isAgent(n) && n.role === 'voter').length
  return { total, need: Math.floor(total / 2) + 1 }
}

/**
 * The events as one line for each thing that happened. A server that goes away
 * is noted twice, at three minutes and at six; the first of the two is when it
 * was noticed.
 */
export function listedEvents(events: ClusterEvent[]): ClusterEvent[] {
  return events.filter((e, i) => {
    if (e.type !== 'node_offline') return true
    return events.slice(i + 1).find((older) => older.node_id === e.node_id)?.type !== 'node_suspect'
  })
}
