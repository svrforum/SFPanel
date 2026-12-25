import { describe, expect, it } from 'vitest'
import type { ClusterEvent, ClusterNode } from '@/types/api'
import { fromLeader, listedEvents, votersNeeded, withoutLeader, withSnapshot } from './clusterList'

const node = (id: string, over: Partial<ClusterNode> = {}): ClusterNode => ({
  id, name: id, api_address: '', grpc_address: '', kind: 'manager', role: 'voter', status: 'online', joined_at: '', last_seen: '', ...over,
})
const metric = (node_id: string, version: string) => ({ node_id, version, cpu_percent: 0, memory_percent: 0, disk_percent: 0, container_count: 0, uptime_seconds: 0, timestamp: 0 })

describe('the list after a push', () => {
  const told = fromLeader({ name: 'lab', leader_id: 'm-1', nodes: [node('m-1'), node('m-2')], metrics: [metric('m-2', '0.109.0')], latest_version: '0.110.0', updating: '0.110.0' })
  // A manager's own copy: it hears nobody, so every other server is offline there.
  const own = { enabled: true, stale: true, name: 'lab', nodes: [node('m-1', { status: 'offline' }), node('m-2')], metrics: [] }

  it('is the leader\'s, whole', () => {
    const next = withSnapshot(told, { enabled: true, stale: false, name: 'lab', leader_id: 'm-2', nodes: [node('m-2')] })
    expect(next).toEqual({
      name: 'lab', leaderId: 'm-2', nodes: [node('m-2')], metrics: [], latest: undefined, updating: undefined, events: [], leader: 'heard', statesKnown: true,
    })
  })

  it('stays what the leader last said while it is not reached', () => {
    const next = withSnapshot(told, { ...own, leader_id: 'm-1' })
    expect(next).toEqual({ ...told, leader: 'unreachable' })
  })

  it('is this manager\'s own copy when there is nothing better, and does not claim the states in it', () => {
    const next = withSnapshot(null, { ...own, leader_id: 'm-1' })
    expect([next.leader, next.statesKnown, next.nodes.map((n) => n.id)]).toEqual(['unreachable', false, ['m-1', 'm-2']])
  })

  // Two of three managers are down: the one left has no leader and hears nobody.
  it('with no leader keeps the servers and gives up their states, known ones too', () => {
    const next = withSnapshot(told, { ...own, leader_id: '', updating: '0.110.0' })
    expect([next.leader, next.statesKnown, next.leaderId, next.updating]).toEqual(['none', false, '', undefined])
    expect(next.nodes).toHaveLength(2)
    // A leader that is elected and not reached yet does not bring them back.
    expect(withSnapshot(next, { ...own, leader_id: 'm-1' }).statesKnown).toBe(false)
  })

  it('without a socket the same is learned from the status', () => {
    expect(withoutLeader(told)).toEqual({ ...told, leaderId: '', updating: undefined, leader: 'none', statesKnown: false })
    expect(withoutLeader(null)).toBeNull()
  })
})

it('a leader needs more than half of the managers that vote', () => {
  const agents = [node('a-1', { kind: 'agent', role: '' }), node('a-2', { kind: 'agent', role: '' })]
  const joining = node('m-9', { role: 'nonvoter' })
  const of = (n: number) => votersNeeded([...Array.from({ length: n }, (_, i) => node(`m-${i}`)), joining, ...agents])
  expect([1, 2, 3, 4, 5].map(of)).toEqual([
    { total: 1, need: 1 }, { total: 2, need: 2 }, { total: 3, need: 2 }, { total: 4, need: 3 }, { total: 5, need: 3 },
  ])
})

it('a server that went away is one line, though the leader notes it twice', () => {
  const event = (id: number, type: string, node_id: string): ClusterEvent => ({ id, type, node_id, timestamp: '' })
  // Newest first. b was marked offline by a leader that never heard it: no earlier note.
  const events = [
    event(7, 'node_online', 'a'), event(6, 'node_offline', 'a'), event(5, 'node_offline', 'b'), event(4, 'node_suspect', 'a'),
    event(3, 'node_online', 'a'), event(2, 'node_suspect', 'a'),
  ]
  expect(listedEvents(events).map((e) => e.id)).toEqual([7, 5, 4, 3, 2])
})
