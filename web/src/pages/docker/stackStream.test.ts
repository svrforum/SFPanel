import { describe, it, expect } from 'vitest'
import { runStackStream, runEach, type StackStreamEvent, servicesDown } from './stackStream'

// A stream that answers the way the server does: every event, then a normal end.
const stream = (events: StackStreamEvent[]) =>
  async (onEvent: (event: StackStreamEvent) => void) => { for (const e of events) onEvent(e) }

describe('runStackStream', () => {
  it('rejects with the error line when the stream reported a failure and then ended normally', async () => {
    const seen: string[] = []
    const run = runStackStream(
      stream([
        { phase: 'pull', line: 'pulling web' },
        { phase: 'error', line: 'Bind for 0.0.0.0:80 failed: port is already allocated' },
      ]),
      (e) => seen.push(e.line),
    )
    await expect(run).rejects.toThrow('Bind for 0.0.0.0:80 failed: port is already allocated')
    // The dialog still gets every line, the failure included.
    expect(seen).toEqual(['pulling web', 'Bind for 0.0.0.0:80 failed: port is already allocated'])
  })

  it('reports the last failure when there were several', async () => {
    await expect(runStackStream(stream([
      { phase: 'error', line: 'first' },
      { phase: 'error', line: 'second' },
    ]), () => {})).rejects.toThrow('second')
  })

  it('resolves when the stream completed', async () => {
    await expect(runStackStream(stream([
      { phase: 'up', line: 'starting web' },
      { phase: 'complete', line: 'Deployment completed' },
    ]), () => {})).resolves.toBeUndefined()
  })

  // Another server's deploy relayed through this one: the relay was cut at its
  // limit, and the page said "Started".
  it('rejects when the stream ended without saying it was complete', async () => {
    await expect(runStackStream(stream([{ phase: 'up', line: 'pulling web' }]), () => {})).rejects.toThrow()
  })

  it('passes a request failure through unchanged', async () => {
    await expect(runStackStream(async () => { throw new Error('Deploy failed') }, () => {}))
      .rejects.toThrow('Deploy failed')
  })
})

describe('runEach', () => {
  it('goes on past a failure and returns the items that failed', async () => {
    const done: string[] = []
    const failed = await runEach(['a', 'b', 'c'], async (id) => {
      if (id === 'b') throw new Error('no such container')
      done.push(id)
    })
    expect(done).toEqual(['a', 'c'])
    expect(failed).toEqual(['b'])
  })

  it('returns nothing when every item succeeded', async () => {
    expect(await runEach(['a', 'b'], async () => {})).toEqual([])
  })
})

describe('servicesDown', () => {
  const svc = (name: string, state: string, status: string, over = {}) => ({ name, container_id: `${name}-id`, image: '', state, status, ports: '', ...over })
  it('names what ended with a code or starts over, and nothing else', () => {
    expect(servicesDown([
      svc('web', 'running', 'Up 8 seconds'),
      svc('slow', 'running', 'Up 8 seconds (unhealthy)'),
      svc('job', 'exited', 'Exited (0) 3 seconds ago'),
      svc('db', 'exited', 'Exited (1) 3 seconds ago'),
      svc('loop', 'restarting', 'Restarting (1) 1 second ago'),
      svc('off', 'exited', 'Exited (137) 1 hour ago', { stop_requested: true }),
    ])).toEqual([
      { name: 'db', containerId: 'db-id', code: 1 },
      { name: 'loop', containerId: 'loop-id', code: null },
    ])
  })
})
