import { describe, expect, it } from 'vitest'
import type { ClusterUpdateEvent } from '@/types/api'
import { reduceUpdateEvents, rowStep } from './updateProgress'

// The events update_run.go sends, in the order it sends them. The old
// progress card counted skipped and already-current nodes as done (3 / 3 with
// the leader still updating) and never said why a run stopped.
const started = (total: number, target: string): ClusterUpdateEvent =>
  ({ overall: 'started', mode: 'rolling', total_nodes: total, waves: 1, target })
const step = (name: string, s: string, over: Partial<ClusterUpdateEvent> = {}): ClusterUpdateEvent =>
  ({ node_id: `id-${name}`, node_name: name, step: s, ...over })
const skipped = (name: string) => step(name, 'skipped', { message: 'Node is offline' })
const alreadyOn = (name: string) => step(name, 'online', { code: 'current', message: 'Already on v0.80.0' })
const updating = (name: string) => step(name, 'updating', { message: 'Starting update...' })
const online = (name: string) => step(name, 'online', { message: 'Back on v0.80.0' })

const firstWave = [
  started(3, 'v0.80.0'),
  skipped('agent-03'),
  alreadyOn('agent-04'),
  { wave: 1, waves: 1, nodes: ['agent-01', 'agent-02'] },
  updating('agent-01'),
  updating('agent-02'),
]

describe('reduceUpdateEvents', () => {
  it('counts only the nodes it asked to update', () => {
    const s = reduceUpdateEvents(firstWave)
    expect([s.done, s.total, s.target, s.verdict]).toEqual([0, 3, '0.80.0', undefined])
    // One that needed nothing is not one that came back.
    expect(s.nodes.map((n) => [n.name, n.step])).toEqual([
      ['agent-03', 'skipped'],
      ['agent-04', 'current'],
      ['agent-01', 'updating'],
      ['agent-02', 'updating'],
    ])
    const later = reduceUpdateEvents([...firstWave, online('agent-01')])
    expect([later.done, later.nodes[2].step]).toEqual([1, 'done'])
  })

  // Asked, it said that it was up to date: done, and nothing was done to it.
  it('counts a node that turned out to be current when asked', () => {
    const s = reduceUpdateEvents([...firstWave, alreadyOn('agent-01')])
    expect([s.done, s.nodes[2].step]).toEqual([1, 'current'])
  })

  it('keeps why a node failed and why the run stopped', () => {
    const s = reduceUpdateEvents([
      ...firstWave,
      online('agent-01'),
      step('agent-02', 'error', { code: 'rolled_back', detail: '0.79.4', message: 'Update failed: it answers on v0.79.4' }),
      { overall: 'error', code: 'wave', nodes: ['agent-02'], message: 'Wave 1 of 1 failed (agent-02)', updated: 1, failed: 1 },
    ])
    expect([s.verdict, s.stop, s.done, s.failed]).toEqual(['stopped', { code: 'wave', nodes: ['agent-02'], message: 'Wave 1 of 1 failed (agent-02)' }, 1, 1])
    expect(s.nodes[3]).toMatchObject({ step: 'failed', code: 'rolled_back', detail: '0.79.4' })
  })

  it('stops before anything started when the release cannot be looked up', () => {
    const s = reduceUpdateEvents([{ overall: 'error', code: 'lookup', message: 'Could not look up the latest release: rate limited' }])
    expect([s.verdict, s.stop?.code, s.total, s.nodes]).toEqual(['stopped', 'lookup', 0, []])
  })

  it('notes a leader restarting', () => {
    const s = reduceUpdateEvents([
      ...firstWave,
      online('agent-01'),
      online('agent-02'),
      updating('node-a'),
      { overall: 'complete', updated: 3, failed: 0, leader_restarting: true },
    ])
    expect([s.verdict, s.leaderRestarting, s.done, s.failed]).toEqual(['complete', true, 3, 0])
    expect(reduceUpdateEvents(firstWave).leaderRestarting).toBe(false)
  })

  it('reads an older leader, which has no codes and its own step names', () => {
    const s = reduceUpdateEvents([
      { overall: 'started', mode: 'rolling', total_nodes: 2 },
      step('node-a', 'online', { message: 'Already on v0.80.0' }),
      step('node-b', 'updating'),
      step('node-b', 'complete', { message: 'Update triggered' }),
      step('node-c', 'updating'),
      step('node-c', 'error', { message: 'Update failed: refused' }),
    ])
    expect([s.done, s.failed, s.total, s.target]).toEqual([1, 1, 2, undefined])
    expect(s.nodes.map((n) => n.step)).toEqual(['current', 'done', 'failed'])
    expect(s.nodes[2]).toMatchObject({ code: undefined, message: 'Update failed: refused' })
  })
})

describe('rowStep', () => {
  const failed = step('agent-02', 'error', { code: 'not_back' })
  const at = (events: ClusterUpdateEvent[], running: boolean, name: string, behind = true) =>
    rowStep(reduceUpdateEvents(events), running, `id-${name}`, behind)?.step

  it('says while it runs where each server stands', () => {
    expect(at(firstWave, true, 'agent-01')).toBe('updating')
    expect(at(firstWave, true, 'agent-03')).toBe('skipped')
    expect(at(firstWave, true, 'agent-04', false)).toBe('current')
    // Behind and not come to yet.
    expect(at(firstWave, true, 'node-b')).toBe('turn')
    // Neither behind nor mentioned, and before the leader has named the release.
    expect(at(firstWave, true, 'node-c', false)).toBeUndefined()
    expect(at([], true, 'node-b')).toBeUndefined()
  })

  it('leaves a server that is back its version, once its heartbeat has brought it', () => {
    expect(at([...firstWave, online('agent-01')], true, 'agent-01')).toBe('done')
    expect(at([...firstWave, online('agent-01')], true, 'agent-01', false)).toBeUndefined()
  })

  it('keeps after the end only why one failed', () => {
    const stopped = [...firstWave, failed, { overall: 'error' as const, code: 'wave', updated: 1, failed: 1 }]
    expect(at(stopped, false, 'agent-02')).toBe('failed')
    expect(at(stopped, false, 'agent-03')).toBeUndefined()
    // Not come to: it is simply behind, and no longer waiting for anything.
    expect(at(stopped, false, 'node-b')).toBeUndefined()
  })

  it('says of the leader that it is restarting, after it has ended the run', () => {
    const over = [...firstWave, updating('node-a'), { overall: 'complete' as const, leader_restarting: true }]
    expect(at(over, false, 'node-a')).toBe('waiting')
    expect(at(over, false, 'node-a', false)).toBeUndefined()
  })
})
