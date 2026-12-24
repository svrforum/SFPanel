import type { Metrics } from '@/types/api'

export interface NetRate {
  sent: number
  recv: number
}

/** Bytes a second between two samples. Reconnection gaps and counter resets are not measurements of the current speed: null. */
export function netRate(prev: Metrics | null, next: Metrics): NetRate | null {
  const seconds = prev ? (next.timestamp - prev.timestamp) / 1000 : 0
  if (!prev || seconds <= 0 || seconds > 15 || next.net_bytes_sent < prev.net_bytes_sent || next.net_bytes_recv < prev.net_bytes_recv) return null
  return { sent: (next.net_bytes_sent - prev.net_bytes_sent) / seconds, recv: (next.net_bytes_recv - prev.net_bytes_recv) / seconds }
}
