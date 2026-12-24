import { useMemo } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertCircle, CheckCircle2, Loader2 } from 'lucide-react'
import { useClusterUpdateRun } from '@/pages/cluster/updateRun'
import { reduceUpdateEvents } from '@/pages/cluster/components/updateProgress'

const OVERVIEW = '/cluster/overview'

/**
 * A cluster update under way, said from any page but the one that shows it.
 * It opens the overview, where the per-node progress is.
 */
export function ClusterUpdateChip() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const run = useClusterUpdateRun()
  const progress = useMemo(() => reduceUpdateEvents(run.events), [run.events])
  if (pathname === OVERVIEW || (!run.running && run.seen)) return null
  const failed = progress.overall === 'error' || progress.failed > 0
  const status = run.running
    ? `${progress.done} / ${progress.total}`
    : failed ? t('cluster.overview.stopped') : t('cluster.overview.updateComplete')
  return (
    <button
      type="button"
      data-cluster-update-chip
      onClick={() => navigate(OVERVIEW)}
      className="flex max-w-full items-center gap-2.5 rounded-2xl bg-card py-2.5 pl-3.5 pr-4 text-left shadow-float outline-none transition-[scale,background-color] duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring motion-safe:active:scale-[0.96]"
    >
      {run.running && <Loader2 className="h-4 w-4 shrink-0 animate-spin text-primary" aria-hidden="true" />}
      {!run.running && failed && <AlertCircle className="h-4 w-4 shrink-0 text-destructive" aria-hidden="true" />}
      {!run.running && !failed && <CheckCircle2 className="h-4 w-4 shrink-0 text-success" aria-hidden="true" />}
      <span className="min-w-0">
        <span className="block truncate text-body font-semibold">{t('cluster.overview.updateProgress')}</span>
        <span role="status" className="block truncate text-caption text-muted-foreground tabular-nums">{status}</span>
      </span>
      <span className="shrink-0 text-caption font-semibold text-primary">{t('common.output.show')}</span>
    </button>
  )
}
