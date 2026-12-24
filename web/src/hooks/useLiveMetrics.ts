import { useCallback, useRef, useState } from 'react'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { useWebSocket } from '@/hooks/useWebSocket'
import { netRate, type NetRate } from '@/lib/netRate'
import type { DashboardOverview, Metrics } from '@/types/api'

/** The panel sends numbers every two seconds: silent for this long, they are not the present ones. */
const FRESH_MS = 15_000

export interface LiveMetrics {
  /** The newest numbers there are: the socket's, or the overview's until it has sent any. */
  metrics: Metrics | undefined
  /** When they came, by this browser's clock. */
  at: number | null | undefined
  rate: NetRate | null
  connected: boolean
  /** Connected, and something came in the last 15 seconds. */
  fresh: boolean
  /** Date.now(), moved on every 5 s. */
  clock: number
}

/** The CPU, memory, disk and network numbers of the server on screen, as they change. */
export function useLiveMetrics(overview: { data?: DashboardOverview; updatedAt: number | null }): LiveMetrics {
  const [live, setLive] = useState<{ data: Metrics; at: number } | null>(null)
  const [clock, setClock] = useState(() => Date.now())
  const tick = useCallback(() => setClock(Date.now()), [])
  useVisibleInterval(tick, 5000)
  const [rate, setRate] = useState<NetRate | null>(null)
  const last = useRef<Metrics | null>(null)
  const onMessage = useCallback((data: Metrics) => {
    setLive({ data, at: Date.now() })
    setRate(netRate(last.current, data))
    last.current = data
  }, [])
  const { connected } = useWebSocket({ url: '/ws/metrics', onMessage })

  const first = overview.data?.metrics
  const newer = live !== null && (!first || live.data.timestamp >= first.timestamp)
  return {
    metrics: newer ? live.data : first,
    at: newer ? live.at : overview.updatedAt,
    rate,
    connected,
    fresh: connected && live !== null && clock - live.at < FRESH_MS,
    clock,
  }
}
