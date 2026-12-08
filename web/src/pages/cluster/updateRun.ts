import { useSyncExternalStore } from 'react'
import type { ClusterUpdateEvent } from '@/types/api'

// A cluster update takes minutes and its progress used to live in the
// overview page: leaving the page threw the progress away while the update
// went on. The run is kept here instead, so the page shows it again on the
// way back and the shell can say that one is under way (ClusterUpdateChip).
export interface ClusterUpdateRun {
  running: boolean
  events: ClusterUpdateEvent[]
  /** The finished run has been looked at on the overview page. */
  seen: boolean
}

let run: ClusterUpdateRun = { running: false, events: [], seen: true }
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

export function beginClusterUpdateRun() {
  set({ running: true, events: [], seen: false })
}

export function pushClusterUpdateEvent(event: ClusterUpdateEvent) {
  set({ ...run, events: [...run.events, event] })
}

export function endClusterUpdateRun() {
  set({ ...run, running: false })
}

export function markClusterUpdateSeen() {
  if (!run.running && !run.seen) set({ ...run, seen: true })
}
