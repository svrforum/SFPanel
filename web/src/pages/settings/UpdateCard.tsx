import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { AlertCircle, ArrowUpCircle, Check, ChevronDown, Loader2 } from 'lucide-react'
import { api, type ApiError } from '@/lib/api'
import { formatWhen } from '@/lib/relativeTime'
import { waitForNodeBack } from '@/lib/restart'
import type { LastUpdate, UpdateCheckResult } from '@/types/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'

/**
 * Whether there is a newer panel, what taking it will do, and how the last one
 * went. `node` names the server the update goes to: the selected one, which
 * need not be the manager this browser is on.
 */
export function UpdateCard({ node, onOffer }: { node: string; onOffer: (offered: boolean) => void }) {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const [running, setRunning] = useState<{ version: string; last?: LastUpdate | null } | null>(null)
  const [check, setCheck] = useState<UpdateCheckResult | 'failed' | null>(null)
  const [step, setStep] = useState<string | null>(null)
  const [error, setError] = useState('')
  // The quorum guard's own sentence: how many voters the update would leave.
  const [reason, setReason] = useState('')

  const ask = useCallback(() => {
    api.checkUpdate().then(
      (r) => setCheck(r?.latest_version && !r.compare_error ? r : 'failed'),
      () => setCheck('failed'),
    )
  }, [])
  useEffect(() => {
    api.getSystemInfo().then((d) => setRunning({ version: d.version ?? '', last: d.last_update }), () => {})
    ask()
  }, [ask])

  const offered = check !== null && check !== 'failed' && check.update_available
  useEffect(() => { onOffer(offered) }, [offered, onOffer])
  const now = running?.version || (check && check !== 'failed' ? check.current_version : '')

  const update = async () => {
    if (!offered) return
    const version = check.latest_version
    if (!(await confirm({
      title: node ? t('settings.updateCard.askNode', { node, version }) : t('settings.updateCard.ask', { version }),
      description: t('settings.updateCard.askBody'),
      confirmLabel: t('settings.updateCard.do'),
    }))) return
    setStep('')
    setError('')
    setReason('')
    let outcome: 'none' | 'complete' | 'error' = 'none'
    const fail = (message: string) => {
      outcome = 'error'
      setError(message)
      setStep(null)
    }
    try {
      const result = await api.runUpdateStream((event) => {
        // No step: the cluster relay's error event, sent when the node's
        // stream broke under it.
        if (!event.step) {
          fail(event.message || t('settings.updateStep.error'))
          return
        }
        if (event.step === 'error') { fail(event.message); return }
        setStep(event.step)
        if (event.step === 'complete') {
          outcome = 'complete'
          // Bounded (5 min), and asked of the node that was updated, which is
          // not this manager when another is selected.
          waitForNodeBack({
            nodeId: api.currentNode,
            fromVersion: running?.version,
            onTimeout: () => {
              setStep(null)
              setError(t('settings.updateNoReturn'))
            },
          })
        }
      })
      if (result === 'up_to_date') {
        setStep(null)
        setCheck((prev) => (prev && prev !== 'failed' ? { ...prev, update_available: false } : prev))
        toast.success(t('settings.upToDate'))
      } else if (outcome === 'none') {
        // Neither complete nor error: the node went quiet mid-update.
        fail(t('settings.updateStreamCut'))
      }
    } catch (err: unknown) {
      // After complete the node restarting may cut the stream it had already
      // finished; after an error the error says more.
      if (outcome !== 'none') return
      const e = err as ApiError
      if (e?.status === undefined) {
        fail(t('settings.updateConnectionLost'))
        return
      }
      fail(e.message)
      if (e.code === 'CLUSTER_QUORUM' && e.serverMessage) setReason(e.serverMessage)
    }
  }

  const steps: Record<string, string> = {
    downloading: t('settings.updateStep.downloading'),
    verifying: t('settings.updateStep.verifying'),
    extracting: t('settings.updateStep.extracting'),
    replacing: t('settings.updateStep.replacing'),
    restarting: t('settings.updateStep.restarting'),
    complete: t('settings.updateStep.complete'),
  }
  const last = running?.last
  const date = last ? formatWhen(last.at, i18n.language) : ''
  const fellBack = !!last && last.from === running?.version && last.from !== last.to

  return (
    <section data-testid="panel-update" aria-labelledby="panel-update-title" className="space-y-3 rounded-2xl bg-card p-4 md:p-6">
      <h2 id="panel-update-title" className="text-heading font-semibold">{node ? t('settings.updateNode', { node }) : t('settings.updateCard.title')}</h2>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
        <p role="status" className="flex min-w-0 items-center gap-2 text-body">
          {step !== null ? <><Loader2 className="size-4 shrink-0 animate-spin text-primary" aria-hidden="true" />{step && (steps[step] ?? step)}</>
            : check === null ? t('settings.checking')
              : check === 'failed' ? t('settings.updateCard.unknown', { version: now })
                : offered ? <><ArrowUpCircle className="size-4 shrink-0 text-primary" aria-hidden="true" />{t('settings.updateCard.newer', { latest: check.latest_version, version: now })}</>
                  : <><Check className="size-4 shrink-0 text-success" aria-hidden="true" />{t('settings.updateCard.latest', { version: now })}</>}
        </p>
        {step === null && offered && <Button onClick={update}>{t('settings.updateCard.do')}</Button>}
        {step === null && check === 'failed' && <Button variant="outline" onClick={() => { setCheck(null); ask() }}>{t('settings.updateCard.again')}</Button>}
      </div>

      {error && (
        <div role="alert" className="flex items-start gap-2 text-body text-destructive">
          <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <div className="min-w-0 space-y-0.5 break-words">
            <p>{error}</p>
            {reason && <p className="text-muted-foreground">{reason}</p>}
          </div>
        </div>
      )}

      {offered && check.release_notes && (
        <details className="group">
          <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-body font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">
            {t('settings.updateCard.whatChanged')}
            <ChevronDown aria-hidden="true" className="size-4 text-muted-foreground group-open:rotate-180" />
          </summary>
          <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-xl bg-secondary/50 p-3 text-caption text-muted-foreground">{check.release_notes}</pre>
        </details>
      )}

      {last && (fellBack ? (
        <p className="break-words text-body text-warning">{t('settings.updateCard.fellBack', { date, to: last.to, from: last.from })} <code className="select-all font-mono text-caption">journalctl -u sfpanel -u "sfpanel-update-watchdog-*"</code></p>
      ) : last.to === running?.version && (
        <p className="text-caption text-muted-foreground">{t('settings.updateCard.last', { date, to: last.to, from: last.from })}</p>
      ))}
    </section>
  )
}
