import { useCallback, useEffect, useState } from 'react'

export interface NodeJob {
  /** The server asked. */
  id: string
}

type Run<J extends NodeJob> = (job: J, signal: AbortSignal) => Promise<void>

/**
 * Servers asked a few at a time. Each answer lands on its own, so a slow or
 * failing server holds back no other; one that waits its turn or is being
 * asked is not asked twice. Closed, it asks no one and its signal lets go of
 * the answers still out; opened again it starts over, whatever is still out.
 */
export function createNodeQueue<J extends NodeJob>(concurrency: number) {
  const start = () => ({ jobs: [] as { job: J; run: Run<J> }[], pending: new Set<string>(), workers: 0, left: new AbortController() })
  let now: ReturnType<typeof start> | null = start()

  const drain = async (own: ReturnType<typeof start>) => {
    for (let next = own.jobs.shift(); next; next = own.jobs.shift()) {
      const { job, run } = next
      try {
        await run(job, own.left.signal)
      } catch {
        // run words its own failures. One that broke instead must not leave
        // the servers behind it unasked.
      } finally {
        own.pending.delete(job.id)
      }
    }
    // In the same turn as the empty queue was seen, so a job added just after
    // still finds a free worker.
    own.workers--
  }

  return {
    open: () => { now ??= start() },
    close: () => {
      if (!now) return
      now.jobs = []
      now.left.abort()
      now = null
    },
    add: (jobs: J[], run: Run<J>) => {
      if (!now) return
      for (const job of jobs) {
        if (now.pending.has(job.id)) continue
        now.pending.add(job.id)
        now.jobs.push({ job, run })
      }
      while (now.workers < concurrency && now.jobs.length > 0) {
        now.workers++
        void drain(now)
      }
    },
  }
}

/**
 * createNodeQueue for as long as the page is there: hands back how to ask.
 * `run` asks one server; its signal is aborted once the page is left, and an
 * answer that lands after that is not the page's any more.
 */
export function useNodeQueue<J extends NodeJob>(run: Run<J>, concurrency: number): (jobs: J[]) => void {
  const [queue] = useState(() => createNodeQueue<J>(concurrency))
  useEffect(() => {
    queue.open()
    return queue.close
  }, [queue])
  return useCallback((jobs: J[]) => queue.add(jobs, run), [queue, run])
}
