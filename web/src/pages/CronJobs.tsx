import { useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Plus,
  Pencil,
  Trash2,
  RefreshCw,
  Zap,
  Loader2,
  CheckCircle2,
  AlertCircle,
  ScrollText,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { formatWhen } from '@/lib/relativeTime'
import { cn } from '@/lib/utils'
import type { CronJob, CronRuns } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { useConfirm } from '@/components/ConfirmDialog'
import { ListLoadState, StaleListNote } from '@/components/ListLoadState'
import { PageActions } from '@/components/PageActions'
import { Row, RowList } from '@/components/RowList'
import { describeCron } from '@/pages/cron/cronSchedule'
import { ServiceDetailDialog } from '@/pages/services/components/ServiceDetailDialog'
import { CronJobDialog } from '@/pages/cron/components/CronJobDialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/EmptyState'
import { useListMotion } from '@/hooks/useListMotion'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'

/**
 * Root's scheduled tasks: when each runs in words, when it last did, and the
 * timers somebody made on the server, which are no less a nightly job.
 */
export default function CronJobs() {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const describeSchedule = (schedule: string) => describeCron(schedule, t, i18n.language)

  const [jobs, setJobs] = useState<CronJob[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatedAt, setUpdatedAt] = useState<number | null>(null)
  const [actionLoading, setActionLoading] = useState<number | null>(null)
  // Null from a server that does not say: then nothing is said of the runs.
  const [runs, setRuns] = useState<CronRuns | null>(null)
  const [logOf, setLogOf] = useState<string | null>(null)

  // Run-now output dialog
  const [runJob, setRunJob] = useState<CronJob | null>(null)
  const [runResult, setRunResult] = useState<{ output: string; success: boolean; error?: string } | null>(null)
  const [runLoading, setRunLoading] = useState(false)

  // Create/Edit dialog state
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editingJob, setEditingJob] = useState<CronJob | null>(null)

  // Cron execution logs (system journal / syslog — when jobs ran)
  const [logsOpen, setLogsOpen] = useState(false)
  const [logsContent, setLogsContent] = useState('')
  const [logsSource, setLogsSource] = useState('')
  const [logsLoading, setLogsLoading] = useState(false)

  const openLogs = useCallback(async () => {
    setLogsOpen(true)
    setLogsLoading(true)
    try {
      const res = await api.getCronLogs()
      setLogsContent(res.content)
      setLogsSource(res.source)
    } catch (err) {
      setLogsContent('')
      setLogsSource('')
      toast.error(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setLogsLoading(false)
    }
  }, [t])

  const fetchJobs = useCallback(async () => {
    try {
      const data = await api.getCronJobs()
      setJobs(data || [])
      setError(null)
      setUpdatedAt(Date.now())
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('cron.fetchFailed'))
    } finally {
      setLoading(false)
    }
    // After the list, which does not wait for it.
    api.getCronRuns().then((r) => setRuns(Array.isArray(r?.runs) ? r : null), () => setRuns(null))
  }, [t])

  // A crontab changes by hand, and seldom: once a minute, and when the page
  // comes back into view.
  useVisibleInterval(fetchJobs, 60_000)

  // Settings and comments stand in the crontab untouched.
  const tasks = jobs.filter((j) => j.type === 'job')
  const lastRun = new Map((runs?.runs ?? []).map((r) => [r.command, r.at]))
  const when = (at: string) => formatWhen(at, i18n.language)

  const openCreateDialog = () => {
    setEditingJob(null)
    setDialogOpen(true)
  }

  const openEditDialog = (job: CronJob) => {
    setEditingJob(job)
    setDialogOpen(true)
  }

  // A job runs as root, and may be a cleanup or a reboot: the command is
  // shown and asked about before it runs.
  const handleRunNow = async (job: CronJob) => {
    const ok = await confirm({
      title: t('cron.runNowTitle'),
      description: (
        <>
          <span className="block">{t('cron.runNowDesc')} {t('cron.runNowLimit')}</span>
          <code className="block mt-2 font-mono text-caption break-all">{job.command}</code>
        </>
      ),
      confirmLabel: t('cron.runNow'),
    })
    if (!ok) return
    setRunJob(job)
    setRunResult(null)
    setRunLoading(true)
    try {
      const res = await api.runCronJob(job)
      setRunResult(res)
    } catch (err: unknown) {
      setRunResult({ output: '', success: false, error: err instanceof Error ? err.message : t('common.error') })
    } finally {
      setRunLoading(false)
    }
  }

  const handleToggleEnabled = async (job: CronJob) => {
    setActionLoading(job.id)
    try {
      await api.updateCronJob(job, job.schedule, job.command, !job.enabled)
      toast.success(
        job.enabled
          ? t('cron.disabled', { command: job.command })
          : t('cron.enabled', { command: job.command })
      )
      await fetchJobs()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('cron.toggleFailed')
      toast.error(message)
      void fetchJobs()
    } finally {
      setActionLoading(null)
    }
  }

  const handleDelete = async (job: CronJob) => {
    const ok = await confirm({
      title: t('cron.deleteTitle'),
      description: (
        <>
          <span className="block">{t('cron.deleteConfirm')}</span>
          <code className="block mt-2 font-mono text-caption break-all">{job.schedule} {job.command}</code>
        </>
      ),
      confirmLabel: t('cron.deleteAction'),
      danger: true,
    })
    if (!ok) return
    setActionLoading(job.id)
    try {
      await api.deleteCronJob(job)
      toast.success(t('cron.deleteSuccess'))
      await fetchJobs()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('cron.deleteFailed')
      toast.error(message)
      void fetchJobs()
    } finally {
      setActionLoading(null)
    }
  }

  // Whether the job runs on its schedule, as a box that shows it: the play
  // and pause icons sat beside "Run now" and read as running it.
  const enabledToggle = (job: CronJob) => (
    <label className="inline-flex items-center gap-1.5 h-6 px-1 text-caption cursor-pointer">
      <Checkbox
        checked={job.enabled}
        disabled={actionLoading === job.id}
        onCheckedChange={() => handleToggleEnabled(job)}
        aria-label={t('cron.enabledFor', { command: job.command })}
      />
      <span aria-hidden="true">{t('cron.enabledLabel')}</span>
    </label>
  )

  // Rows are seen to move when the list changes.
  const rowsRef = useListMotion<HTMLUListElement>(tasks.map((job) => job.id).join('\n'))

  return (
    <div className="space-y-6">
      <h2 className="sr-only">{t('layout.nav.cron')}</h2>
      {/* The empty state has the same button. */}
      {tasks.length > 0 && <PageActions main={<Button size="sm" onClick={openCreateDialog}><Plus />{t('cron.newJob')}</Button>} />}
      <StaleListNote resource={{ loading, error: error !== null, message: error ?? '', updatedAt, retry: () => { void fetchJobs() } }} />

      {/* Load error / loading skeleton (first load only) */}
      {updatedAt === null ? (
        <ListLoadState loading={loading} error={error} errorTitle={t('cron.loadError')} onRetry={fetchJobs} />
      ) : (
        <>
          {runs && !runs.readable && tasks.length > 0 && <p className="px-1 text-body text-muted-foreground">{t('cron.noRecord')}</p>}
          {tasks.length === 0 ? (
            <EmptyState action={<Button size="sm" onClick={openCreateDialog}><Plus />{t('cron.newJob')}</Button>}>{t('cron.empty')}</EmptyState>
          ) : (
            <div className="space-y-2">
              <ul ref={rowsRef} aria-label={t('layout.nav.cron')} className="divide-y divide-border overflow-hidden rounded-2xl bg-card">
                {tasks.map((job) => {
                  const words = describeSchedule(job.schedule)
                  const last = lastRun.get(job.command)
                  return (
                    <li key={job.id} data-row={job.id} className="flex flex-wrap items-center gap-x-2 gap-y-1 px-4 py-3">
                      <div className={cn('min-w-0 flex-1 basis-60', !job.enabled && 'opacity-60')}>
                        <p className="text-body font-semibold">
                          {words ?? <span className="font-mono">{job.schedule}</span>}
                          {words && <span className="ml-2 font-mono text-caption font-normal text-muted-foreground">{job.schedule}</span>}
                        </p>
                        <code className="mt-0.5 block font-mono text-caption break-all">{job.command}</code>
                        {runs?.readable && job.enabled && (
                          <p className="mt-0.5 text-caption text-muted-foreground">{last ? t('cron.lastRun', { when: when(last) }) : t('cron.neverRun')}</p>
                        )}
                      </div>
                      <div className="flex shrink-0 items-center gap-1">
                        {enabledToggle(job)}
                        <Button variant="ghost" size="icon-sm" title={t('cron.runNow')} aria-label={t('cron.runJob', { command: job.command })} disabled={actionLoading === job.id} onClick={() => void handleRunNow(job)}><Zap /></Button>
                        <Button variant="ghost" size="icon-sm" title={t('common.edit')} aria-label={t('cron.editJob', { command: job.command })} disabled={actionLoading === job.id} onClick={() => openEditDialog(job)}><Pencil /></Button>
                        <Button variant="ghost" size="icon-sm" className="text-destructive" title={t('common.delete')} aria-label={t('cron.deleteJob', { command: job.command })} disabled={actionLoading === job.id} onClick={() => void handleDelete(job)}><Trash2 /></Button>
                      </div>
                    </li>
                  )
                })}
              </ul>
              <p className="px-1 text-caption text-muted-foreground">
                {t('cron.startsOnly')}{' '}
                <button type="button" onClick={() => void openLogs()} className="inline-flex min-h-6 items-center rounded-sm font-semibold text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{t('cron.logsTitle')}</button>
              </p>
            </div>
          )}

          {runs && runs.timers.length > 0 && (
            <section className="space-y-2">
              <h3 className="px-1 text-body font-semibold">{t('cron.timers')}</h3>
              <RowList label={t('cron.timers')}>
                {runs.timers.map((timer) => (
                  <Row
                    key={timer.unit}
                    title={timer.description || timer.unit}
                    tone={timer.result === 'failed' ? 'danger' : undefined}
                    value={timer.result === 'failed' ? t('cron.timerFailed', { code: timer.exit_code ?? 0 }) : timer.result === 'success' ? t('cron.timerSucceeded') : timer.result === 'running' ? t('cron.timerRunning') : undefined}
                    meta={[timer.last ? t('cron.lastRun', { when: when(timer.last) }) : t('cron.timerNever'), timer.next && t('cron.nextRun', { when: when(timer.next) })].filter(Boolean).join(' · ')}
                    actions={timer.service && <Button variant="ghost" size="sm" aria-label={t('cron.timerLog', { name: timer.description || timer.unit })} onClick={() => setLogOf(timer.service)}>{t('cron.logs')}</Button>}
                  />
                ))}
              </RowList>
            </section>
          )}
        </>
      )}
      <ServiceDetailDialog serviceName={logOf} onClose={() => setLogOf(null)} />

      {/* Create/Edit dialog */}
      <CronJobDialog
        open={dialogOpen}
        job={editingJob}
        onOpenChange={(open) => {
          setDialogOpen(open)
          if (!open) setEditingJob(null)
        }}
        onSaved={fetchJobs}
        describeSchedule={describeSchedule}
      />

      {/* Run-now output dialog */}
      <Dialog open={!!runJob} onOpenChange={(open) => !open && setRunJob(null)}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              {runLoading && <Loader2 className="h-4 w-4 animate-spin" />}
              {!runLoading && runResult?.success && <CheckCircle2 className="h-4 w-4 text-success" />}
              {!runLoading && runResult && !runResult.success && <AlertCircle className="h-4 w-4 text-destructive" />}
              {t('cron.runNow')}
            </DialogTitle>
            <DialogDescription className="font-mono text-caption break-all">{runJob?.command}</DialogDescription>
          </DialogHeader>
          <div className="bg-zinc-950 text-zinc-100 rounded-xl p-4 max-h-80 overflow-y-auto">
            <pre className="text-caption font-mono whitespace-pre-wrap break-words">
              {runLoading
                ? t('cron.running')
                : (runResult?.output || '') + (runResult?.error ? `\n${runResult.error}` : '') || t('cron.noOutput')}
            </pre>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRunJob(null)}>
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Cron execution logs dialog */}
      <Dialog open={logsOpen} onOpenChange={setLogsOpen}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <ScrollText className="h-4 w-4" />
              {t('cron.logsTitle')}
            </DialogTitle>
            <DialogDescription>
              {t('cron.logsDescription')}{logsSource ? ` · ${logsSource}` : ''}
            </DialogDescription>
          </DialogHeader>
          <div className="bg-zinc-950 text-zinc-100 rounded-xl p-4 max-h-dialog-body overflow-auto">
            <pre className="text-caption font-mono whitespace-pre-wrap break-words">
              {logsLoading ? t('common.loading') : (logsContent.split('\n').filter((l) => !l.includes('pam_unix(cron:session)')).join('\n') || t('cron.noLogs'))}
            </pre>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={openLogs} disabled={logsLoading}>
              <RefreshCw className={logsLoading ? 'animate-spin' : ''} />
              {t('common.refresh')}
            </Button>
            <Button variant="outline" onClick={() => setLogsOpen(false)}>
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
