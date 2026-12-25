import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
  appendOutputTask,
  finishOutputTask,
  startOutputTask,
  useOutputTask,
} from '@/components/OutputDialog'
import { api } from '@/lib/api'
import { runStackStream, ServicesDownError, servicesDown, type StackStreamEvent } from '@/pages/docker/stackStream'

// Compose is done when the containers were started, not when they stay up: a
// version that dies a second later was reported as an update that worked. The
// server keeps its list for five seconds, so ten give it two real readings.
const WATCH_READS = 5
const WATCH_EVERY_MS = 2000

/** The services of the stack that are down after it was given time to come up. */
async function watchServices(project: string) {
  let down: ReturnType<typeof servicesDown> = []
  for (let read = 0; read < WATCH_READS; read++) {
    await new Promise((resolve) => setTimeout(resolve, WATCH_EVERY_MS))
    try {
      down = servicesDown(await api.getComposeServices(project))
    } catch {
      // A reading that failed says nothing: the last one that worked stands.
    }
  }
  return down
}

/**
 * A stack's deploy or update, shown in the shared output dialog
 * (components/OutputDialog, which the Docker page hosts): it can be set aside and followed from another
 * page like any other long command, and it is one of the "one at a time"
 * commands. runProgressStream opens the dialog, writes every stream event into
 * it, ends it and throws on a failure — a request error, an error event in the
 * stream, a service that did not stay up (ServicesDownError), or another
 * command still running — so call sites keep their own success and failure
 * toasts and refreshes.
 */
export function useStackProgress() {
  const { t } = useTranslation()
  const { state: progress } = useOutputTask()

  const runProgressStream = useCallback(
    async (
      title: string,
      project: string,
      run: (onEvent: (event: StackStreamEvent) => void) => Promise<void>,
    ) => {
      const task = startOutputTask(title)
      if (task === 0) throw new Error(t('common.output.busy'))
      try {
        let last = ''
        await runStackStream(run, (event) => {
          // The last word waits until the containers have stayed up.
          if (event.phase === 'complete') last = event.line
          else appendOutputTask(task, `${event.phase === 'error' ? '❌ ' : ''}${event.line}\n`)
        })
        appendOutputTask(task, `${t('docker.stacks.watching')}\n`)
        const down = await watchServices(project)
        if (down.length > 0) {
          for (const s of down) appendOutputTask(task, `❌ ${s.code ? t('docker.stacks.downCode', { name: s.name, code: s.code }) : s.name}\n`)
          throw new ServicesDownError(down)
        }
        appendOutputTask(task, `✅ ${last}\n`)
        finishOutputTask(task, false)
      } catch (err) {
        finishOutputTask(task, true)
        throw err
      }
    },
    [t],
  )

  return { progress, runProgressStream }
}
