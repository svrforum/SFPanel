import i18next from 'i18next'
import { containerNeedsAttention, exitCode } from '@/lib/containerState'
import type { ComposeService } from '@/types/api'

export type StackStreamEvent = { phase: string; line: string }

/**
 * Runs a deploy or update stream and rejects when the stream reported a
 * failure. The server answers these streams 200 and carries a failure as an
 * "error" event before ending normally, so the request resolving says nothing
 * about the outcome. One that ends without "complete" was cut off.
 */
export async function runStackStream(
  run: (onEvent: (event: StackStreamEvent) => void) => Promise<void>,
  onEvent: (event: StackStreamEvent) => void,
): Promise<void> {
  let failure: string | null = null
  let complete = false
  await run((event) => {
    // A relay that lost the other server says so in a shape of its own.
    if (typeof event.line !== 'string') return
    if (event.phase === 'error') failure = event.line
    if (event.phase === 'complete') complete = true
    onEvent(event)
  })
  if (failure !== null) throw new Error(failure)
  // A connection lost on the way (another server's relay, a restart) ends the
  // stream like a deploy that is done. Only the server's last word says it is.
  if (!complete) throw new Error(i18next.t('docker.streamCut'))
}

export interface ServiceDown {
  name: string
  containerId: string
  /** The code it ended with, where it ended. */
  code: number | null
}

/**
 * The services that did not stay up: ended with a code other than 0, starting
 * over again, or never started. One whose job ended with 0 did what it is for,
 * and a health check that fails takes longer than anyone waits here: that is
 * the alert's to say.
 */
export function servicesDown(services: ComposeService[] | null): ServiceDown[] {
  return (services ?? [])
    .filter((s) => s.state !== 'running' && containerNeedsAttention(s.state, s.status, s.stop_requested, s.start_failed, s.dismissed))
    .map((s) => ({ name: s.name, containerId: s.container_id, code: exitCode(s.status) }))
}

/** The command worked, and what it started did not stay up. */
export class ServicesDownError extends Error {
  readonly down: ServiceDown[]
  constructor(down: ServiceDown[]) {
    super(down.map((s) => s.name).join(', '))
    this.down = down
  }
}

/** Runs op on every item in turn, going on past a failure; returns the items that failed. */
export async function runEach<T>(items: T[], op: (item: T) => Promise<unknown>): Promise<T[]> {
  const failed: T[] = []
  for (const item of items) {
    try {
      await op(item)
    } catch {
      failed.push(item)
    }
  }
  return failed
}
