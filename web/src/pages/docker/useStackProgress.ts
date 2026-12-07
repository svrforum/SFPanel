import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
  appendOutputTask,
  finishOutputTask,
  startOutputTask,
  useOutputTask,
} from '@/components/OutputDialog'
import { runStackStream, type StackStreamEvent } from '@/pages/docker/stackStream'

/**
 * A stack's deploy or update, shown in the shared output dialog
 * (components/OutputDialog, which the Docker page hosts): it can be set aside and followed from another
 * page like any other long command, and it is one of the "one at a time"
 * commands. runProgressStream opens the dialog, writes every stream event into
 * it, ends it and throws on a failure — a request error, an error event in the
 * stream, or another command still running — so call sites keep their own
 * success and failure toasts and refreshes.
 */
export function useStackProgress() {
  const { t } = useTranslation()
  const { state: progress } = useOutputTask()

  const runProgressStream = useCallback(
    async (
      title: string,
      run: (onEvent: (event: StackStreamEvent) => void) => Promise<void>,
    ) => {
      const task = startOutputTask(title)
      if (task === 0) throw new Error(t('common.output.busy'))
      try {
        await runStackStream(run, (event) => {
          const mark = event.phase === 'error' ? '❌ ' : event.phase === 'complete' ? '✅ ' : ''
          appendOutputTask(task, `${mark}${event.line}\n`)
        })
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
