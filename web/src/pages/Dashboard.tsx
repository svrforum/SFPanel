import { useState, useCallback, useMemo } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight } from 'lucide-react'
import { api } from '@/lib/api'
import { ProblemList } from '@/components/attention/ProblemList'
import { useDismissLines } from '@/components/attention/useDismissLines'
import { Button } from '@/components/ui/button'
import { useLiveMetrics } from '@/hooks/useLiveMetrics'
import { useServerAttention } from '@/hooks/useServerAttention'
import { fleetProblems, serverState, sourcesText } from '@/lib/attention'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ResourceCards } from '@/components/ResourceCards'
import MetricsChart from '@/components/MetricsChart'
import { usageText } from '@/lib/usage'
import { relativeSince } from '@/lib/relativeTime'
import { cn, formatDate, formatUptime } from '@/lib/utils'
import { containerHealth, compareForSummary, containerNeedsAttention, noDocker, type ContainerHealth } from '@/lib/containerState'
import { useOverview } from '@/hooks/useOverview'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import ResourceStatus from '@/components/ResourceStatus'
import DashboardSection from './dashboard/DashboardSection'

const CONTAINER_PILL: Record<ContainerHealth, string> = {
  running: 'bg-success/10 text-success', unhealthy: 'bg-warning/15 text-warning',
  restarting: 'bg-warning/15 text-warning', crashed: 'bg-destructive/10 text-destructive',
  stopped: 'bg-secondary text-muted-foreground',
}
type ChartRange = '1h' | '4h' | '12h' | '24h'
const CHART_RANGE_MS: Record<ChartRange, number> = {
  '1h': 3600000, '4h': 14400000, '12h': 43200000, '24h': 86400000,
}
// A server without Docker has no containers to report either: read as a failure,
// it kept "needs attention" on that dashboard for good.
const loadContainers = async () => {
  try {
    return (await api.getContainers()) ?? []
  } catch (e) {
    if (noDocker(e)) return []
    throw e
  }
}
const loadFilesystems = async () => (await api.getFilesystems()) ?? []
const loadBackup = async () => (await api.getBackupSchedule())?.schedule ?? null
const loadProcesses = async () => (await api.getTopProcesses()) ?? []
const loadInterfaces = async () => (await api.getNetworkInterfaces()) ?? []
const linkClass = 'inline-flex min-h-11 items-center gap-1 rounded-md px-2 text-caption font-medium text-primary hover:underline focus-visible:outline-2 focus-visible:outline-ring'

function SegmentedControl<T extends string>({ options, value, onChange, label }: {
  options: Array<{ value: T; label: string }>; value: T; onChange: (value: T) => void; label: string
}) {
  return <div role="group" aria-label={label} className="flex flex-wrap gap-1 rounded-lg bg-secondary/60 p-1">
    {options.map((opt) => <button key={opt.value} type="button" aria-pressed={value === opt.value} onClick={() => onChange(opt.value)}
      className={cn('min-h-11 min-w-11 rounded-md px-3 text-caption font-medium focus-visible:outline-2 focus-visible:outline-ring', value === opt.value ? 'bg-card text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground')}>
      {opt.label}
    </button>)}
  </div>
}

export default function Dashboard() {
  const { t, i18n } = useTranslation()
  const { href } = useServerScope()
  const overview = useOverview()
  const containers = usePolledResource(loadContainers, 30000)
  const filesystems = usePolledResource(loadFilesystems, 30000)
  const backup = usePolledResource(loadBackup, 60000)
  const processes = usePolledResource(loadProcesses, 10000)
  const interfaces = usePolledResource(loadInterfaces, 60000)
  const attention = useServerAttention()
  const [chartRange, setChartRange] = useState<ChartRange>('1h')
  const loadHistory = useCallback(async () => (await api.getMetricsHistory(chartRange)) ?? [], [chartRange])
  const history = usePolledResource(loadHistory, 30000)

  const live = useLiveMetrics(overview)
  const { metrics, at: metricsAt, fresh: liveFresh, clock } = live
  const hostInfo = overview.data?.host
  // The numbers come every two seconds; the first ones are the overview's own.
  const cutOff = !liveFresh && metricsAt != null && clock - metricsAt > 15_000
  const defaultIf = interfaces.data?.find((item) => item.is_default && item.state === 'up')
  const primaryIP = defaultIf?.addresses.find((item) => item.family === 'ipv4')?.address
  const liveUptime = hostInfo ? hostInfo.uptime + Math.max(0, Math.floor(((metrics?.timestamp ?? 0) - (overview.data?.metrics?.timestamp ?? 0)) / 1000)) : 0
  const updateAvailable = overview.data?.update_info?.update_available ? overview.data.update_info.latest_version : null

  const chartData = useMemo(() => (history.data ?? []).map((point) => ({ ts: point.time, cpu: point.cpu, memory: point.mem_percent, disk: point.disk_percent ?? null })), [history.data])
  // Use server time plus elapsed local time: stale history must leave a visible gap at the right.
  const chartEnd = Math.max(chartData.at(-1)?.ts ?? 0, metrics ? metrics.timestamp + Math.max(0, clock - (metricsAt ?? clock)) : clock)
  const chartXDomain = useMemo<[number, number]>(() => [chartEnd - CHART_RANGE_MS[chartRange], chartEnd], [chartEnd, chartRange])
  const filteredChartData = useMemo(() => chartData.filter((point) => point.ts >= chartXDomain[0]), [chartData, chartXDomain])
  const containerRows = useMemo(() => (containers.data ?? []).map((c) => ({
    id: c.Id, name: c.Names?.[0]?.replace(/^\//, '') || c.Id.slice(0, 12), startFailed: c.start_failed,
    health: containerHealth(c.State, c.Status, c.stop_requested, c.start_failed), attention: containerNeedsAttention(c.State, c.Status, c.stop_requested, c.start_failed, c.dismissed), cpu: c.cpu_avg_1h ?? null,
  })).sort(compareForSummary), [containers.data])
  const runningCount = containerRows.filter((c) => c.health === 'running').length
  const attentionCount = containerRows.filter((c) => c.attention).length
  const stoppedCount = containerRows.filter((c) => c.health === 'stopped' && !c.attention).length
  const backupConfig = backup.data
  const backupLabel = !backupConfig ? '—' : !backupConfig.enabled ? t('dashboard.backupDisabled') : backupConfig.last_status === 'error' ? t('dashboard.backupFailed') : backupConfig.last_run ? formatDate(backupConfig.last_run) : t('dashboard.backupNever')
  const backupFailed = backupConfig?.enabled && backupConfig.last_status === 'error'
  // The server's own answer, the one Home and the messages are made of.
  const { server, now, retry } = attention
  const problems = useMemo(() => fleetProblems([server]), [server])
  const dismiss = useDismissLines(attention, false)
  const answer = serverState(server)
  const unread = answer.kind === 'answered' ? sourcesText(answer.missing, t) : ''
  const unknown = answer.kind === 'old' ? t('dashboard.attentionOld')
    : server.load?.phase === 'error' ? t('dashboard.attentionUnread', { error: server.load.error })
    : unread && t('home.server.missing', { sources: unread })
  const failedSources = [overview, containers, filesystems, backup, processes, interfaces, history].filter((resource) => resource.error).length

  return (
    <div className="max-w-[1400px] space-y-4 md:space-y-5">
      <div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted-foreground">
          <span>{t('dashboard.ipAddress')} · {primaryIP || '—'}</span>
          <span>{t('dashboard.uptime')} · {hostInfo ? formatUptime(liveUptime, i18n.language) : '—'}</span>
        </div>
        {(overview.error || !overview.updatedAt) && <ResourceStatus resource={overview} label={t('dashboard.hostInfo')} />}
      </div>

      <ProblemList lines={problems} now={now} showServer={false} onDismiss={(line) => void dismiss([line])} />
      {(unknown || failedSources > 0) && <div className="space-y-1 text-caption text-muted-foreground">
        {unknown && <p className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="min-w-0 break-words">{unknown}</span>
          {answer.kind === 'old'
            ? <Link to={href('/settings?tab=system')} className={linkClass}>{t('home.headline.updatePanel')}<ArrowUpRight aria-hidden="true" className="size-3" /></Link>
            : <Button variant="outline" size="sm" onClick={retry}>{t('common.retry')}</Button>}
        </p>}
        {failedSources > 0 && <p>{t('dashboard.incompleteData', { count: failedSources })}</p>}
      </div>}

      <section id="resources" aria-label={t('dashboard.resources')}>
        <h2 className="sr-only">{t('dashboard.resources')}</h2>
        {cutOff && <p role="status" className="mb-2 text-body text-warning">{t('dashboard.liveLost', { ago: relativeSince(new Date(metricsAt).toISOString(), i18n.language, clock) })}</p>}
        <ResourceCards live={live} filesystems={filesystems.data} />
        {(filesystems.error || !filesystems.updatedAt) && <div className="mt-2"><ResourceStatus resource={filesystems} label={t('dashboard.disk')} /></div>}
      </section>

      <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-3">
        <DashboardSection id="resource-history" title={t('dashboard.chartTitle')} className="lg:col-span-2"
          summary={<>
            <ResourceStatus resource={history} />
            {filteredChartData.length > 0 && <p className="mt-1 md:hidden">{t('dashboard.historyPeak', {
              cpu: Math.max(...filteredChartData.map((point) => point.cpu)).toFixed(1),
              memory: Math.max(...filteredChartData.map((point) => point.memory)).toFixed(1),
            })}</p>}
          </>}>
          <div className="mb-3 flex justify-end" title={t('dashboard.historyHint')}>
            <SegmentedControl label={t('dashboard.chartRange')} options={(['1h', '4h', '12h', '24h'] as ChartRange[]).map((range) => ({ value: range, label: t(`dashboard.chartRange${range.toUpperCase()}`) }))} value={chartRange} onChange={setChartRange} />
          </div>
          {history.updatedAt != null && (filteredChartData.length > 0 ? <MetricsChart data={filteredChartData} title={t('dashboard.chartTitle')} xDomain={chartXDomain} /> : <p className="py-4 text-sm text-muted-foreground">{t('dashboard.noHistory')}</p>)}
        </DashboardSection>

        <section id="containers" aria-label={t('dashboard.dockerSummary')} className="min-w-0 rounded-2xl bg-card p-4 md:p-5">
          <div className="flex items-center justify-between gap-2"><h2 className="text-sm font-semibold">{t('dashboard.dockerSummary')}</h2><Link to="/docker/containers" className={linkClass}>{t('dashboard.viewAll')}</Link></div>
          <ResourceStatus resource={containers} />
          {containers.updatedAt != null && (containerRows.length === 0 ? <p className="mt-3 text-sm text-muted-foreground">{t('dashboard.noContainers')}</p> : <>
            <div className="my-3 grid grid-cols-3 gap-2 text-center">
              {[
                { count: runningCount, label: 'containersRunning', color: 'text-success' },
                { count: attentionCount, label: 'containersAttention', color: attentionCount ? 'text-warning' : 'text-muted-foreground' },
                { count: stoppedCount, label: 'containersStopped', color: 'text-muted-foreground' },
              ].map((item) => <div key={item.label} className="rounded-xl bg-secondary/50 py-2"><p className={cn('text-xl font-bold', item.color)}>{item.count}</p><p className="text-caption text-muted-foreground">{t(`dashboard.${item.label}`)}</p></div>)}
            </div>
            <ul className="divide-y divide-border">
              {containerRows.slice(0, 5).map((c) => <li key={c.id}><Link to={`/docker/containers?container=${encodeURIComponent(c.id)}`} className="flex min-h-11 items-center justify-between gap-2 rounded-md py-2 hover:bg-secondary/50 focus-visible:outline-2 focus-visible:outline-ring">
                <span className="min-w-0 truncate text-sm font-medium">{c.name}</span>
                <span className="flex shrink-0 items-center gap-1.5">
                  {c.cpu != null && <span title={t('dashboard.containerCpuAverage')} className="font-mono text-caption text-muted-foreground">{c.cpu.toFixed(1)}%</span>}
                  <span className={cn('rounded-full px-2 py-1 text-caption font-medium', CONTAINER_PILL[c.health])}>{c.startFailed ? t('dashboard.containerState.startFailed') : t(`dashboard.containerState.${c.health}`)}</span><ArrowUpRight className="size-3 text-muted-foreground" aria-hidden="true" />
                </span>
              </Link></li>)}
            </ul>
          </>)}
        </section>
      </div>

      <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-2">
        <section id="processes" aria-label={t('dashboard.topProcesses')} className="min-w-0 rounded-2xl bg-card p-4 md:p-5">
          <div className="flex items-center justify-between gap-2"><h2 className="text-sm font-semibold">{t('dashboard.topProcesses')}</h2><Link to="/processes" className={linkClass}>{t('dashboard.viewAll')}</Link></div>
          <ResourceStatus resource={processes} />
          {processes.updatedAt != null && ((processes.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('dashboard.noProcesses')}</p> : <Table>
            <TableHeader><TableRow><TableHead className="hidden sm:table-cell">{t('dashboard.pid')}</TableHead><TableHead>{t('dashboard.processName')}</TableHead><TableHead className="text-right">{t('dashboard.processCpu')}</TableHead><TableHead className="text-right">{t('dashboard.processMemory')}</TableHead></TableRow></TableHeader>
            <TableBody>{processes.data?.slice(0, 5).map((p) => <TableRow key={p.pid}>
              <TableCell className="hidden font-mono text-caption sm:table-cell">{p.pid}</TableCell><TableCell className="max-w-[120px] truncate text-sm" title={p.name}>{p.name}</TableCell>
              <TableCell className={cn("text-right font-mono text-caption", usageText(p.cpu))}>{p.cpu.toFixed(1)}%</TableCell><TableCell className="text-right font-mono text-caption">{p.memory.toFixed(1)}%</TableCell>
            </TableRow>)}</TableBody>
          </Table>)}
        </section>

        <DashboardSection id="server-details" title={t('dashboard.hostInfo')}>
          <ResourceStatus resource={overview} />
          {hostInfo && <dl className="grid grid-cols-2 gap-4">
            {[
              [t('dashboard.hostname'), hostInfo.hostname], [t('dashboard.os'), hostInfo.os],
              [t('dashboard.platform'), hostInfo.platform_name || `${hostInfo.platform} ${hostInfo.platform_version || ''}`], [t('dashboard.kernel'), hostInfo.kernel],
              [t('dashboard.cpuCores'), hostInfo.num_cpu],
            ].map(([label, value]) => <div key={label} className="min-w-0"><dt className="text-caption text-muted-foreground">{label}</dt><dd className="mt-1 break-all text-sm font-medium">{value}</dd></div>)}
          </dl>}
          {interfaces.error && <div className="mt-3"><ResourceStatus resource={interfaces} label={t('dashboard.ipAddress')} /></div>}
        </DashboardSection>
      </div>

      <section aria-label={t('dashboard.backupLabel')} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-border pt-3">
        <div><Link to={href('/settings?tab=system')} className={linkClass}>{t('dashboard.backupLabel')} · <span className={backupFailed ? 'text-destructive' : ''}>{backupLabel}</span><ArrowUpRight className="size-3" aria-hidden="true" /></Link><ResourceStatus resource={backup} /></div>
        {updateAvailable && <Link to={href('/settings?tab=system')} className={linkClass}>{t('dashboard.updateBanner', { version: updateAvailable })}<ArrowUpRight className="size-3 shrink-0" aria-hidden="true" /></Link>}
      </section>
    </div>
  )
}
