import { useTranslation } from 'react-i18next'
import { AlertCircle, CheckCircle2, Loader2 } from 'lucide-react'
import { OutputDialog, closeOutputTask, setOutputMinimized, useOutputTask } from '@/components/OutputDialog'

/**
 * A long command set aside. While an install or an update runs its dialog can
 * be put away, and the page — or any other page — used meanwhile; this chip
 * stays at the foot of the screen saying what is running, and opens the output
 * again. When the page that started the command is no longer on screen the
 * shell shows the dialog itself.
 */
export function OutputTray() {
  const { t } = useTranslation()
  const { state, hosted } = useOutputTask()
  if (!state.open) return null
  if (!state.minimized) {
    return hosted === 0 ? <OutputDialog shell state={state} onClose={closeOutputTask} /> : null
  }
  const status = !state.done
    ? t('common.output.operationRunning')
    : state.error ? t('common.output.operationFailed') : t('common.output.operationComplete')
  return (
    <button
      type="button"
      data-output-tray
      onClick={() => setOutputMinimized(false)}
      className="fixed right-4 z-40 flex max-w-[calc(100vw-2rem)] items-center gap-2.5 rounded-2xl bg-card py-2.5 pl-3.5 pr-4 text-left shadow-float outline-none transition-[scale,background-color] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring motion-safe:active:scale-[0.96] bottom-[calc(4.5rem+env(safe-area-inset-bottom))] md:bottom-4"
    >
      {!state.done && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden="true" />}
      {state.done && state.error && <AlertCircle className="h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />}
      {state.done && !state.error && <CheckCircle2 className="h-4 w-4 shrink-0 text-success" aria-hidden="true" />}
      <span className="min-w-0">
        <span className="block truncate text-body font-semibold">{state.title}</span>
        <span role="status" className="block truncate text-caption text-muted-foreground">{status}</span>
      </span>
      <span className="shrink-0 text-caption font-semibold text-primary">{t('common.output.show')}</span>
    </button>
  )
}
