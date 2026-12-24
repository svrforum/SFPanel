import { describe, expect, it } from 'vitest'
import { createNodeQueue, type NodeJob } from './useNodeQueue'

// Every page that reads all servers waits on this queue. A server left marked
// as being asked is never asked again, and nothing on the page says why its
// numbers stand still.

/** Asks that end when the test says so. */
function asks() {
  const open: { id: string; signal: AbortSignal; end: () => void; fail: () => void }[] = []
  const run = (job: NodeJob, signal: AbortSignal) => new Promise<void>((resolve, reject) => {
    open.push({ id: job.id, signal, end: () => resolve(), fail: () => reject(new Error('no answer')) })
  })
  const last = (id: string) => open.filter((a) => a.id === id).at(-1)!
  return { run, ids: () => open.map((a) => a.id), last }
}
const jobs = (...ids: string[]): NodeJob[] => ids.map((id) => ({ id }))
/** Lets the queue act on what has ended. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 0))

describe('the queue of servers asked', () => {
  it('asks a few at a time, and the next one as soon as any has answered', async () => {
    const queue = createNodeQueue(2)
    const { run, ids, last } = asks()
    queue.add(jobs('a', 'b', 'c', 'd'), run)
    expect(ids()).toEqual(['a', 'b'])
    // a is slow: b's end lets c go, and c's end d.
    last('b').end()
    await settle()
    expect(ids()).toEqual(['a', 'b', 'c'])
    last('c').end()
    await settle()
    expect(ids()).toEqual(['a', 'b', 'c', 'd'])
  })

  it('does not ask a server twice while it waits its turn or its answer is out, and does afterwards', async () => {
    const queue = createNodeQueue(1)
    const { run, ids, last } = asks()
    queue.add(jobs('a', 'b'), run)
    queue.add(jobs('a', 'b'), run)
    expect(ids()).toEqual(['a'])
    last('a').end()
    await settle()
    last('b').end()
    await settle()
    expect(ids()).toEqual(['a', 'b'])
    queue.add(jobs('a'), run)
    expect(ids()).toEqual(['a', 'b', 'a'])
  })

  it('goes on past one that broke, and can ask it again', async () => {
    const queue = createNodeQueue(1)
    const { run, ids, last } = asks()
    queue.add(jobs('a', 'b'), run)
    last('a').fail()
    await settle()
    expect(ids()).toEqual(['a', 'b'])
    last('b').end()
    await settle()
    queue.add(jobs('a'), run)
    expect(ids()).toEqual(['a', 'b', 'a'])
  })

  it('asks no one once the page is left, and lets go of the answers that are out', async () => {
    const queue = createNodeQueue(1)
    const { run, ids, last } = asks()
    queue.add(jobs('a', 'b'), run)
    expect(last('a').signal.aborted).toBe(false)
    queue.close()
    expect(last('a').signal.aborted).toBe(true)
    last('a').end()
    await settle()
    // A list of servers that arrives after the page was left asks no one either.
    queue.add(jobs('c'), run)
    expect(ids()).toEqual(['a'])
  })

  // A page left and drawn again before the old answers ended (React does so
  // to every page in development): they are not the new page's.
  it('starts over when the page is back while old answers are still out', async () => {
    const queue = createNodeQueue(1)
    const { run, ids, last } = asks()
    queue.add(jobs('a', 'b'), run)
    const old = last('a')
    queue.close()
    queue.open()
    queue.add(jobs('a', 'b'), run)
    expect(ids()).toEqual(['a', 'a'])
    expect(last('a').signal.aborted).toBe(false)
    // The old answer's end neither lets b go early nor frees a to be asked twice.
    old.end()
    await settle()
    queue.add(jobs('a'), run)
    expect(ids()).toEqual(['a', 'a'])
    last('a').end()
    await settle()
    expect(ids()).toEqual(['a', 'a', 'b'])
  })
})
