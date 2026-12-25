import { describe, expect, it } from 'vitest'
import type { ClusterUpdateEvent } from '@/types/api'
import { reduceUpdateEvents } from './components/updateProgress'
import { updatingTo, type ClusterUpdateRun } from './updateRun'

const started: ClusterUpdateEvent = { overall: 'started', total_nodes: 2, target: 'v0.110.0' }
const over: ClusterUpdateEvent = { overall: 'complete', updated: 2, failed: 0 }
const at = (run: Partial<ClusterUpdateRun> & { events: ClusterUpdateEvent[] }, updating?: string) =>
  updatingTo({ running: false, seen: false, settled: false, ...run }, reduceUpdateEvents(run.events), { updating })

describe('updatingTo', () => {
  it('goes by the stream while there is one, before the release has a name too', () => {
    expect(at({ running: true, events: [] })).toBe('')
    expect(at({ running: true, events: [started] })).toBe('0.110.0')
  })

  it('goes by the leader where there is none, or where it broke off', () => {
    expect(at({ events: [], seen: true, settled: true }, '0.110.0')).toBe('0.110.0')
    expect(at({ events: [started] }, '0.110.0')).toBe('0.110.0')
    // Nor is a broken stream an update under way for good.
    expect(at({ events: [started] })).toBeNull()
  })

  // The list is pushed every five seconds: the last one before the end still
  // says that there is an update.
  it('believes the end it has heard until the leader speaks of another run', () => {
    expect(at({ events: [started, over] }, '0.110.0')).toBeNull()
    expect(at({ events: [started, over], settled: true }, '0.111.0')).toBe('0.111.0')
  })
})
