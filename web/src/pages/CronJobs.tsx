import { useState, useEffect, useCallback } from 'react'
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
import type { CronJob } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { useConfirm } from '@/components/ConfirmDialog'
import { GuideAccordion } from '@/components/GuideAccordion'
import { ListLoadState } from '@/components/ListLoadState'
import { StatusPill } from '@/components/StatusPill'
import { CronJobDialog } from '@/pages/cron/components/CronJobDialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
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

const SCHEDULE_KEYS: Record<string, string> = {
  '* * * * *': 'cron.scheduleDesc.everyMinute',
  '*/5 * * * *': 'cron.scheduleDesc.every5Minutes',
  '*/15 * * * *': 'cron.scheduleDesc.every15Minutes',
  '*/30 * * * *': 'cron.scheduleDesc.every30Minutes',
  '0 * * * *': 'cron.scheduleDesc.everyHour',
  '0 */2 * * *': 'cron.scheduleDesc.every2Hours',
  '0 */6 * * *': 'cron.scheduleDesc.every6Hours',
  '0 */12 * * *': 'cron.scheduleDesc.every12Hours',
  '0 0 * * *': 'cron.scheduleDesc.dailyMidnight',
  '0 0 * * 0': 'cron.scheduleDesc.weeklySunday',
  '0 0 * * 1': 'cron.scheduleDesc.weeklyMonday',
  '0 0 1 * *': 'cron.scheduleDesc.monthlyFirst',
  '0 0 1 1 *': 'cron.scheduleDesc.yearlyJan1',
  '@reboot': 'cron.scheduleDesc.atReboot',
  '@daily': 'cron.scheduleDesc.daily',
  '@hourly': 'cron.scheduleDesc.hourly',
  '@weekly': 'cron.scheduleDesc.weekly',
  '@monthly': 'cron.scheduleDesc.monthly',
  '@yearly': 'cron.scheduleDesc.yearly',
  '@annually': 'cron.scheduleDesc.yearly',
}

export default function CronJobs() {
  const { t } = useTranslation()
  const confirm = useConfirm()

  const describeSchedule = (schedule: string): string | null => {
    const key = SCHEDULE_KEYS[schedule]
    return key ? t(key) : null
  }

  const [jobs, setJobs] = useState<CronJob[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [actionLoading, setActionLoading] = useState<number | null>(null)
  const [showAllTypes, setShowAllTypes] = useState(false)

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
      setLoading(true)
      setError(null)
      const data = await api.getCronJobs()
      setJobs(data || [])
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err))
      const message = err instanceof Error ? err.message : t('cron.fetchFailed')
      toast.error(message)
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    fetchJobs()
  }, [fetchJobs])

  const filteredJobs = showAllTypes ? jobs : jobs.filter((j) => j.type === 'job')

  const jobCount = jobs.filter((j) => j.type === 'job').length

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
          <span className="block">{t('cron.runNowDesc')}</span>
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

  // Rows are seen to move when the list is sorted, filtered or changed.
  const order = filteredJobs.map((job) => job.id).join('\n')
  const cardsRef = useListMotion<HTMLDivElement>(order)
  const rowsRef = useListMotion<HTMLTableSectionElement>(order)

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-heading font-semibold">{t('cron.title')}</h2>
          <p className="text-body text-muted-foreground mt-1">{t('cron.subtitle')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={openLogs}>
            <ScrollText />
            {t('cron.logs')}
          </Button>
          <Button variant="outline" size="sm" onClick={fetchJobs} disabled={loading}>
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            {t('common.refresh')}
          </Button>
          <Button size="sm" onClick={openCreateDialog}>
            <Plus />
            {t('cron.newJob')}
          </Button>
        </div>
      </div>

      {/* Guide */}
      <GuideAccordion
        title={t('cron.guideTitle')}
        steps={[
          { num: '1', title: t('cron.guideTitle'), desc: t('cron.guideWhat') },
          { num: '2', title: 'root', desc: t('cron.guideWho') },
          { num: '3', title: t('cron.guideSchedule'), desc: t('cron.guideHow') },
        ]}
        facts={[
          { label: t('cron.guideFile'), value: '/var/spool/cron/crontabs/root' },
          { label: t('cron.guideLog'), value: '/var/log/syslog' },
        ]}
      >
        <div className="rounded-lg bg-secondary/30 px-3 py-2.5 space-y-1.5">
          <p className="text-caption font-semibold text-foreground">{t('cron.guideSchedule')}: <code className="font-mono bg-muted px-1 py-0.5 rounded text-caption">{t('cron.guideScheduleDesc')}</code></p>
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            <span className="text-caption text-muted-foreground">
              <code className="font-mono bg-muted px-1 py-0.5 rounded text-caption">0 3 * * *</code> — {t('cron.guideExampleDaily')}
            </span>
            <span className="text-caption text-muted-foreground">
              <code className="font-mono bg-muted px-1 py-0.5 rounded text-caption">0 0 * * 1</code> — {t('cron.guideExampleWeekly')}
            </span>
          </div>
        </div>
      </GuideAccordion>

      {/* Filter bar */}
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-3">
          <span className="inline-flex items-center px-3 py-1 rounded-full text-body font-semibold bg-primary/10 text-primary">
            {t('cron.count', { count: jobCount })}
          </span>
          <label className="flex items-center gap-2 text-body text-muted-foreground cursor-pointer">
            <input
              type="checkbox"
              checked={showAllTypes}
              onChange={(e) => setShowAllTypes(e.target.checked)}
              className="h-4 w-4 rounded border-gray-300"
            />
            {t('cron.showAll')}
          </label>
        </div>
      </div>

      {/* Load error / loading skeleton (first load only) */}
      {jobs.length === 0 && (
        <ListLoadState
          loading={loading}
          error={error}
          errorTitle={t('cron.loadError')}
          onRetry={fetchJobs}
        />
      )}

      {/* Mobile card view */}
      <div ref={cardsRef} className={`md:hidden space-y-2 ${(error || loading) && jobs.length === 0 ? 'hidden' : ''}`}>
        {filteredJobs.length === 0 && !loading && !error && (
          <EmptyState action={jobs.length === 0 ? <Button size="sm" onClick={openCreateDialog}><Plus />{t('cron.newJob')}</Button> : undefined}>
            {t('cron.empty')}
          </EmptyState>
        )}
        {filteredJobs.map((job) => (
          <div key={job.id} data-row={job.id} className="bg-card rounded-2xl p-4">
            {job.type === 'job' ? (
              <div className="space-y-2">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <code className={`text-body font-mono break-all ${job.enabled ? '' : 'text-muted-foreground'}`}>{job.command}</code>
                    <div className="flex items-center gap-2 mt-1.5">
                      <code className="text-caption font-mono bg-muted px-1.5 py-0.5 rounded">
                        {job.schedule}
                      </code>
                      {describeSchedule(job.schedule) && (
                        <span className="text-caption text-muted-foreground">
                          {describeSchedule(job.schedule)}
                        </span>
                      )}
                    </div>
                  </div>
                  <div className="flex items-center gap-1 shrink-0">
                    {enabledToggle(job)}
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      title={t('cron.runNow')}
                      aria-label={t('cron.runJob', { command: job.command })}
                      disabled={actionLoading === job.id}
                      onClick={() => handleRunNow(job)}
                    >
                      <Zap className="h-4 w-4" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      title={t('common.edit')}
                      aria-label={t('cron.editJob', { command: job.command })}
                      disabled={actionLoading === job.id}
                      onClick={() => openEditDialog(job)}
                    >
                      <Pencil className="h-4 w-4" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      title={t('common.delete')}
                      aria-label={t('cron.deleteJob', { command: job.command })}
                      disabled={actionLoading === job.id}
                      onClick={() => handleDelete(job)}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </div>
                </div>
              </div>
            ) : job.type === 'comment' ? (
              <span className="text-muted-foreground text-body italic">{job.raw}</span>
            ) : (
              <div className="flex items-center gap-2 min-w-0">
                <StatusPill tone="secondary">{t('cron.typeEnv')}</StatusPill>
                <code className="text-body font-mono break-all">{job.raw}</code>
              </div>
            )}
          </div>
        ))}
      </div>

      {/* Desktop table */}
      <div className={`bg-card rounded-2xl overflow-hidden ${(error || loading) && jobs.length === 0 ? 'hidden' : 'hidden md:block'}`}>
        <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-[110px]">{t('common.status')}</TableHead>
                <TableHead className="w-[200px]">{t('cron.schedule')}</TableHead>
                <TableHead>{t('cron.command')}</TableHead>
                {showAllTypes && <TableHead className="w-[80px]">{t('cron.type')}</TableHead>}
                <TableHead className="text-right w-[120px]">{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody ref={rowsRef}>
              {filteredJobs.length === 0 && !loading && !error && (
                <TableRow>
                  <TableCell
                    colSpan={showAllTypes ? 5 : 4}
                    className="text-center text-muted-foreground py-8"
                  >
                    {t('cron.empty')}
                  </TableCell>
                </TableRow>
              )}
              {filteredJobs.map((job) => (
                <TableRow key={job.id} data-row={job.id}>
                  <TableCell>
                    {job.type === 'job' ? (
                      enabledToggle(job)
                    ) : (
                      <span className="text-muted-foreground text-caption">--</span>
                    )}
                  </TableCell>
                  <TableCell>
                    {job.type === 'job' ? (
                      <div className="space-y-1">
                        <code className="text-caption font-mono bg-muted px-1.5 py-0.5 rounded">
                          {job.schedule}
                        </code>
                        {describeSchedule(job.schedule) && (
                          <p className="text-caption text-muted-foreground">
                            {describeSchedule(job.schedule)}
                          </p>
                        )}
                      </div>
                    ) : (
                      <span className="text-muted-foreground text-caption">--</span>
                    )}
                  </TableCell>
                  {/* TableCell is nowrap, so break-all alone never wrapped a long
                      command and it pushed the row's buttons out of view. Below
                      lg the column is too narrow to wrap usefully; it scrolls. */}
                  <TableCell className="lg:whitespace-normal">
                    {job.type === 'comment' ? (
                      <span className="text-muted-foreground text-caption italic">{job.raw}</span>
                    ) : job.type === 'env' ? (
                      <code className="text-caption font-mono">{job.raw}</code>
                    ) : (
                      <code className={`text-caption font-mono break-all ${job.enabled ? '' : 'text-muted-foreground'}`}>{job.command}</code>
                    )}
                  </TableCell>
                  {showAllTypes && (
                    <TableCell>
                      {job.type === 'job' && (
                        <StatusPill tone="primary">{t('cron.typeJob')}</StatusPill>
                      )}
                      {job.type === 'env' && (
                        <StatusPill tone="secondary">{t('cron.typeEnv')}</StatusPill>
                      )}
                      {job.type === 'comment' && (
                        <StatusPill tone="secondary">{t('cron.typeComment')}</StatusPill>
                      )}
                    </TableCell>
                  )}
                  <TableCell className="text-right">
                    {job.type === 'job' && (
                      <div className="flex items-center justify-end gap-1">
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          title={t('cron.runNow')}
                          aria-label={t('cron.runJob', { command: job.command })}
                          disabled={actionLoading === job.id}
                          onClick={() => handleRunNow(job)}
                        >
                          <Zap className="h-4 w-4" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          title={t('common.edit')}
                          aria-label={t('cron.editJob', { command: job.command })}
                          disabled={actionLoading === job.id}
                          onClick={() => openEditDialog(job)}
                        >
                          <Pencil />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          title={t('common.delete')}
                          aria-label={t('cron.deleteJob', { command: job.command })}
                          disabled={actionLoading === job.id}
                          onClick={() => handleDelete(job)}
                        >
                          <Trash2 />
                        </Button>
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
      </div>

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
          <div className="bg-zinc-950 text-zinc-100 rounded-xl p-4 max-h-[60vh] overflow-auto">
            <pre className="text-caption font-mono whitespace-pre-wrap break-words">
              {logsLoading ? t('common.loading') : (logsContent || t('cron.noLogs'))}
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
