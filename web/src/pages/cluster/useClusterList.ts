import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { useWebSocket } from '@/hooks/useWebSocket'
import { api } from '@/lib/api'
import { fromLeader, withoutLeader, withSnapshot, type ClusterList, type ClusterSnapshot } from './clusterList'

/** How often the list is read while nothing is pushed: a proxy that lets no socket through. */
const READ_MS = 15_000
/** A push is due every five seconds; two missed and the page reads for itself. */
const PUSH_FRESH_MS = 12_000

/**
 * The cluster's servers, their versions and what happened last: pushed over
 * the overview's socket, which still has a list when no manager leads, and
 * read once at the start and whenever the pushes stop.
 */
export function useClusterList() {
  const { nodes: shell, status } = useServerScope()
  const [list, setList] = useState<ClusterList | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [asking, setAsking] = useState(true)
  // Until an answer comes, the servers the shell knows: it has read them for the menu.
  const known = useMemo(
    () => list ?? (shell.length > 0 ? fromLeader({ name: status?.name, leader_id: status?.leader_id, nodes: shell }) : null),
    [list, shell, status],
  )
  const last = useRef(known)
  useEffect(() => { last.current = known }, [known])
  const pushedAt = useRef(0)
  const asked = useRef(0)
  const answered = useRef(0)

  const read = useCallback(async ({ quiet = false } = {}) => {
    const ask = ++asked.current
    const at = Date.now()
    // An answer that a later one overtook says nothing any more.
    const overtaken = () => {
      if (ask < answered.current) return true
      answered.current = ask
      return false
    }
    try {
      const overview = await api.getClusterOverview()
      if (overtaken()) return
      setList(fromLeader(overview))
      setError(null)
    } catch (err) {
      if (quiet) return
      // Every manager can say whether there is a leader, if only one can say how the servers are.
      const state = await api.getClusterStatus().catch(() => null)
      if (pushedAt.current > at || overtaken()) return
      setError(err instanceof Error ? err.message : String(err))
      if (state?.enabled && !state.leader_id) setList(withoutLeader(last.current))
    } finally {
      if (ask === asked.current) setAsking(false)
    }
  }, [])

  // local: every manager is pushed the same list, so another one's is not worth a relay.
  useWebSocket<ClusterSnapshot>({
    url: '/ws/cluster/overview', local: true,
    onMessage: (snap) => {
      if (!snap?.enabled) return
      pushedAt.current = Date.now()
      setList((prev) => withSnapshot(prev, snap))
      setError(null)
      setAsking(false)
    },
  })

  useVisibleInterval(() => { if (Date.now() - pushedAt.current > PUSH_FRESH_MS) void read() }, READ_MS)

  const retry = useCallback(() => {
    setAsking(true)
    void read()
  }, [read])

  return {
    /** null until there is a list of any kind. */
    list: known,
    /** The versions have been read: until then none is said to be missing. */
    complete: list !== null,
    /** Why the last read failed, while nothing newer has come. */
    error,
    asking,
    read,
    retry,
  }
}
