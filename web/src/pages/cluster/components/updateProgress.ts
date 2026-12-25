import type { ClusterUpdateEvent } from '@/types/api'

/** Where a server stands in an update: on its way, or how it ended. */
export type UpdateStepName = 'updating' | 'waiting' | 'transfer' | 'skipped' | 'current' | 'done' | 'failed'

export interface UpdateStep {
  id: string
  name: string
  step: UpdateStepName
  /** Why it failed, and what about it (updateWords). An older leader has only the message. */
  code?: string
  detail?: string
  message: string
}

export interface UpdateRunState {
  /** Absent until the leader has said how the run ended. */
  verdict?: 'complete' | 'stopped'
  target?: string
  total: number
  done: number
  failed: number
  /** Why it stopped, and the servers it stopped at. */
  stop?: { code?: string; nodes: string[]; message: string }
  leaderRestarting: boolean
  nodes: UpdateStep[] // in the order first seen
}

/** An older leader reports a server done as "complete" and one slow to restart as "warning". */
const STEPS: Record<string, UpdateStepName> = {
  updating: 'updating', waiting: 'waiting', warning: 'waiting', transfer: 'transfer', skipped: 'skipped', online: 'done', complete: 'done', error: 'failed',
}

/**
 * Folds the cluster-update stream into where each server and the run stand. A
 * server counts as done only once it was asked to update and came back. The
 * leader also lists those it skipped and those that needed nothing, which it
 * calls online like one that has come back: total_nodes leaves them out too.
 */
export function reduceUpdateEvents(events: ClusterUpdateEvent[]): UpdateRunState {
  const s: UpdateRunState = { total: 0, done: 0, failed: 0, leaderRestarting: false, nodes: [] }
  const byId = new Map<string, UpdateStep>()
  const asked = new Set<string>()
  const back = new Set<string>()
  let reported: { updated?: number; failed?: number } | undefined

  for (const e of events) {
    if (e.overall === 'started') {
      s.total = e.total_nodes ?? 0
      s.target = e.target?.replace(/^v/, '')
      continue
    }
    if (e.overall) {
      s.verdict = e.overall === 'complete' ? 'complete' : 'stopped'
      // The run's own verdict outranks a count read off the steps.
      reported = { updated: e.updated, failed: e.failed }
      if (e.overall === 'error') s.stop = { code: e.code, nodes: e.nodes ?? [], message: e.message ?? '' }
      if (e.leader_restarting) s.leaderRestarting = true
      continue
    }
    const step = STEPS[e.step ?? '']
    if (!e.node_id || !step) continue
    if (step === 'updating') asked.add(e.node_id)
    if (step === 'done') back.add(e.node_id)
    const current = step === 'done' && (e.code === 'current' || !asked.has(e.node_id))
    const entry: UpdateStep = {
      id: e.node_id, name: e.node_name || e.node_id, step: current ? 'current' : step, code: e.code, detail: e.detail, message: e.message ?? '',
    }
    const seen = byId.get(e.node_id)
    if (seen) Object.assign(seen, entry)
    else {
      byId.set(e.node_id, entry)
      s.nodes.push(entry)
    }
  }

  s.done = reported?.updated ?? [...back].filter((id) => asked.has(id)).length
  s.failed = reported?.failed ?? s.nodes.filter((n) => n.step === 'failed').length
  return s
}

/** Where a server's row has it in the update; 'turn' is one that waits for its turn. */
export type RowStep = { step: 'turn' } | UpdateStep

/**
 * What the update has to say in one server's row; undefined leaves the row its
 * version. `behind`: the list still has it on a version below the update's.
 * While it runs, whatever there is. Once it is over: why this one failed, and
 * that one is done whose next heartbeat has yet to say so.
 */
export function rowStep(run: UpdateRunState, running: boolean, id: string, behind: boolean): RowStep | undefined {
  const at = run.nodes.find((n) => n.id === id)
  if (at?.step === 'done') return behind ? at : undefined
  if (running) return at ?? (behind && run.target ? { step: 'turn' } : undefined)
  if (at?.step === 'failed') return at
  // The leader goes last: it says that it is done, and restarts.
  return at?.step === 'updating' && run.leaderRestarting && behind ? { ...at, step: 'waiting' } : undefined
}
