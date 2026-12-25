import { useMemo } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertCircle, CheckCircle2, CircleArrowUp, Loader2 } from 'lucide-react'
import { cn } from '@/lib/utils'
import { api } from '@/lib/api'
import { useOutputTask } from '@/components/OutputDialog'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { clearClusterUpdateRun, useClusterUpdateRun } from '@/pages/cluster/updateRun'
import { reduceUpdateEvents } from '@/pages/cluster/components/updateProgress'

const SERVERS = '/cluster/nodes'

/**
 * A cluster update under way, said from any page but the one that shows it.
 * It opens the server list, where each server says how far it is.
 */
export function ClusterUpdateChip() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const run = useClusterUpdateRun()
  const { state: task } = useOutputTask()
  const progress = useMemo(() => reduceUpdateEvents(run.events), [run.events])
  if (pathname === SERVERS || (!run.running && run.seen)) return null
  // The stream broke off: the manager this browser is on was restarted for its
  // own update. How the run ends is not known here, so no end is claimed.
  const cutOff = !run.running && !progress.verdict
  const failed = progress.verdict === 'stopped' || progress.failed > 0
  const status = run.running
    ? `${progress.done} / ${progress.total}`
    : cutOff ? t('cluster.update.goesOn') : failed ? t('cluster.update.stopped') : t('cluster.update.finished')
  // The long-task chip sits in the same corner; this one goes above it.
  const above = task.open && task.minimized
  return (
    <button
      type="button"
      data-cluster-update-chip
      onClick={() => navigate(SERVERS)}
      className={cn(
        'fixed right-4 z-40 flex max-w-[calc(100vw-2rem)] items-center gap-2.5 rounded-2xl bg-card py-2.5 pl-3.5 pr-4 text-left shadow-float outline-none transition-[scale,background-color] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring motion-safe:active:scale-[0.96]',
        above
          ? 'bottom-[calc(8.5rem+env(safe-area-inset-bottom))] md:bottom-20'
          : 'bottom-[calc(4.5rem+env(safe-area-inset-bottom))] md:bottom-4',
      )}
    >
      {run.running && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden="true" />}
      {cutOff && <CircleArrowUp className="h-4 w-4 shrink-0 text-primary" aria-hidden="true" />}
      {!run.running && !cutOff && failed && <AlertCircle className="h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />}
      {!run.running && !cutOff && !failed && <CheckCircle2 className="h-4 w-4 shrink-0 text-success" aria-hidden="true" />}
      <span className="min-w-0">
        <span className="block truncate text-body font-semibold">{t('cluster.update.chip')}</span>
        <span role="status" className="block truncate text-caption text-muted-foreground tabular-nums">{status}</span>
      </span>
      <span className="shrink-0 text-caption font-semibold text-primary">{t('common.output.show')}</span>
      {cutOff && <UntilItEnds />}
    </button>
  )
}

/** Asks the leader now and then whether it is still updating, and takes the chip away once it is not. */
function UntilItEnds() {
  useVisibleInterval(() => {
    // A refusal says nothing: the manager asked may be the one restarting.
    api.getClusterOverview().then((o) => { if (!o.updating) clearClusterUpdateRun() }).catch(() => {})
  }, 15_000)
  return null
}
