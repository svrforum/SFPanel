import { useCallback, useEffect, useId, useState, type ChangeEvent, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ChevronDown, Download, MoreHorizontal, RotateCcw, Trash2, Upload } from 'lucide-react'
import { api, type ApiError } from '@/lib/api'
import { formatWhen, relativeSince } from '@/lib/relativeTime'
import { waitForNodeBack } from '@/lib/restart'
import { downloadBlob, formatBytes } from '@/lib/utils'
import type { BackupFile, BackupScheduleConfig, RestoreAnswer } from '@/types/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { FormField } from '@/components/FormField'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'

/** The scheduler looks every ten minutes (internal/feature/system/backup_schedule.go). */
const HOUR = 3_600_000
const SHOWN = 3

interface Backups {
  schedule: BackupScheduleConfig
  files: BackupFile[]
  /** Absent from an older server. */
  dir?: string
}

function Fold({ title, children }: { title: string; children: ReactNode }) {
  return (
    <details className="group">
      <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-body font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">
        {title}
        <ChevronDown aria-hidden="true" className="size-4 text-muted-foreground group-open:rotate-180" />
      </summary>
      <div className="space-y-3 pb-3 pt-1">{children}</div>
    </details>
  )
}

/**
 * The backups of one server: whether they are made, in the first line; the
 * archives there are; and behind a press each, how often, from a file, and
 * what is in one. `manager` is one of a cluster's: its archive holds the
 * cluster's key, and its restore does not bring the cluster back with it.
 */
export function BackupCard({ agent, manager, quiet }: { agent: boolean; manager: boolean; /** Another button on the page is the filled one. */ quiet: boolean }) {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const fileId = useId()
  const [data, setData] = useState<Backups | null>(null)
  // Why the list could not be read. "None yet" is not what somebody looking
  // for one should be told then.
  const [loadError, setLoadError] = useState<string | null>(null)
  const [busy, setBusy] = useState<'run' | 'schedule' | 'restore' | null>(null)
  const [problem, setProblem] = useState('')
  const [all, setAll] = useState(false)

  const load = useCallback(async () => {
    try {
      const d = await api.getBackupSchedule()
      setData({ ...d, files: [...(d.files ?? [])].sort((a, b) => Date.parse(b.mod_time) - Date.parse(a.mod_time)) })
      setLoadError(null)
    } catch (err: unknown) {
      setLoadError(err instanceof Error ? err.message : String(err))
    }
  }, [])
  useEffect(() => { void load() }, [load])

  const failed = (err: unknown, title?: string) => {
    const message = err instanceof Error ? err.message : String(err)
    if (title) toast.error(title, { description: message })
    else toast.error(message)
  }
  const when = (value: string) => formatWhen(value, i18n.language)

  const save = async (next: { enabled: boolean; interval_hours: number; retention: number }, done: string) => {
    setBusy('schedule')
    try {
      await api.updateBackupSchedule(next)
      toast.success(done)
      await load()
    } catch (err: unknown) {
      failed(err)
    } finally {
      setBusy(null)
    }
  }

  // A manager's archive carries the cluster's key and the account: said before
  // it leaves the server. An agent's key is its own.
  const download = async (name: string) => {
    if (manager && !(await confirm({
      title: t('settings.backupCard.downloadTitle'), description: t('settings.backupClusterWarn'), confirmLabel: t('settings.backupSchedule.download'),
    }))) return
    try {
      downloadBlob(await api.downloadBackupFile(name), name)
    } catch (err: unknown) {
      failed(err, t('settings.backupFailed'))
    }
  }

  const run = async () => {
    setBusy('run')
    try {
      const made = await api.runBackupNow()
      toast.success(t('settings.backupCard.made'), { action: { label: t('settings.backupSchedule.download'), onClick: () => { void download(made.name) } } })
    } catch (err: unknown) {
      failed(err)
    } finally {
      setBusy(null)
      await load()
    }
  }

  const remove = async (file: BackupFile) => {
    if (!(await confirm({
      title: t('settings.backupCard.deleteTitle', { date: when(file.mod_time) }), description: t('settings.backupCard.deleteBody'),
      confirmLabel: t('settings.backupSchedule.deleteAction'), danger: true,
    }))) return
    try {
      await api.deleteBackupFile(file.name)
      toast.success(t('settings.backupSchedule.deleted'))
      await load()
    } catch (err: unknown) {
      failed(err)
    }
  }

  // The state about to be replaced could not be backed up — a full disk, or the
  // broken database that is the reason for restoring. Asked once more, with
  // what that costs; null when the answer is no.
  const send = async (request: (saveFirst: boolean) => Promise<RestoreAnswer>): Promise<RestoreAnswer | null> => {
    try {
      return await request(true)
    } catch (err: unknown) {
      const failure = err as ApiError
      if (failure.code !== 'RESTORE_SAVE_FIRST_FAILED') throw err
      if (!(await confirm({
        title: t('settings.restoreSaveFailedTitle'), description: t('settings.restoreSaveFailed', { reason: failure.details?.reason ?? '' }),
        confirmLabel: t('settings.restoreAnyway'), danger: true,
      }))) return null
      return request(false)
    }
  }

  // One question for a restore, whichever way the archive comes, that names
  // everything it changes.
  const restore = async (title: string, request: (saveFirst: boolean) => Promise<RestoreAnswer>) => {
    if (!(await confirm({
      title,
      description: (
        <>
          <span className="block">{t(agent ? 'settings.restoreLines.agent' : manager ? 'settings.restoreLines.cluster' : 'settings.restoreLines.panel')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.stacks')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.savedFirst')}</span>
          <span className="mt-2 block">{t('settings.restoreLines.away')}</span>
          {manager && <span className="mt-2 block font-medium text-foreground">{t('settings.restoreLines.manager')}</span>}
        </>
      ),
      confirmLabel: t('settings.restoreAction'),
      danger: true,
    }))) return
    setBusy('restore')
    setProblem('')
    try {
      const answer = await send(request)
      if (!answer) { setBusy(null); return }
      // These stacks are as they were: said before the page reloads, which
      // would take a toast with it.
      if (answer.not_restored?.length) {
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
      toast.success(t('settings.restoreSuccess'))
      // The node restarts once the archive is in. That node is waited for, not
      // this manager, which answers all along; two minutes at most.
      waitForNodeBack({
        nodeId: api.currentNode,
        maxAttempts: 60,
        onTimeout: () => {
          // Kept on the page: a toast is gone by the time someone is at the server.
          setProblem(t('settings.restoreNoReturn'))
          setBusy(null)
        },
      })
    } catch (err: unknown) {
      setBusy(null)
      toast.error(err instanceof Error ? err.message : t('settings.restoreFailed'))
    }
  }
  const fromFile = async (e: ChangeEvent<HTMLInputElement>) => {
    const input = e.target
    const file = input.files?.[0]
    if (file) await restore(t('settings.restoreFileTitle', { name: file.name }), (saveFirst) => api.restoreBackup(file, saveFirst))
    input.value = ''
  }

  const title = <h2 className="text-heading font-semibold">{t('settings.backupCard.title')}</h2>
  if (!data) {
    return (
      <section className="space-y-3 rounded-2xl bg-card p-4 md:p-6">
        {title}
        <ListLoadState loading={!loadError} error={loadError} errorTitle={t('settings.backupSchedule.loadFailed')} onRetry={() => { setLoadError(null); void load() }} skeletonCount={2} />
      </section>
    )
  }

  const { schedule, files, dir } = data
  const ago = (value: string) => relativeSince(value, i18n.language)
  const next = schedule.last_run ? Date.parse(schedule.last_run) + schedule.interval_hours * HOUR : null
  const wrong = schedule.enabled && schedule.last_status === 'error' && !!schedule.last_run
  const newest = files[0]?.mod_time
  const turnOn = (
    <Button variant={quiet ? 'outline' : 'default'} loading={busy === 'schedule'} onClick={() => save({ ...schedule, enabled: true }, t('settings.backupCard.turnedOn'))}>{t('settings.backupCard.turnOn')}</Button>
  )
  return (
    <section className="space-y-3 rounded-2xl bg-card p-4 md:p-6">
      {title}
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
        <div className="min-w-0 text-body">
          {wrong ? (
            <>
              <p className="font-medium text-destructive">{t('settings.backupCard.failed', { ago: ago(schedule.last_run!) })}</p>
              {schedule.last_error && <p className="break-words text-caption text-muted-foreground">{schedule.last_error}</p>}
            </>
          ) : (
            <p>
              {!schedule.enabled ? (newest ? t('settings.backupCard.off', { ago: ago(newest) }) : t('settings.backupCard.offNone'))
                : !schedule.last_run ? t('settings.backupCard.onFirst')
                  : t('settings.backupCard.on', { ago: ago(schedule.last_run), next: next! > Date.now() ? t('settings.backupCard.around', { time: formatWhen(next!, i18n.language) }) : t('settings.backupCard.soon') })}
            </p>
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          {!schedule.enabled && turnOn}
          <Button variant="outline" loading={busy === 'run'} onClick={run}>{wrong ? t('settings.backupCard.tryAgain') : t('settings.backupSchedule.runNow')}</Button>
        </div>
      </div>
      <p className="break-words text-caption text-muted-foreground">{t('settings.backupCard.where', { dir: dir || '/var/lib/sfpanel/backups' })}</p>
      {loadError && <ListLoadState loading={false} error={loadError} errorTitle={t('settings.backupSchedule.loadFailed')} onRetry={() => void load()} />}
      {problem && <p role="alert" className="text-body text-destructive">{problem}</p>}
      {busy === 'restore' && <p role="status" className="text-body">{t('settings.restoring')}</p>}

      {files.length > 0 && (
        <ul aria-label={t('settings.backupCard.title')} className="divide-y divide-border">
          {(all ? files : files.slice(0, SHOWN)).map((file) => (
            <li key={file.name} className="flex min-h-12 items-center gap-2">
              <p className="min-w-0 flex-1 text-body" title={file.name}>{when(file.mod_time)} <span className="text-muted-foreground">· {formatBytes(file.size)}</span></p>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon" aria-label={t('settings.backupCard.more', { date: when(file.mod_time) })}><MoreHorizontal /></Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onSelect={() => { void download(file.name) }}><Download />{t('settings.backupSchedule.download')}</DropdownMenuItem>
                  <DropdownMenuItem disabled={busy === 'restore'} onSelect={() => { void restore(t('settings.restoreTitle', { date: when(file.mod_time) }), (saveFirst) => api.restoreBackupFile(file.name, saveFirst)) }}><RotateCcw />{t('settings.backupCard.restoreThis')}</DropdownMenuItem>
                  <DropdownMenuItem variant="destructive" onSelect={() => { void remove(file) }}><Trash2 />{t('settings.backupSchedule.delete')}</DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </li>
          ))}
        </ul>
      )}
      {files.length > SHOWN && !all && <Button variant="ghost" size="sm" onClick={() => setAll(true)}>{t('settings.backupCard.older', { count: files.length - SHOWN })}</Button>}

      <div className="divide-y divide-border border-t border-border">
        <Fold title={t('settings.backupCard.howOften')}>
          {/* Made anew from what was saved: a schedule that was not read cannot be written over. */}
          <Often key={`${schedule.enabled} ${schedule.interval_hours} ${schedule.retention}`} schedule={schedule} busy={busy === 'schedule'} onSave={save} />
        </Fold>
        <Fold title={t('settings.backupCard.fromFile')}>
          {agent && <p className="text-body text-muted-foreground">{t('settings.restoreAgentNote')}</p>}
          <Button variant="outline" loading={busy === 'restore'} onClick={() => document.getElementById(fileId)?.click()}><Upload />{t('settings.restoreUpload')}</Button>
          <input id={fileId} data-restore-file type="file" accept=".tar.gz,.tgz" onChange={fromFile} className="hidden" disabled={busy === 'restore'} aria-label={t('settings.restoreUpload')} />
        </Fold>
        <Fold title={t('settings.backupCard.whatIsIn')}>
          <p className="text-body text-muted-foreground">{t('settings.backupCard.isIn')}</p>
          <p className="text-body text-muted-foreground">{t('settings.backupCard.notIn')}</p>
        </Fold>
      </div>
    </section>
  )
}

function Often({ schedule, busy, onSave }: {
  schedule: BackupScheduleConfig
  busy: boolean
  onSave: (next: { enabled: boolean; interval_hours: number; retention: number }, done: string) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [hours, setHours] = useState(String(schedule.interval_hours))
  const [keep, setKeep] = useState(String(schedule.retention))
  const [error, setError] = useState<'hours' | 'keep' | null>(null)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    const h = Number(hours)
    const k = Number(keep)
    const wrong = !Number.isInteger(h) || h < 1 || h > 168 ? 'hours' : !Number.isInteger(k) || k < 1 || k > 100 ? 'keep' : null
    setError(wrong)
    if (wrong) { document.getElementById(`${id}-${wrong}`)?.focus(); return }
    onSave({ enabled: schedule.enabled, interval_hours: h, retention: k }, t('settings.backupSchedule.saved'))
  }
  return (
    <form onSubmit={submit} noValidate className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <FormField id={`${id}-hours`} label={t('settings.backupSchedule.intervalLabel')} hint={t('settings.backupSchedule.intervalHint')} type="number" inputMode="numeric" min={1} max={168}
          value={hours} onChange={(e) => setHours(e.target.value)} error={error === 'hours' ? t('settings.backupSchedule.intervalInvalid') : undefined} />
        <FormField id={`${id}-keep`} label={t('settings.backupSchedule.retentionLabel')} hint={t('settings.backupSchedule.retentionHint')} type="number" inputMode="numeric" min={1} max={100}
          value={keep} onChange={(e) => setKeep(e.target.value)} error={error === 'keep' ? t('settings.backupSchedule.retentionInvalid') : undefined} />
      </div>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="outline" loading={busy}>{t('common.save')}</Button>
        {schedule.enabled && <Button type="button" variant="ghost" disabled={busy} onClick={() => onSave({ ...schedule, enabled: false }, t('settings.backupCard.turnedOff'))}>{t('settings.backupCard.turnOff')}</Button>}
      </div>
    </form>
  )
}
