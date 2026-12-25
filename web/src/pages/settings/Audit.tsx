import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Trash2 } from 'lucide-react'
import { api } from '@/lib/api'
import { auditWords } from '@/lib/auditWords'
import { isAgent, isManager } from '@/lib/clusterNodes'
import { formatWhen } from '@/lib/relativeTime'
import { cn } from '@/lib/utils'
import { useServerScope } from '@/hooks/useServerScope'
import type { AuditKind, AuditLogsResponse } from '@/types/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { ListLoadState } from '@/components/ListLoadState'
import PaginationRow from '@/components/PaginationRow'
import { Button } from '@/components/ui/button'
import { ChoiceStrip } from '@/components/ui/choice-strip'

const LIMIT = 20

/** Who got in, from where, and who tried; then the shells that were opened, and what was changed. */
export default function Audit() {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const { nodes, current } = useServerScope()
  // An agent takes no sign-ins.
  const agent = !!current && isAgent(current)
  const [chosen, setChosen] = useState<AuditKind | null>(null)
  const kind: AuditKind = agent && (chosen ?? 'auth') === 'auth' ? 'shell' : chosen ?? 'auth'
  const [page, setPage] = useState(1)
  // With what it answers: rows of one kind are not shown under another.
  const [answer, setAnswer] = useState<{ kind: AuditKind; data: AuditLogsResponse } | null>(null)
  const [error, setError] = useState<string | null>(null)

  const latest = useRef(0)
  const load = useCallback(async () => {
    const ask = ++latest.current
    try {
      const data = await api.getAuditLogs(page, LIMIT, { kind })
      if (ask !== latest.current) return
      setAnswer({ kind, data })
      setError(null)
    } catch (err: unknown) {
      if (ask === latest.current) setError(err instanceof Error ? err.message : String(err))
    }
  }, [kind, page])
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load() }, [load])

  const clear = async () => {
    if (!(await confirm({
      title: t('settings.auditClearConfirm'), description: t('settings.auditClearConfirmDesc'), confirmLabel: t('settings.auditClear'), danger: true,
    }))) return
    try {
      await api.clearAuditLogs()
      toast.success(t('settings.auditCleared'))
      if (page === 1) await load()
      else setPage(1)
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('settings.auditClearFailed'))
    }
  }

  const shown = answer?.kind === kind ? answer.data : null
  const options: { value: AuditKind; label: string }[] = [
    ...(agent ? [] : [{ value: 'auth' as const, label: t('settings.audit.signIns') }]),
    { value: 'shell', label: t('settings.audit.terminals') },
    { value: 'change', label: t('settings.audit.changes') },
  ]
  return (
    <section aria-label={t('settings.tabAuditLog')} className="mt-2 space-y-3 rounded-2xl bg-card p-4 md:p-6">
      <ChoiceStrip label={t('settings.audit.kind')} value={kind} onChange={(next) => { setChosen(next); setPage(1); setError(null) }} options={options} />
      {kind === 'auth' && nodes.filter(isManager).length > 1 && <p className="text-caption text-muted-foreground">{t('settings.audit.thisServer')}</p>}
      {error && <ListLoadState loading={false} error={error} errorTitle={t('settings.auditLoadFailed')} onRetry={() => { setError(null); void load() }} />}
      {!shown ? (
        !error && <ListLoadState loading error={null} errorTitle={t('settings.auditLoadFailed')} onRetry={() => void load()} skeletonCount={3} />
      ) : shown.logs.length === 0 ? (
        <p className="py-4 text-body text-muted-foreground">{t('settings.auditLogEmpty')}</p>
      ) : (
        <ul className="divide-y divide-border">
          {shown.logs.map((entry) => {
            const refused = entry.status >= 400
            return (
              <li key={entry.id} className="py-2.5">
                <p className={cn('text-body break-all', refused ? 'font-medium text-destructive' : 'text-foreground')}>
                  {auditWords(entry, t)}{refused && kind === 'change' && ` · ${entry.status}`}
                </p>
                <p className="mt-0.5 break-all text-caption text-muted-foreground" title={new Date(entry.created_at).toLocaleString(i18n.language)}>
                  {/* The name that was typed says who was tried; there is one account otherwise. */}
                  {[formatWhen(entry.created_at, i18n.language), entry.ip, refused && kind === 'auth' && entry.username].filter(Boolean).join(' · ')}
                </p>
              </li>
            )
          })}
        </ul>
      )}
      {shown && (
        <PaginationRow page={page} total={shown.total} limit={LIMIT} label={t('settings.auditPage', { page, total: Math.ceil(shown.total / LIMIT) })} onPage={setPage} />
      )}
      {shown && (
        <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={clear}><Trash2 />{t('settings.auditClear')}</Button>
      )}
    </section>
  )
}
