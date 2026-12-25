import { useSyncExternalStore } from 'react'
import type { ClusterUpdateEvent } from '@/types/api'
import type { ClusterList } from './clusterList'
import type { UpdateRunState } from './components/updateProgress'

// A cluster update takes minutes, and whoever started it goes on to other
// pages meanwhile. What the leader sends is kept here instead of in a page, so
// that the server list has it on the way back and the shell can say from
// anywhere that an update is under way (ClusterUpdateChip).
export interface ClusterUpdateRun {
  /** The leader's stream is open. It can close before the run is over: this manager restarts too. */
  running: boolean
  events: ClusterUpdateEvent[]
  /** Its end has been looked at on the server list. */
  seen: boolean
  /** The leader's list has said since that no update is under way: one it speaks of later is another. */
  settled: boolean
}

const NONE: ClusterUpdateRun = { running: false, events: [], seen: true, settled: true }

let run = NONE
const listeners = new Set<() => void>()

function set(next: ClusterUpdateRun) {
  run = next
  for (const listener of listeners) listener()
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

export function useClusterUpdateRun(): ClusterUpdateRun {
  return useSyncExternalStore(subscribe, () => run)
}

/**
 * The release an update under way is to: by the leader's stream to this
 * browser ('' until it has named one), or by the leader's own list, which
 * every browser gets. null when there is none. After an end this browser has
 * heard, the list may be a few seconds behind it.
 */
export function updatingTo(run: ClusterUpdateRun, progress: UpdateRunState, list: Pick<ClusterList, 'updating'>): string | null {
  if (run.running) return progress.target ?? ''
  if (list.updating && (run.settled || !progress.verdict)) return list.updating
  return null
}

export function beginClusterUpdateRun() {
  set({ running: true, events: [], seen: false, settled: false })
}

export function pushClusterUpdateEvent(event: ClusterUpdateEvent) {
  set({ ...run, events: [...run.events, event] })
}

export function endClusterUpdateRun() {
  set({ ...run, running: false })
}

/** Nothing started, or its end has been read and closed. */
export function clearClusterUpdateRun() {
  set(NONE)
}

export function markClusterUpdateSeen() {
  if (!run.running && !run.seen) set({ ...run, seen: true })
}

export function settleClusterUpdateRun() {
  if (!run.running && !run.settled) set({ ...run, settled: true })
}
