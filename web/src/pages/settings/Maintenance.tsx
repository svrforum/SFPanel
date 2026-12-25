import { useState, useEffect, useId, type ChangeEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type ApiError } from '@/lib/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { formatUptime, formatBytes, downloadBlob } from '@/lib/utils'
import { waitForNodeBack } from '@/lib/restart'
import { isAgent } from '@/lib/clusterNodes'
import { formatWhen } from '@/lib/relativeTime'
import type { HostInfo, BackupScheduleConfig, BackupFile, RestoreAnswer } from '@/types/api'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { ListLoadState } from '@/components/ListLoadState'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Download, Upload, RefreshCw, AlertCircle, Clock, Play, RotateCcw, Trash2, Info } from 'lucide-react'
import { useApiAction } from '@/hooks/useApiAction'

type MaintenanceProps = {
  clusterEnabled: boolean
}

export default function Maintenance({ clusterEnabled }: MaintenanceProps) {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()

  // System info state
  const [systemInfo, setSystemInfo] = useState<{ host: HostInfo; version?: string } | null>(null)
  const [panelVersion, setPanelVersion] = useState('…')

  // Update state
  const [updateInfo, setUpdateInfo] = useState<{ latest_version: string; update_available: boolean; release_notes: string } | null>(null)
  const [updating, setUpdating] = useState(false)
  const [updateStep, setUpdateStep] = useState('')
  const [updateError, setUpdateError] = useState('')
  // The quorum guard's own sentence: how many voters the update would leave.
  const [updateReason, setUpdateReason] = useState('')
  // The node the update goes to, named in cluster mode: it is the selected
  // node, which need not be the manager this browser is on.
  const [updateNode, setUpdateNode] = useState('')
  // An agent holds no Raft state and refuses a manager's backup, so its
  // backup and restore warnings differ. Unknown (list not read) = manager.
  const [selectedIsAgent, setSelectedIsAgent] = useState(false)

  // Backup state
  const [backupLoading, setBackupLoading] = useState(false)
  const [restoreLoading, setRestoreLoading] = useState(false)
  const [restoreProblem, setRestoreProblem] = useState('')

  // Scheduled backup state
  const [schedule, setSchedule] = useState<BackupScheduleConfig | null>(null)
  const [backupFiles, setBackupFiles] = useState<BackupFile[]>([])
  const [scheduleEnabled, setScheduleEnabled] = useState(false)
  const [intervalHours, setIntervalHours] = useState('24')
  const [retention, setRetention] = useState('7')
  const [savingSchedule, setSavingSchedule] = useState(false)
  const [runningNow, setRunningNow] = useState(false)
  // A schedule value out of range, shown under its field.
  const [scheduleError, setScheduleError] = useState<{ field: 'interval' | 'retention'; message: string } | null>(null)
  const intervalId = useId()
  const retentionId = useId()

  // Why the list could not be read. It is empty then too, and "No backups yet"
  // is not what somebody looking for one should be told.
  const [scheduleLoadError, setScheduleLoadError] = useState<string | null>(null)

  async function loadBackupSchedule() {
    setScheduleLoadError(null)
    try {
      const data = await api.getBackupSchedule()
      setSchedule(data.schedule)
      setBackupFiles(data.files ?? [])
      setScheduleEnabled(data.schedule.enabled)
      setIntervalHours(String(data.schedule.interval_hours))
      setRetention(String(data.schedule.retention))
    } catch (err: unknown) {
      setScheduleLoadError(err instanceof Error ? err.message : String(err))
    }
  }

  useEffect(() => {
    loadBackupSchedule()
  }, [])

  useEffect(() => {
    api.getSystemInfo()
      .then((data) => {
        setSystemInfo(data)
        if (data.version) setPanelVersion(data.version)
      })
      .catch(() => { /* ignore */ })
  }, [])

  useEffect(() => {
    if (!clusterEnabled) return
    api.getClusterNodes()
      .then((data) => {
        const id = api.currentNode ?? data.local_id
        const node = data.nodes.find((n) => n.id === id)
        setUpdateNode(node?.name ?? '')
        setSelectedIsAgent(!!node && isAgent(node))
      })
      .catch(() => { /* the plain title will do */ })
  }, [clusterEnabled])

  const { run: runCheckUpdate, loading: updateChecking } = useApiAction(
    api.checkUpdate.bind(api),
    {
      errorMsg: t('settings.updateCheckFailed'),
      onSuccess: (data) => {
        setUpdateInfo(data)
        if (!data.update_available) {
          toast.success(t('settings.upToDate'))
        }
      },
    },
  )

  async function handleCheckUpdate() {
    setUpdateError('')
    setUpdateReason('')
    await runCheckUpdate()
  }

  async function handleRunUpdate() {
    const named = clusterEnabled && updateNode
    if (!(await confirm({
      title: named ? t('settings.updateNode', { node: updateNode }) : t('settings.update'),
      description: t('settings.updateConfirm'),
      confirmLabel: t('settings.updateNow'),
    }))) return
    setUpdating(true)
    setUpdateStep('')
    setUpdateError('')
    setUpdateReason('')
    let outcome: 'none' | 'complete' | 'error' = 'none'
    const fail = (message: string) => {
      outcome = 'error'
      setUpdateError(message)
      setUpdating(false)
    }
    try {
      const result = await api.runUpdateStream((event) => {
        // No step: the cluster relay's error event, sent when the node's
        // stream broke under it.
        if (!event.step) {
          fail(event.message || t('settings.updateStep.error'))
          return
        }
        setUpdateStep(event.step)
        if (event.step === 'error') fail(event.message)
        if (event.step === 'complete') {
          outcome = 'complete'
          // Bounded wait (default 5 min) for the node to come back after the
          // self-restart — the old inline loop polled forever, leaving an
          // eternal spinner when the restart failed. It asks the node that was
          // updated, which is not this manager when another node is selected.
          waitForNodeBack({
            nodeId: api.currentNode,
            fromVersion: systemInfo?.version,
            onTimeout: () => {
              setUpdating(false)
              toast.error(t('settings.updateNoReturn'))
            },
          })
        }
      })
      if (result === 'up_to_date') {
        setUpdating(false)
        setUpdateInfo((prev) => (prev ? { ...prev, update_available: false } : prev))
        toast.success(t('settings.upToDate'))
      } else if (outcome === 'none') {
        // Neither complete nor error: the node went quiet mid-update.
        setUpdating(false)
        setUpdateError(t('settings.updateStreamCut'))
      }
    } catch (err: unknown) {
      // After complete the node restarting may cut the stream it had already
      // finished; after an error the error says more.
      if (outcome !== 'none') return
      setUpdating(false)
      const e = err as ApiError
      if (e?.status === undefined) {
        setUpdateError(t('settings.updateConnectionLost'))
        return
      }
      setUpdateError(e.message)
      if (e.code === 'CLUSTER_QUORUM' && e.serverMessage) setUpdateReason(e.serverMessage)
    }
  }

  // A manager's archive carries the cluster's JWT key (config.yaml) and the
  // admin account: say so before it leaves the node. An agent's key is its own.
  async function handleDownloadBackup() {
    if (clusterEnabled && !selectedIsAgent && !(await confirm({
      title: t('settings.downloadBackup'),
      description: t('settings.backupClusterWarn'),
      confirmLabel: t('settings.downloadBackup'),
    }))) {
      return
    }
    setBackupLoading(true)
    try {
      const blob = await api.downloadBackup()
      downloadBlob(blob, `sfpanel-backup-${new Date().toISOString().slice(0, 10)}.tar.gz`)
    } catch (err: unknown) {
      // What failed, then the panel's reason (worded by its code).
      toast.error(t('settings.backupFailed'), { description: err instanceof Error ? err.message : undefined })
    } finally {
      setBackupLoading(false)
    }
  }

  async function handleRestoreBackup(e: ChangeEvent<HTMLInputElement>) {
    const input = e.target
    const file = input.files?.[0]
    if (file) await restore(t('settings.restoreFileTitle', { name: file.name }), (saveFirst) => api.restoreBackup(file, saveFirst))
    input.value = ''
  }

  // One question for a restore, whichever way the archive comes, that names
  // everything it changes. It used to speak of the database and the settings
  // alone, and wrote over every stack's compose file and .env.
  async function restore(title: string, send: (saveFirst: boolean) => Promise<RestoreAnswer>) {
    if (!(await confirm({
      title,
      description: (
        <>
          <span className="block">{t(selectedIsAgent ? 'settings.restoreLines.agent' : clusterEnabled ? 'settings.restoreLines.cluster' : 'settings.restoreLines.panel')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.stacks')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.savedFirst')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.away')}</span>
          {clusterEnabled && !selectedIsAgent && <span className="mt-2 block font-medium text-foreground">{t('settings.restoreLines.manager')}</span>}
        </>
      ),
      confirmLabel: t('settings.restoreAction'),
      danger: true,
    }))) return
    setRestoreLoading(true)
    setRestoreProblem('')
    try {
      const answer = await sendRestore(send)
      if (!answer) {
        setRestoreLoading(false)
        return
      }
      await tellNotRestored(answer)
      toast.success(t('settings.restoreSuccess'))
      // Loading stays on until the node is back: a reload ends it, or the
      // wait's own limit.
      waitForRestoredNode()
    } catch (err: unknown) {
      setRestoreLoading(false)
      toast.error(err instanceof Error ? err.message : t('settings.restoreFailed'))
    }
  }

  // The state about to be replaced could not be backed up — a full disk, or the
  // broken database that is the reason for restoring. Asked once more, with
  // what that costs; null when the answer is no.
  async function sendRestore(send: (saveFirst: boolean) => Promise<RestoreAnswer>): Promise<RestoreAnswer | null> {
    try {
      return await send(true)
    } catch (err: unknown) {
      const failure = err as ApiError
      if (failure.code !== 'RESTORE_SAVE_FIRST_FAILED') throw err
      if (!(await confirm({
        title: t('settings.restoreSaveFailedTitle'),
        description: t('settings.restoreSaveFailed', { reason: failure.details?.reason ?? '' }),
        confirmLabel: t('settings.restoreAnyway'),
        danger: true,
      }))) return null
      return send(false)
    }
  }

  // The panel is back with its data, and these stacks are as they were: said
  // before the page reloads, which would take a toast with it.
  async function tellNotRestored(answer: { not_restored?: string[] }) {
    if (!answer.not_restored?.length) return
    await confirm({
      title: t('settings.notRestoredTitle'),
      description: (
        <>
          <span className="block">{t('settings.notRestored')}</span>
          <span className="mt-2 block break-all font-mono text-caption">{answer.not_restored.join(', ')}</span>
        </>
      ),
      confirmLabel: t('settings.notRestoredSeen'),
    })
  }

  // The node restarts once the archive is in. Wait for that node — not this
  // manager, which answers all along — capped at 60 attempts (≈2 min) so a
  // corrupted DB doesn't leave the user staring at a spinner forever.
  function waitForRestoredNode() {
    waitForNodeBack({
      nodeId: api.currentNode,
      maxAttempts: 60,
      onTimeout: () => {
        // Kept on the page: a toast is gone by the time someone is at the server.
        setRestoreProblem(t('settings.restoreNoReturn'))
        setRestoreLoading(false)
      },
    })
  }

  async function handleSaveSchedule() {
    // Nothing to save over until the saved schedule has been read: the form
    // then still holds its placeholders (off, 24 hours, keep 7), and saving
    // them replaced a schedule the page had merely failed to load.
    if (!schedule) return
    const hours = Number(intervalHours)
    const keep = Number(retention)
    const failure = !Number.isInteger(hours) || hours < 1 || hours > 168
      ? { field: 'interval' as const, message: t('settings.backupSchedule.intervalInvalid') }
      : !Number.isInteger(keep) || keep < 1 || keep > 100
        ? { field: 'retention' as const, message: t('settings.backupSchedule.retentionInvalid') }
        : null
    setScheduleError(failure)
    if (failure) {
      document.getElementById(failure.field === 'interval' ? intervalId : retentionId)?.focus()
      return
    }
    setSavingSchedule(true)
    try {
      await api.updateBackupSchedule({ enabled: scheduleEnabled, interval_hours: hours, retention: keep })
      toast.success(t('settings.backupSchedule.saved'))
      await loadBackupSchedule()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : String(err))
    } finally {
      setSavingSchedule(false)
    }
  }

  async function handleRunNow() {
    setRunningNow(true)
    try {
      const res = await api.runBackupNow()
      toast.success(t('settings.backupSchedule.runSuccess', { name: res.name }))
      await loadBackupSchedule()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : String(err))
    } finally {
      setRunningNow(false)
    }
  }

  async function handleDownloadBackupFile(name: string) {
    try {
      const blob = await api.downloadBackupFile(name)
      downloadBlob(blob, name)
    } catch (err: unknown) {
      toast.error(t('settings.backupFailed'), { description: err instanceof Error ? err.message : undefined })
    }
  }

  // Restore straight from the archive the panel is already holding. Before
  // this, the only entry point was an upload, so recovering from a scheduled
  // backup meant downloading it out and posting the same bytes back in.
  function handleRestoreBackupFile(file: BackupFile) {
    return restore(t('settings.restoreTitle', { date: formatWhen(file.mod_time, i18n.language) }), (saveFirst) => api.restoreBackupFile(file.name, saveFirst))
  }

  async function handleDeleteBackupFile(name: string) {
    if (!(await confirm({
      title: t('settings.backupSchedule.deleteConfirm', { name }),
      confirmLabel: t('settings.backupSchedule.deleteAction'),
      danger: true,
    }))) return
    try {
      await api.deleteBackupFile(name)
      toast.success(t('settings.backupSchedule.deleted'))
      await loadBackupSchedule()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : String(err))
    }
  }

  const stepLabels: Record<string, string> = {
    downloading: t('settings.updateStep.downloading'),
    verifying: t('settings.updateStep.verifying'),
    extracting: t('settings.updateStep.extracting'),
    replacing: t('settings.updateStep.replacing'),
    restarting: t('settings.updateStep.restarting'),
    complete: t('settings.updateStep.complete'),
    error: t('settings.updateStep.error'),
  }

  return (
    <div className="space-y-6">
      {/* Panel Update */}
      <div className="bg-card rounded-2xl p-6" data-testid="panel-update">
        <h2 className="text-heading font-semibold">
          {clusterEnabled && updateNode ? t('settings.updateNode', { node: updateNode }) : t('settings.update')}
        </h2>
        <p className="text-body text-muted-foreground mt-1 mb-4">{t('settings.updateDescription')}</p>

        <div className="flex items-center gap-6 mb-4">
          <div className="space-y-1">
            <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.currentVersion')}</p>
            <p className="text-body font-medium">v{panelVersion}</p>
          </div>
          {updateInfo?.update_available && (
            <div className="space-y-1">
              <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.latestVersion')}</p>
              <p className="text-body font-medium text-primary">v{updateInfo.latest_version}</p>
            </div>
          )}
        </div>

        {updating ? (
          <div className="flex items-center gap-2">
            <RefreshCw className="h-4 w-4 animate-spin text-primary" />
            <span className="text-body">{updateStep && (stepLabels[updateStep] ?? updateStep)}</span>
          </div>
        ) : (
          <div className="flex gap-2">
            <Button onClick={handleCheckUpdate} disabled={updateChecking} variant="outline">
              {updateChecking ? t('settings.checking') : t('settings.checkForUpdates')}
            </Button>
            {updateInfo?.update_available && (
              <Button onClick={handleRunUpdate}>
                {t('settings.updateNow')}
              </Button>
            )}
          </div>
        )}

        {/* Outside the progress branch: a failure ends the progress, and the
            error used to leave the screen with it. */}
        {updateError && (
          <div role="alert" className="mt-3 flex items-start gap-2 text-destructive">
            <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
            <div className="text-body space-y-0.5">
              <p>{updateError}</p>
              {updateReason && <p className="text-muted-foreground">{updateReason}</p>}
            </div>
          </div>
        )}

        {updateInfo?.update_available && updateInfo.release_notes && (
          <details className="mt-4">
            <summary className="text-body font-medium cursor-pointer">{t('settings.releaseNotes')}</summary>
            <pre className="mt-2 text-caption text-muted-foreground whitespace-pre-wrap bg-secondary/50 rounded-xl p-3 max-h-48 overflow-auto">
              {updateInfo.release_notes}
            </pre>
          </details>
        )}
      </div>

      {/* Settings Backup */}
      <div className="bg-card rounded-2xl p-6">
        <h2 className="text-heading font-semibold">{t('settings.backup')}</h2>
        <p className="text-body text-muted-foreground mt-1 mb-4">{t('settings.backupDescription')}</p>

        <div className="bg-secondary/40 rounded-xl p-3 mb-4">
          <p className="text-caption text-muted-foreground uppercase tracking-wider mb-2">{t('settings.backupIncludes')}</p>
          <div className="flex flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />
              <span className="text-caption text-foreground/80">sfpanel.db</span>
              <span className="text-caption text-muted-foreground">— {t('settings.backupItemDB')}</span>
            </div>
            <div className="flex items-center gap-2">
              <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />
              <span className="text-caption text-foreground/80">config.yaml</span>
              <span className="text-caption text-muted-foreground">— {t('settings.backupItemConfig')}</span>
            </div>
            <div className="flex items-center gap-2">
              <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />
              <span className="text-caption text-foreground/80">compose/*</span>
              <span className="text-caption text-muted-foreground">— {t('settings.backupItemCompose')}</span>
            </div>
          </div>
          <p className="text-caption text-muted-foreground mt-2 flex items-center gap-1">
            <AlertCircle className="h-3 w-3 shrink-0" />
            {t('settings.backupDockerDataNote')}
          </p>
        </div>

        {selectedIsAgent && (
          <div role="note" className="flex items-start gap-2 rounded-xl border border-border bg-secondary/50 p-3 mb-4 text-body">
            <Info className="h-4 w-4 mt-0.5 shrink-0 text-primary" aria-hidden="true" />
            <p>{t('settings.restoreAgentNote')}</p>
          </div>
        )}

        <div className="flex flex-wrap gap-3">
          <Button onClick={handleDownloadBackup} disabled={backupLoading} variant="outline">
            <Download className="h-4 w-4 mr-2" />
            {backupLoading ? t('settings.downloadingBackup') : t('settings.downloadBackup')}
          </Button>

          <Button
            variant="outline"
           
            disabled={restoreLoading}
            onClick={() => document.getElementById('restore-file-input')?.click()}
          >
            <Upload className="h-4 w-4 mr-2" />
            {restoreLoading ? t('settings.restoring') : t('settings.restoreUpload')}
          </Button>
          <input
            id="restore-file-input"
            type="file"
            accept=".tar.gz,.tgz"
            onChange={handleRestoreBackup}
            className="hidden"
            disabled={restoreLoading}
          />
        </div>
        {restoreProblem && <p role="alert" className="mt-3 text-body text-destructive">{restoreProblem}</p>}
      </div>

      {/* Scheduled Backups */}
      <div className="bg-card rounded-2xl p-6">
        <h2 className="text-heading font-semibold">{t('settings.backupSchedule.title')}</h2>
        <p className="text-body text-muted-foreground mt-1 mb-4">{t('settings.backupSchedule.description')}</p>

        <label className="flex items-center gap-2 mb-4 cursor-pointer">
          <Checkbox
            checked={scheduleEnabled}
            onCheckedChange={(v) => setScheduleEnabled(v === true)}
          />
          <span className="text-body font-medium">{t('settings.backupSchedule.enable')}</span>
        </label>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 mb-4">
          <div className="space-y-1">
            <label htmlFor={intervalId} className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.backupSchedule.intervalLabel')}</label>
            <Input
              id={intervalId}
              type="number"
              min={1}
              max={168}
              value={intervalHours}
              onChange={(e) => setIntervalHours(e.target.value)}
              aria-invalid={scheduleError?.field === 'interval' || undefined}
              aria-describedby={`${intervalId}-hint${scheduleError?.field === 'interval' ? ` ${intervalId}-error` : ''}`}
              className="rounded-xl"
            />
            <p id={`${intervalId}-hint`} className="text-caption text-muted-foreground">{t('settings.backupSchedule.intervalHint')}</p>
            {scheduleError?.field === 'interval' && <p id={`${intervalId}-error`} className="text-caption text-destructive">{scheduleError.message}</p>}
          </div>
          <div className="space-y-1">
            <label htmlFor={retentionId} className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.backupSchedule.retentionLabel')}</label>
            <Input
              id={retentionId}
              type="number"
              min={1}
              max={100}
              value={retention}
              onChange={(e) => setRetention(e.target.value)}
              aria-invalid={scheduleError?.field === 'retention' || undefined}
              aria-describedby={`${retentionId}-hint${scheduleError?.field === 'retention' ? ` ${retentionId}-error` : ''}`}
              className="rounded-xl"
            />
            <p id={`${retentionId}-hint`} className="text-caption text-muted-foreground">{t('settings.backupSchedule.retentionHint')}</p>
            {scheduleError?.field === 'retention' && <p id={`${retentionId}-error`} className="text-caption text-destructive">{scheduleError.message}</p>}
          </div>
        </div>

        {schedule?.last_run && (
          <div className="bg-secondary/40 rounded-xl p-3 mb-4">
            <div className="flex items-center gap-2 mb-1">
              <Clock className="h-3.5 w-3.5 text-muted-foreground" />
              <span className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.backupSchedule.lastRun')}</span>
              <span className="text-caption font-medium">{new Date(schedule.last_run).toLocaleString(i18n.language)}</span>
              <span className={`text-caption font-medium ${schedule.last_status === 'error' ? 'text-destructive' : 'text-success'}`}>
                {schedule.last_status === 'error' ? t('settings.backupSchedule.statusError') : t('settings.backupSchedule.statusSuccess')}
              </span>
            </div>
            {schedule.last_status === 'error' && schedule.last_error && (
              <p className="text-caption text-destructive mt-1">{schedule.last_error}</p>
            )}
          </div>
        )}

        <div className="flex flex-wrap gap-3 mb-6">
          <Button onClick={handleSaveSchedule} disabled={savingSchedule || !schedule}>
            {savingSchedule ? t('settings.backupSchedule.saving') : t('settings.backupSchedule.save')}
          </Button>
          <Button onClick={handleRunNow} disabled={runningNow} variant="outline">
            <Play className="h-4 w-4 mr-2" />
            {runningNow ? t('settings.backupSchedule.running') : t('settings.backupSchedule.runNow')}
          </Button>
        </div>

        <p className="text-caption text-muted-foreground uppercase tracking-wider mb-2">{t('settings.backupSchedule.existingTitle')}</p>
        {scheduleLoadError ? (
          <ListLoadState loading={false} error={scheduleLoadError} errorTitle={t('settings.backupSchedule.loadFailed')} onRetry={() => void loadBackupSchedule()} />
        ) : backupFiles.length === 0 ? (
          <p className="text-body text-muted-foreground">{t('settings.backupSchedule.empty')}</p>
        ) : (
          <div className="flex flex-col gap-2">
            {backupFiles.map((file) => (
              // Wraps on a phone: the name keeps room to be read and the three
              // buttons go to the next line, instead of squeezing the name to
              // nothing and pushing Delete out past the clipped edge.
              <div key={file.name} className="flex flex-wrap items-center gap-x-3 gap-y-2 bg-secondary/40 rounded-xl px-3 py-2">
                <div className="min-w-0 flex-1 basis-48">
                  <p className="text-body font-medium break-all">{file.name}</p>
                  <p className="text-caption text-muted-foreground">
                    {formatBytes(file.size)} · {new Date(file.mod_time).toLocaleString(i18n.language)}
                  </p>
                </div>
                <div className="flex flex-wrap gap-2 ms-auto">
                  <Button
                    onClick={() => handleDownloadBackupFile(file.name)}
                    variant="outline"
                    size="sm"
                    className="shrink-0"
                  >
                    <Download className="h-4 w-4 mr-1" />
                    {t('settings.backupSchedule.download')}
                  </Button>
                  <Button
                    onClick={() => handleRestoreBackupFile(file)}
                    disabled={restoreLoading}
                    variant="outline"
                    size="sm"
                    className="shrink-0"
                  >
                    <RotateCcw className="h-4 w-4 mr-1" />
                    {t('settings.backupSchedule.restore')}
                  </Button>
                  <Button
                    onClick={() => handleDeleteBackupFile(file.name)}
                    variant="outline"
                    size="sm"
                    className="shrink-0 text-destructive hover:text-destructive"
                  >
                    <Trash2 className="h-4 w-4 mr-1" />
                    {t('settings.backupSchedule.delete')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* System Info */}
      <div className="bg-card rounded-2xl p-6">
        <h2 className="text-heading font-semibold">{t('settings.systemInfo')}</h2>
        <p className="text-body text-muted-foreground mt-1 mb-4">{t('settings.systemInfoDescription')}</p>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div className="space-y-1">
            <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.version')}</p>
            <p className="text-body font-medium">v{panelVersion}</p>
          </div>
          {systemInfo?.host && (
            <>
              <div className="space-y-1">
                <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('dashboard.hostname')}</p>
                <p className="text-body font-medium">{systemInfo.host.hostname || '—'}</p>
              </div>
              <div className="space-y-1">
                <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('settings.operatingSystem')}</p>
                <p className="text-body font-medium">
                  {systemInfo.host.platform_name || (
                    <>
                      {systemInfo.host.platform || systemInfo.host.os || '—'}
                      {systemInfo.host.platform_version ? ` ${systemInfo.host.platform_version}` : ''}
                    </>
                  )}
                </p>
              </div>
              <div className="space-y-1">
                <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('dashboard.kernel')}</p>
                <p className="text-body font-medium">{systemInfo.host.kernel || '—'}</p>
              </div>
              <div className="space-y-1">
                <p className="text-caption text-muted-foreground uppercase tracking-wider">{t('dashboard.uptime')}</p>
                <p className="text-body font-medium">
                  {systemInfo.host.uptime
                    ? formatUptime(systemInfo.host.uptime)
                    : '—'}
                </p>
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  )
}
