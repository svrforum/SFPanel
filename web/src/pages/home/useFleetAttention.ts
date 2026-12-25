import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { STALE_MS } from '@/hooks/usePolledResource'
import { ATTENTION_REFRESH_MS, forEachLine, restorable, useAttentionAnswers, type AttentionActions } from '@/hooks/useServerAttention'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { api, type ApiError } from '@/lib/api'
import type { HeadlineState, ItemLine, MutedLine } from '@/lib/attention'
import { fleetServers, loadOf, type FleetServer } from '@/lib/attentionAnswers'
import type { ClusterNode, ClusterNodeMetrics } from '@/types/api'

/**
 * How many servers are asked at once. The answer is one read that the server
 * keeps ready, and one that is off must not stand in front of the others for
 * its ten seconds; but over plain HTTP a browser opens six connections to one
 * address, and the code of the page opened next needs one of them.
 */
const CONCURRENCY = 5

/**
 * How soon a list that was refused is asked for again. An election, or a
 * leader restarting for its update, is over in seconds. No sooner: for five
 * seconds after a read that failed the panel refuses without asking the leader.
 */
const LEADER_RETRY_MS = 5_000

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

interface List {
  nodes: ClusterNode[]
  metrics: ClusterNodeMetrics[]
  /** The moment it was asked at, by the count the answers are ordered by. */
  asked: number
  /** When it came, by this browser's clock. */
  at: number
}

interface ListFailure {
  message: string
  /** When, by this browser's clock. */
  at: number
  /** A 503 of the panel's own: it has no leader, or one read to it failed. */
  refused: boolean
}

/** The servers there is something to ask: one that is joining answers for no one yet. */
const idsOf = (nodes: ClusterNode[]) => nodes.filter((n) => n.status !== 'joining').map((n) => n.id)

export interface FleetAttention extends AttentionActions {
  /** Managers, then agents, by name. The attached one alone, unnamed, while there is no list. */
  servers: FleetServer[]
  /** Date.now(), moved on while the page is in sight and at once when it is back: what an answer's age is told by. */
  now: number
  list: HeadlineState['list']
  /** Why the last read of the list failed; an earlier one stays drawn beside it. */
  listError: string | null
  /** When the numbers beside the servers came; null before any have. */
  listAt: number | null
  refresh: () => void
  retry: (id: string) => void
}

/**
 * What every server of the cluster says needs the operator, each asked
 * itself: a few at a time, each answer drawn as it lands, again every 30 s
 * while the page is in sight. A server the leader calls off is asked too:
 * its word is thirty seconds old, and right after a change of leader older.
 *
 * Every call names its server, the attached one by its own id. Without a name
 * the client asks the server picked last, and every line would be that one's.
 */
export function useFleetAttention(): FleetAttention {
  const { localId, nodes: shell, nodesError } = useServerScope()
  const { answers, now, ask, moment, dismissItem, hideItem, restoreItem, seeToItem } = useAttentionAnswers(CONCURRENCY)
  const [read, setRead] = useState<List | null>(null)
  const [lastFailure, setLastFailure] = useState<ListFailure | null>(null)
  // One from before the page was out of sight says nothing of now.
  const failure = lastFailure && now - lastFailure.at < STALE_MS ? lastFailure : null
  // Servers whose silence was put aside here: until when a list can still say
  // otherwise, Infinity while the leader has not answered.
  const [offAside, setOffAside] = useState<Record<string, number>>({})

  // The last list there was, this page's or the shell's. An empty one says
  // nothing about who is in the cluster.
  const nodes = read?.nodes.length ? read.nodes : shell.length ? shell : null
  const ids = useMemo(() => (nodes ? idsOf(nodes) : localId ? [localId] : []), [nodes, localId])
  const known = useRef(ids)
  useEffect(() => { known.current = ids }, [ids])

  const newest = useRef(0)
  /** The ids it lists; null when it could not be read. */
  const loadList = useCallback(async (): Promise<string[] | null> => {
    const asked = moment()
    // A read overtaken by a later one says nothing any more.
    const overtaken = () => {
      if (asked < newest.current) return true
      newest.current = asked
      return false
    }
    try {
      const data = await api.getClusterOverview()
      if (!overtaken()) {
        setRead({ nodes: data.nodes ?? [], metrics: data.metrics ?? [], asked, at: Date.now() })
        setLastFailure(null)
      }
      return idsOf(data.nodes ?? [])
    } catch (err) {
      const { status, code } = err as ApiError
      // A 503 of the panel's own, which has a code. One without is a proxy's page.
      if (!overtaken()) setLastFailure({ message: message(err), at: Date.now(), refused: status === 503 && code !== undefined })
      return null
    }
  }, [moment])

  const refresh = useCallback(() => {
    const round = new Set<string>()
    const askOnce = (some: string[]) => {
      const next = some.filter((id) => !round.has(id))
      for (const id of next) round.add(id)
      ask(next.map((id) => ({ id, node: id })))
    }
    // Those already known do not wait for the list: a manager that cannot
    // reach the leader takes five seconds to say so.
    askOnce(known.current)
    void loadList().then((listed) => askOnce(listed ?? known.current))
  }, [ask, loadList])
  useVisibleInterval(refresh, ATTENTION_REFRESH_MS)

  // A list that comes after a refusal can name servers no one has asked yet:
  // without one there was the attached server alone. Out of sight nothing is
  // asked; the page asks again when it is back.
  useEffect(() => {
    if (!lastFailure?.refused) return
    const timer = setTimeout(() => {
      if (!document.hidden) void loadList().then((listed) => ask((listed ?? []).map((id) => ({ id, node: id }))))
    }, LEADER_RETRY_MS)
    return () => clearTimeout(timer)
  }, [lastFailure, loadList, ask])

  // The leader keeps this one: the server itself cannot be told.
  const dismissOff = useCallback(async (id: string) => {
    setOffAside((prev) => ({ ...prev, [id]: Infinity }))
    let until = 0
    try {
      await api.dismissOffline(id)
      until = moment()
    } finally {
      setOffAside((prev) => ({ ...prev, [id]: until }))
    }
  }, [moment])

  const servers = useMemo<FleetServer[]>(() => {
    const load = (id: string) => loadOf(answers, id)
    if (!nodes) return localId ? [{ id: localId, name: '', load: load(localId) }] : []
    return fleetServers(nodes, read?.metrics ?? [], load, (id) => (offAside[id] ?? 0) > (read?.asked ?? 0))
  }, [nodes, read, localId, answers, offAside])

  const retry = useCallback((id: string) => ask([{ id, node: id, again: true }]), [ask])
  const dismiss = useCallback((lines: ItemLine[]) => forEachLine(lines, ({ server: { id }, item }) => (
    item.kind === 'server_offline' ? dismissOff(id) : dismissItem({ id, node: id }, item.id)
  )), [dismissItem, dismissOff])
  const hide = useCallback((line: ItemLine) => forEachLine([line], ({ server: { id }, item }) => hideItem({ id, node: id }, item.id)), [hideItem])
  const restore = useCallback((line: ItemLine | MutedLine) => forEachLine<ItemLine | MutedLine>([line], async (one) => {
    const { id } = one.server
    if (one.item.kind !== 'server_offline') return restoreItem({ id, node: id }, restorable(one))
    await api.restoreOffline(id)
    setOffAside((prev) => ({ ...prev, [id]: 0 }))
    await loadList()
  }), [restoreItem, loadList])
  const seeTo = useCallback((line: ItemLine, act: (node?: string) => Promise<unknown>) => (
    forEachLine([line], ({ server: { id }, item }) => seeToItem({ id, node: id }, item.id, act))
  ), [seeToItem])

  return {
    servers,
    now,
    // The shell's list is read from the same leader. While that one comes, a
    // refusal here is one read that failed: "no alerts are sent" needs both.
    list: failure?.refused && nodesError ? 'noLeader' : nodes ? 'ready' : failure ? 'failed' : 'loading',
    listError: failure?.message ?? null,
    listAt: read?.at ?? null,
    refresh, retry, dismiss, hide, restore, seeTo,
  }
}
