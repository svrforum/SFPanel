import { useState, useCallback, useMemo } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { useFleetRunHref } from '@/hooks/useServerLinks'
import {
  Play,
  Square,
  RotateCw,
  FileText,
  Loader2,
  MoreHorizontal,
  Lock,
  ShieldAlert,
  ListChecks,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { ServiceAction, ServiceInfo, ServiceSettled } from '@/types/api'
import { cn } from '@/lib/utils'
import { useServerScope } from '@/hooks/useServerScope'
import { Button } from '@/components/ui/button'
import { Row, RowList } from '@/components/RowList'
import { ListLoadState, StaleListNote } from '@/components/ListLoadState'
import { useConfirm } from '@/components/ConfirmDialog'
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { StatusPill, type StatusPillTone } from '@/components/StatusPill'
import { ServiceDetailDialog } from '@/pages/services/components/ServiceDetailDialog'
import { bootLabelKey, isFailing, isHere, matchesFilter, sortServices, stateLabelKey, type ServiceFilter } from '@/pages/services/serviceState'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { EmptyState } from '@/components/EmptyState'
import { useListMotion } from '@/hooks/useListMotion'
import { SearchField } from '@/components/SearchField'

type Action = 'start' | 'enable' | ServiceAction

const isServiceAction = (a: Action): a is ServiceAction => a === 'stop' || a === 'restart' || a === 'disable'

const activeStateTone = (activeState: string, subState: string): StatusPillTone => {
  if (activeState === 'active' && subState === 'running') return 'success'
  if (activeState === 'failed' || subState === 'auto-restart') return 'destructive'
  if (activeState === 'activating' || activeState === 'deactivating') return 'warning'
  return 'muted'
}

export default function Services() {
  const { t } = useTranslation()
  const [allServices, setAllServices] = useState<ServiceInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatedAt, setUpdatedAt] = useState<number | null>(null)
  const [searchQuery, setSearchQuery] = useState('')
  const [filter, setFilter] = useState<ServiceFilter>('all')
  const [actionLoading, setActionLoading] = useState<string | null>(null)
  // ?service=<unit>, from Home and from a message, opens that unit's log.
  const [searchParams, setSearchParams] = useSearchParams()
  const [logService, setLogService] = useState<string | null>(searchParams.get('service'))
  const closeLog = () => {
    setLogService(null)
    if (searchParams.has('service')) {
      setSearchParams((params) => { params.delete('service'); return params }, { replace: true })
    }
  }
  // A unit the host needs: the action waits for its name to be typed.
  const [typedTarget, setTypedTarget] = useState<{ name: string; action: ServiceAction } | null>(null)
  const confirm = useConfirm()
  const fleet = useFleetRunHref()
  const { href } = useServerScope()

  // A failed poll keeps the list it has, under a note that stays until a poll
  // answers: a toast every 15 seconds said "action failed" for a list read.
  const fetchServices = useCallback(async () => {
    try {
      const data = await api.listServices()
      setAllServices((data.services || []).filter(isHere))
      setError(null)
      setUpdatedAt(Date.now())
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }, [])

  // Fetch on mount + every 15s while the tab is visible (paused when hidden).
  useVisibleInterval(fetchServices, 15000)
  const readAgain = () => {
    setLoading(true)
    void fetchServices()
  }

  // Client-side filtering: the search first, so each filter's count is what
  // choosing it would show.
  const searched = useMemo(() => {
    if (!searchQuery) return allServices
    const q = searchQuery.toLowerCase()
    return allServices.filter(
      (s) =>
        s.name.toLowerCase().includes(q) ||
        s.description.toLowerCase().includes(q)
    )
  }, [allServices, searchQuery])

  const filtered = useMemo(
    () => sortServices(searched.filter((s) => matchesFilter(s, filter)), filter),
    [searched, filter],
  )

  const narrowed = searchQuery !== '' || filter !== 'all'
  const clearFilters = () => {
    setSearchQuery('')
    setFilter('all')
  }

  const actionText = (action: ServiceAction, unit: string) => {
    switch (action) {
      case 'stop':
        return { title: t('services.stopTitle', { unit }), description: t('services.stopDesc', { unit }), label: t('services.stop') }
      case 'restart':
        return { title: t('services.restartTitle', { unit }), description: t('services.restartDesc', { unit }), label: t('services.restart') }
      case 'disable':
        return { title: t('services.disableTitle', { unit }), description: t('services.disableDesc', { unit }), label: t('services.disable') }
    }
  }

  // systemctl answers before a program that ends at once has ended, and a
  // stopped one can be started again by its socket: the state a moment later
  // is what is told.
  const settled = (name: string, r: ServiceSettled, done: string) => {
    if (r?.triggered_by?.length && r.active_state === 'inactive') {
      toast.warning(t('services.stoppedButTriggered', { units: r.triggered_by.join(', ') }))
    } else if (r?.active_state && isFailing({ active_state: r.active_state, sub_state: r.sub_state ?? '' })) {
      toast.error(t('services.startedAndStopped'), { action: { label: t('services.viewLogs'), onClick: () => setLogService(name) } })
    } else toast.success(done)
  }

  // typed is the unit's name as the operator typed it, for a unit the server
  // holds until it is (SERVICE_CONFIRM_REQUIRED).
  const runAction = async (name: string, action: Action, typed?: string) => {
    setActionLoading(`${name}:${action}`)
    try {
      switch (action) {
        case 'start':
          settled(name, await api.startService(name), t('services.startSuccess'))
          break
        case 'stop':
          settled(name, await api.stopService(name, typed), t('services.stopSuccess'))
          break
        case 'restart':
          settled(name, await api.restartService(name, typed), t('services.restartSuccess'))
          break
        case 'enable':
          await api.enableService(name)
          toast.success(t('services.enableSuccess'))
          break
        case 'disable':
          await api.disableService(name, typed)
          toast.success(t('services.disableSuccess'))
          break
      }
      setTypedTarget(null)
      await fetchServices()
    } catch (err: unknown) {
      const e = err as Error & { code?: string; details?: Record<string, string> }
      // A list from before the server knew the unit was critical: ask now.
      if (e.code === 'SERVICE_CONFIRM_REQUIRED' && isServiceAction(action) && !typed) {
        setTypedTarget({ name, action })
        return
      }
      setTypedTarget(null)
      let message = err instanceof Error ? err.message : t('services.actionFailed')
      if (e.code === 'SERVICE_PROTECTED' && e.details?.hint) {
        message += ' ' + t('services.protectedHint', { command: e.details.hint })
      }
      toast.error(message)
    } finally {
      setActionLoading(null)
    }
  }

  // Every stop, restart and disable is confirmed; a unit the host needs asks
  // for its name instead, and one the panel refuses goes straight to the
  // server for the reason.
  const handleAction = async (svc: ServiceInfo, action: Action) => {
    if (isServiceAction(action)) {
      const tier = svc.protection?.[action]
      if (tier === 'confirm') {
        setTypedTarget({ name: svc.name, action })
        return
      }
      if (tier !== 'refuse') {
        const text = actionText(action, svc.name)
        const ok = await confirm({ title: text.title, description: text.description, confirmLabel: text.label, danger: action !== 'restart' })
        if (!ok) return
      }
    }
    await runAction(svc.name, action)
  }

  // The marker beside a guarded action in the menu.
  const tierIcon = (svc: ServiceInfo, action: ServiceAction) => {
    const tier = svc.protection?.[action]
    if (tier === 'refuse') return <Lock className="h-3.5 w-3.5 ml-auto text-muted-foreground" aria-label={t('services.protectedLabel')} />
    if (tier === 'confirm') return <ShieldAlert className="h-3.5 w-3.5 ml-auto text-warning" aria-label={t('services.criticalLabel')} />
    return null
  }

  // Full action menu (start/stop/restart, boot enable/disable, logs) — shared
  // by the desktop table cell and the mobile card so both expose the same set.
  const renderActionsMenu = (svc: ServiceInfo) => (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t('services.actionsFor', { unit: svc.name })}
          disabled={actionLoading?.startsWith(svc.name + ':') || false}
        >
          {actionLoading?.startsWith(svc.name + ':') ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <MoreHorizontal className="h-4 w-4" />
          )}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onClick={() => handleAction(svc, 'start')} disabled={svc.active_state === 'active'}>
          <Play className="h-4 w-4 mr-2" />
          {t('services.start')}
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => handleAction(svc, 'stop')} disabled={svc.active_state === 'inactive'}>
          <Square className="h-4 w-4 mr-2" />
          {t('services.stop')}
          {tierIcon(svc, 'stop')}
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => handleAction(svc, 'restart')}>
          <RotateCw className="h-4 w-4 mr-2" />
          {t('services.restart')}
          {tierIcon(svc, 'restart')}
        </DropdownMenuItem>
        {fleet && (
          <DropdownMenuItem asChild>
            <Link to={fleet('builtin/service-restart', { service: svc.name })}>
              <ListChecks className="h-4 w-4 mr-2" />
              {t('cluster.tasks.fleet.restartOnMany')}
            </Link>
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        {svc.enabled === 'enabled' ? (
          <DropdownMenuItem onClick={() => handleAction(svc, 'disable')}>
            {t('services.disable')}
            {tierIcon(svc, 'disable')}
          </DropdownMenuItem>
        ) : svc.enabled === 'disabled' ? (
          <DropdownMenuItem onClick={() => handleAction(svc, 'enable')}>
            {t('services.enable')}
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={() => setLogService(svc.name)}>
          <FileText className="h-4 w-4 mr-2" />
          {t('services.viewLogs')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )

  // The state and boot badges in the filters' words; systemd's own word stays
  // as the title.
  const stateBadge = (svc: ServiceInfo) => {
    const raw = svc.sub_state || svc.active_state
    const key = stateLabelKey(svc.active_state, svc.sub_state)
    return (
      <StatusPill tone={activeStateTone(svc.active_state, svc.sub_state)}>
        <span title={raw}>{key ? t(key) : raw}</span>
      </StatusPill>
    )
  }
  const bootText = (svc: ServiceInfo) => {
    const key = bootLabelKey(svc.enabled)
    return key ? t(key) : svc.enabled
  }

  const emptyText = narrowed ? (
    <div className="space-y-3">
      <p>{t('services.noMatch')}</p>
      <Button variant="outline" size="sm" onClick={clearFilters}>
        {t('services.clearFilters')}
      </Button>
      {searchQuery && (
        <p className="text-caption">
          {t('services.notHere')}{' '}
          <Link to={href(`/docker/containers?search=${encodeURIComponent(searchQuery)}`)} className="font-semibold text-primary hover:underline">{t('services.lookInContainers')}</Link>
        </p>
      )}
    </div>
  ) : t('services.noServices')

  const filters: { key: ServiceFilter; labelKey: string }[] = [
    { key: 'all', labelKey: 'services.filterAll' },
    { key: 'running', labelKey: 'services.filterRunning' },
    { key: 'failed', labelKey: 'services.filterFailed' },
    { key: 'inactive', labelKey: 'services.filterInactive' },
  ]

  // Rows are seen to move when the list is sorted, filtered or changed.
  const rowsRef = useListMotion<HTMLUListElement>(filtered.map((svc) => svc.name).join('\n'))
  const failing = allServices.filter(isFailing).length

  return (
    <div className="space-y-4">
      <h2 className="sr-only">{t('layout.nav.services')}</h2>
      <StaleListNote resource={{ loading, error: error !== null, message: error ?? '', updatedAt, retry: readAgain }} />

      {allServices.length > 0 && (
        <p className={cn('px-1 text-body font-semibold', failing > 0 && 'text-destructive')}>{failing > 0 ? t('services.failedCount', { count: failing }) : t('services.noneFailed')}</p>
      )}
      <SearchField label={t('services.searchLabel')} placeholder={t('services.search')} value={searchQuery} onChange={setSearchQuery} />

      {/* Filter buttons, each with what choosing it would show */}
      <div className="flex flex-wrap items-center gap-2">
        {filters.map((f) => (
          <Button
            key={f.key}
            variant="outline"
            size="sm"
            aria-pressed={filter === f.key}
            onClick={() => setFilter(f.key)}
            className="h-7 text-caption"
          >
            {t(f.labelKey)}
            {f.key !== 'all' && <> <span className={cn('tabular-nums', f.key === 'failed' && searched.some(isFailing) && 'text-destructive')}>{searched.filter((s) => matchesFilter(s, f.key)).length}</span></>}
          </Button>
        ))}
      </div>

      {/* Load error / loading skeleton (first load only) */}
      {allServices.length === 0 && (
        <ListLoadState
          loading={loading}
          error={error}
          errorTitle={t('services.loadError')}
          onRetry={fetchServices}
        />
      )}

      {allServices.length > 0 && (filtered.length === 0 ? <EmptyState>{emptyText}</EmptyState> : (
        <RowList ref={rowsRef} label={t('layout.nav.services')}>
          {filtered.map((svc) => (
            <Row
              key={svc.name}
              id={svc.name}
              title={svc.name}
              value={stateBadge(svc)}
              meta={<>{svc.description !== svc.name && <>{svc.description} · </>}<span title={svc.enabled}>{t('services.bootLine', { state: bootText(svc) })}</span></>}
              actions={<>
                {isFailing(svc) && <Button variant="ghost" size="sm" aria-label={t('services.logsOf', { unit: svc.name })} onClick={() => setLogService(svc.name)}>{t('services.viewLogs')}</Button>}
                {renderActionsMenu(svc)}
              </>}
            />
          ))}
        </RowList>
      ))}

      {/* Log / unit / dependency dialog */}
      <ServiceDetailDialog serviceName={logService} onClose={closeLog} />

      {typedTarget && (
        <TypeToConfirmDialog
          open
          onOpenChange={(open) => { if (!open) setTypedTarget(null) }}
          title={actionText(typedTarget.action, typedTarget.name).title}
          description={t('services.criticalDesc', { unit: typedTarget.name })}
          confirmPhrase={typedTarget.name}
          confirmLabel={actionText(typedTarget.action, typedTarget.name).label}
          loading={actionLoading === `${typedTarget.name}:${typedTarget.action}`}
          onConfirm={() => runAction(typedTarget.name, typedTarget.action, typedTarget.name)}
        />
      )}
    </div>
  )
}
