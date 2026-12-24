import i18next from 'i18next'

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
