import { describe, it, expect } from 'vitest'
import containerTrouble from '../../../internal/monitor/testdata/container_trouble.json'
import { containerHealth, containerNeedsAttention, exitCode, needsAttention, compareForSummary, type ContainerHealth } from './containerState'

describe('containerHealth', () => {
  it('separates a crash from a deliberate stop', () => {
    // The distinction the dashboard could not make: both were "stopped".
    expect(containerHealth('exited', 'Exited (0) 3 weeks ago')).toBe('stopped')
    expect(containerHealth('exited', 'Exited (2) 6 days ago')).toBe('crashed')
    expect(containerHealth('exited', 'Exited (137) 1 hour ago')).toBe('crashed')
  })

  it('reads the healthcheck suffix on a running container', () => {
    expect(containerHealth('running', 'Up 2 hours')).toBe('running')
    expect(containerHealth('running', 'Up 2 hours (unhealthy)')).toBe('unhealthy')
    // Still booting is not yet a failure.
    expect(containerHealth('running', 'Up 5 seconds (health: starting)')).toBe('running')
  })

  it('calls a restart loop what it is', () => {
    expect(containerHealth('restarting', 'Restarting (1) 3 seconds ago')).toBe('restarting')
  })

  it('does not invent a crash when the status is missing', () => {
    // A missing Status must not read as a non-zero exit.
    expect(containerHealth('exited')).toBe('stopped')
    expect(containerHealth('exited', '')).toBe('stopped')
    expect(containerHealth('created', 'Created')).toBe('stopped')
  })
})

// One table for both languages: the server judges containers by it for the
// home and the alerts, and the lists here count by it.
describe('containerNeedsAttention', () => {
  const HEALTH: Record<string, ContainerHealth> = { failed: 'crashed', restarting: 'restarting', unhealthy: 'unhealthy' }

  it.each(containerTrouble)('$state, "$status", stop requested $stop_requested, start failed $start_failed: "$trouble"', ({ state, status, stop_requested, start_failed, trouble }) => {
    expect(containerNeedsAttention(state, status, stop_requested, start_failed)).toBe(trouble !== '')
    // A dead container is told by its state: it has no code to be crashed by.
    if (trouble && state !== 'dead') expect(containerHealth(state, status, stop_requested, start_failed)).toBe(HEALTH[trouble])
  })

  it('counts a non-zero exit from a server that does not say who ended it', () => {
    expect(containerHealth('exited', 'Exited (143) 1 minute ago')).toBe('crashed')
    expect(containerNeedsAttention('exited', 'Exited (143) 1 minute ago')).toBe(true)
  })
})

describe('exitCode', () => {
  it('reads the code and nothing else', () => {
    expect(exitCode('Exited (137) 1 hour ago')).toBe(137)
    expect(exitCode('Up 2 hours')).toBeNull()
    // "Restarting (1)" is a restart count, not an exit code.
    expect(exitCode('Restarting (1) 3 seconds ago')).toBeNull()
  })
})

describe('compareForSummary', () => {
  it('puts trouble first, then the busiest', () => {
    const rows = [
      { name: 'idle', health: 'running' as const, cpu: 0.1 },
      { name: 'busy', health: 'running' as const, cpu: 40 },
      { name: 'crashed', health: 'crashed' as const, cpu: null },
      { name: 'nosample', health: 'running' as const, cpu: null },
    ]
    const order = [...rows].sort(compareForSummary).map((r) => r.name)
    expect(order).toEqual(['crashed', 'busy', 'idle', 'nosample'])
  })

  it('treats a missing sample as unknown, not as zero', () => {
    expect(needsAttention('running')).toBe(false)
    expect(needsAttention('unhealthy')).toBe(true)
    expect(compareForSummary({ health: 'running', cpu: null }, { health: 'running', cpu: 0 })).toBeGreaterThan(0)
  })
})
