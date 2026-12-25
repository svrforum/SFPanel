import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Loader2 } from 'lucide-react'
import { api } from '@/lib/api'
import type { ServiceDeps } from '@/types/api'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

// Logs / unit-file / dependency viewer for a single systemd service. Opens
// (and fetches) whenever serviceName is set; the parent only tracks which
// service is being inspected.
export function ServiceDetailDialog({
  serviceName,
  onClose,
}: {
  serviceName: string | null
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [logs, setLogs] = useState('')
  const [logsLoading, setLogsLoading] = useState(false)
  const [serviceDeps, setServiceDeps] = useState<ServiceDeps | null>(null)
  const [unitFile, setUnitFile] = useState('')
  const [dialogView, setDialogView] = useState<'logs' | 'unit'>('logs')
  const logContainerRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!serviceName) return
    setLogs('')
    setUnitFile('')
    setServiceDeps(null)
    setDialogView('logs')
    setLogsLoading(true)
    // Another service opened before this one answered: its logs are not these.
    let left = false
    // Each on its own: a dependency read that failed used to hide the log.
    api.getServiceLogs(serviceName, 200).then((r) => {
      if (left) return
      setLogs(r.logs || '')
      setTimeout(() => {
        if (logContainerRef.current) logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight
      }, 0)
    }, () => { if (!left) setLogs(t('services.logsLoadFailed')) }).finally(() => { if (!left) setLogsLoading(false) })
    api.getServiceDeps(serviceName).then((r) => { if (!left) setServiceDeps(r) }, () => {})
    api.getServiceUnit(serviceName).then((r) => { if (!left) setUnitFile(r.unit || '') }, () => {})
    return () => { left = true }
    // Fetch is keyed on the target service only; t is stable per language.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [serviceName])

  return (
    <Dialog open={!!serviceName} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t('services.logsFor', { name: serviceName })}</DialogTitle>
        </DialogHeader>
        {/* Logs / Unit file toggle */}
        <div className="flex gap-1 rounded-xl bg-muted p-1 w-fit">
          <button
            onClick={() => setDialogView('logs')}
            aria-pressed={dialogView === 'logs'}
            className={`px-3 py-1 text-caption rounded-lg transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${dialogView === 'logs' ? 'bg-card font-semibold shadow-sm' : 'text-muted-foreground'}`}
          >
            {t('services.logsTab')}
          </button>
          <button
            onClick={() => setDialogView('unit')}
            disabled={!unitFile}
            aria-pressed={dialogView === 'unit'}
            className={`px-3 py-1 text-caption rounded-lg transition-colors disabled:opacity-40 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${dialogView === 'unit' ? 'bg-card font-semibold shadow-sm' : 'text-muted-foreground'}`}
          >
            {t('services.unitTab')}
          </button>
        </div>
        <div ref={logContainerRef} className="bg-zinc-950 rounded-xl p-4 overflow-auto max-h-dialog-body">
          {logsLoading ? (
            <div className="flex items-center justify-center py-8">
              <Loader2 className="h-5 w-5 animate-spin text-gray-400" />
            </div>
          ) : (
            <pre className="text-caption leading-5 text-gray-300 font-mono whitespace-pre-wrap break-all">
              {dialogView === 'unit' ? unitFile || t('services.noUnit') : logs || t('services.noLogs')}
            </pre>
          )}
        </div>
        {serviceDeps?.required_by && serviceDeps.required_by.length > 0 && (
          <p className="text-caption text-muted-foreground wrap-anywhere">{t('services.stopsTogether')}: {serviceDeps.required_by.join(', ')}</p>
        )}
      </DialogContent>
    </Dialog>
  )
}
