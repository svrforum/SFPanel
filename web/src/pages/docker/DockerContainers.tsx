import React, { useState, useEffect, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import { Play, Square, RotateCw, Trash2, RefreshCw, Terminal, Info, Cpu, MemoryStick, ChevronRight, ChevronDown, Layers, Pause, CheckSquare, Loader2, Activity, Box, AlertCircle, ChevronsDownUp, ChevronsUpDown } from 'lucide-react'
import { toast } from 'sonner'
import { containerNeedsAttention } from '@/lib/containerState'
import { relativeSince } from '@/lib/relativeTime'
import { runEach } from '@/pages/docker/stackStream'
import { ContainerStateBadge } from '@/components/docker/ContainerStateBadge'
import { useDockerResource } from '@/hooks/useDockerResource'
import ResourceStatus from '@/components/ResourceStatus'
import { api } from '@/lib/api'
import { formatDate } from '@/lib/utils'
import { useConfirm } from '@/components/ConfirmDialog'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import ContainerInspect from '@/components/docker/ContainerInspect'
import { CreateContainerDialog } from '@/pages/docker/components/CreateContainerDialog'
import type { Container, ContainerStatsResult } from '@/types/api'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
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
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Checkbox } from '@/components/ui/checkbox'
import ContainerLogs from '@/components/docker/ContainerLogs'
import ContainerShell from '@/components/docker/ContainerShell'
import { ContainerSparkline } from '@/components/docker/ContainerSparkline'
import { ContainerHistoryTab } from '@/components/docker/ContainerHistoryTab'
import { EmptyState } from '@/components/EmptyState'
import { SearchField } from '@/components/SearchField'

function formatPorts(ports: Container['Ports']): string {
  if (!ports || ports.length === 0) return '-'
  // Docker lists a port once per address it is bound on, so one published on
  // IPv4 and IPv6 came out twice.
  const once = (list: string[]) => [...new Set(list)].join(', ')
  return once(ports.filter((p) => p.PublicPort).map((p) => `${p.PublicPort}:${p.PrivatePort}/${p.Type}`))
    || once(ports.map((p) => `${p.PrivatePort}/${p.Type}`))
}

function formatContainerName(names: string[]): string {
  if (!names || names.length === 0) return 'unknown'
  return names[0].replace(/^\//, '')
}


// Container stats display in table rows — receives stats from batch polling
function ContainerStatsCell({ containerId, stats, state }: { containerId: string; stats?: ContainerStatsResult; state: string }) {
  if (state !== 'running' || !stats) {
    return <span className="text-muted-foreground text-caption">-</span>
  }

  return (
    <div className="flex items-center gap-2 text-caption whitespace-nowrap pr-2">
      <span className="inline-flex items-center gap-1">
        <Cpu className="h-3 w-3 text-blue-500" />
        <span className={stats.cpu_percent >= 85 ? 'text-destructive font-medium' : ''}>{stats.cpu_percent.toFixed(1)}%</span>
      </span>
      <ContainerSparkline containerId={containerId} metric="cpu" width={40} height={16} />
      <span className="inline-flex items-center gap-1">
        <MemoryStick className="h-3 w-3 text-purple-500" />
        <span className={stats.mem_percent >= 85 ? 'text-destructive font-medium' : ''}>{stats.mem_percent.toFixed(1)}%</span>
      </span>
    </div>
  )
}

// Shared prop shape for the row/card variants below
interface ContainerItemProps {
  container: Container
  actionLoading: string | null
  onDetail: (c: Container) => void
  onTerminal: (c: Container) => void
  onLogs: (c: Container) => void
  onStart: (id: string) => void
  onStop: (c: Container) => void
  onPause: (id: string) => void
  onUnpause: (id: string) => void
  onRestart: (c: Container) => void
  onDelete: (c: Container) => void
  t: (key: string, opts?: Record<string, unknown>) => string
}

// Extracted row component for reuse in grouped/standalone sections
function ContainerRow({
  container: c,
  actionLoading,
  onDetail,
  onTerminal,
  onStart,
  onStop,
  onPause,
  onUnpause,
  onRestart,
  onDelete,
  showService,
  statsMap,
  batchMode,
  selected,
  onToggleSelect,
  t,
}: ContainerItemProps & {
  showService?: boolean
  statsMap: Record<string, ContainerStatsResult>
  batchMode?: boolean
  selected?: boolean
  onToggleSelect?: (id: string) => void
}) {
  const { i18n } = useTranslation()
  const serviceName = c.Labels?.['com.docker.compose.service']
  return (
    <TableRow>
      {batchMode && (
        <TableCell className="w-10">
          <Checkbox
            checked={selected}
            onCheckedChange={() => onToggleSelect?.(c.Id)}
          />
        </TableCell>
      )}
      <TableCell
        className="font-medium cursor-pointer hover:underline overflow-hidden"
        onClick={() => onDetail(c)}
        tabIndex={0}
        role="button"
        onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onDetail(c) } }}
      >
        {/* Every cell clips to its column: a long name used to run on over
            the image and status beside it. The full text is in the title. */}
        <div className="truncate" title={formatContainerName(c.Names)}>{formatContainerName(c.Names)}</div>
        {showService && serviceName && (
          <div className="truncate text-caption text-muted-foreground font-normal" title={serviceName}>{serviceName}</div>
        )}
      </TableCell>
      <TableCell className="text-muted-foreground text-caption font-mono truncate" title={c.Image}>
        {c.Image}
      </TableCell>
      <TableCell className="overflow-hidden">{<ContainerStateBadge state={c.State} status={c.Status} stopRequested={c.stop_requested} startFailed={c.start_failed} dismissed={c.dismissed} />}</TableCell>
      <TableCell className="overflow-hidden">
        <ContainerStatsCell containerId={c.Id} stats={statsMap[c.Id]} state={c.State} />
      </TableCell>
      <TableCell className="text-muted-foreground text-caption font-mono truncate" title={formatPorts(c.Ports)}>
        {formatPorts(c.Ports)}
      </TableCell>
      <TableCell className="text-muted-foreground text-caption truncate max-lg:hidden" title={formatDate(c.Created)}>{relativeSince(new Date(c.Created * 1000).toISOString(), i18n.language)}</TableCell>
      <TableCell className="text-right whitespace-nowrap">
        <div className="flex items-center justify-end gap-1">
          <Button
            variant="ghost"
            size="icon-sm"
            title={t('docker.containers.inspect')}
            aria-label={t('docker.containers.inspect')}
            onClick={() => onDetail(c)}
          >
            <Info />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title={t('docker.containers.terminal')}
            aria-label={t('docker.containers.terminal')}
            onClick={() => onTerminal(c)}
          >
            <Terminal />
          </Button>
          {c.State === 'running' ? (
            <>
              <Button
                variant="ghost"
                size="icon-sm"
                title={t('docker.containers.pause')}
                aria-label={t('docker.containers.pause')}
                disabled={actionLoading === c.Id}
                onClick={() => onPause(c.Id)}
              >
                <Pause />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                title={t('docker.containers.stop')}
                aria-label={t('docker.containers.stop')}
                disabled={actionLoading === c.Id}
                onClick={() => onStop(c)}
              >
                <Square />
              </Button>
            </>
          ) : c.State === 'paused' ? (
            <Button
              variant="ghost"
              size="icon-sm"
              title={t('docker.containers.unpause')}
              aria-label={t('docker.containers.unpause')}
              disabled={actionLoading === c.Id}
              onClick={() => onUnpause(c.Id)}
            >
              <Play />
            </Button>
          ) : (
            <Button
              variant="ghost"
              size="icon-sm"
              title={t('docker.containers.start')}
              aria-label={t('docker.containers.start')}
              disabled={actionLoading === c.Id}
              onClick={() => onStart(c.Id)}
            >
              <Play />
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-sm"
            title={t('docker.containers.restart')}
            aria-label={t('docker.containers.restart')}
            disabled={actionLoading === c.Id}
            onClick={() => onRestart(c)}
          >
            <RotateCw />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title={t('common.delete')}
            aria-label={t('common.delete')}
            disabled={actionLoading === c.Id}
            onClick={() => onDelete(c)}
          >
            <Trash2 />
          </Button>
        </div>
      </TableCell>
    </TableRow>
  )
}

// Mobile card twin of ContainerRow — one component for both the stack-grouped
// (indented) and standalone lists, which used to be two copies of this JSX.
function MobileContainerCard({
  container: c,
  stats,
  actionLoading,
  onDetail,
  onTerminal,
  onLogs,
  onStart,
  onStop,
  onPause,
  onUnpause,
  onRestart,
  onDelete,
  grouped,
  batchMode, selected, onToggleSelect,
  t,
}: ContainerItemProps & {
  stats?: ContainerStatsResult
  grouped?: boolean
  batchMode?: boolean
  selected?: boolean
  onToggleSelect?: (id: string) => void
}) {
  return (
    <div className={`bg-card rounded-2xl p-4 ${grouped ? 'ml-4' : ''}`}>
      <div className="flex items-start justify-between gap-2">
        {batchMode && <label className="flex min-h-11 min-w-11 items-center justify-center"><Checkbox aria-label={formatContainerName(c.Names)} checked={selected} onCheckedChange={() => onToggleSelect?.(c.Id)} /></label>}
        <div role="button" tabIndex={0} className="min-w-0 flex-1 cursor-pointer rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0" onClick={() => onDetail(c)} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onDetail(c) } }}>
          <p className="text-body font-semibold truncate">
            {formatContainerName(c.Names)}
          </p>
          <p className="text-caption text-muted-foreground truncate mt-0.5">{c.Image}</p>
        </div>
        {<ContainerStateBadge state={c.State} status={c.Status} stopRequested={c.stop_requested} startFailed={c.start_failed} dismissed={c.dismissed} />}
      </div>
      {c.State === 'running' && stats && (
        <div className="flex items-center gap-3 text-caption mt-2">
          <span className="flex items-center gap-1">
            <Cpu className="h-3 w-3 text-blue-500" />
            <span className={stats.cpu_percent >= 85 ? 'text-destructive font-medium' : ''}>{stats.cpu_percent.toFixed(1)}%</span>
          </span>
          <span className="flex items-center gap-1">
            <MemoryStick className="h-3 w-3 text-purple-500" />
            <span className={stats.mem_percent >= 85 ? 'text-destructive font-medium' : ''}>{stats.mem_percent.toFixed(1)}%</span>
          </span>
        </div>
      )}
      {c.Ports && c.Ports.length > 0 && formatPorts(c.Ports) !== '-' && (
        <p className="text-caption text-muted-foreground font-mono mt-2 truncate">
          {formatPorts(c.Ports)}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-1 mt-3">
        <Button variant="outline" onClick={() => onLogs(c)}>{t('docker.containers.logs')}</Button>
        <Button variant="outline" disabled={c.State !== 'running'} onClick={() => onTerminal(c)}><Terminal />{t('docker.containers.terminal')}</Button>
        <details className="w-full">
          <summary className="cursor-pointer py-3 text-sm text-muted-foreground">{t('common.actions')}</summary>
          <div className="flex flex-wrap gap-1">
        <Button variant="ghost" size="icon" aria-label={t('docker.containers.inspect')} onClick={() => onDetail(c)}><Info /></Button>
        {c.State === 'running' ? (
          <>
            <Button variant="ghost" size="icon" title={t('docker.containers.pause')} aria-label={t('docker.containers.pause')} disabled={actionLoading === c.Id} onClick={() => onPause(c.Id)}>
              <Pause />
            </Button>
            <Button variant="ghost" size="icon" title={t('docker.containers.stop')} aria-label={t('docker.containers.stop')} disabled={actionLoading === c.Id} onClick={() => onStop(c)}>
              <Square />
            </Button>
          </>
        ) : c.State === 'paused' ? (
          <Button variant="ghost" size="icon" title={t('docker.containers.unpause')} aria-label={t('docker.containers.unpause')} disabled={actionLoading === c.Id} onClick={() => onUnpause(c.Id)}>
            <Play />
          </Button>
        ) : (
          <Button variant="ghost" size="icon" title={t('docker.containers.start')} aria-label={t('docker.containers.start')} disabled={actionLoading === c.Id} onClick={() => onStart(c.Id)}>
            <Play />
          </Button>
        )}
        <Button variant="ghost" size="icon" title={t('docker.containers.restart')} aria-label={t('docker.containers.restart')} disabled={actionLoading === c.Id} onClick={() => onRestart(c)}>
          <RotateCw />
        </Button>
        <Button variant="ghost" size="icon" title={t('common.delete')} aria-label={t('common.delete')} disabled={actionLoading === c.Id} onClick={() => onDelete(c)}>
          <Trash2 />
        </Button>
          </div>
        </details>
      </div>
    </div>
  )
}

// Inner header row for a compose-stack group (chevron + name + count + action
// strip) — shared between the mobile card wrapper and the desktop TableRow.
function StackGroupHeader({
  stackName,
  running,
  total,
  collapsed,
  loading,
  onToggle,
  onUp,
  onDown,
  onRestart,
  t,
}: {
  stackName: string
  running: number
  total: number
  collapsed: boolean
  loading: boolean
  onToggle: () => void
  onUp: () => void
  onDown: () => void
  onRestart: () => void
  t: (key: string, opts?: Record<string, unknown>) => string
}) {
  // The toggle is its own button beside the actions, not a wrapper around
  // them: Enter on a nested "stop" used to fold the stack instead.
  return (
    <div className="flex items-center gap-2 min-w-0">
      <button
        type="button"
        aria-expanded={!collapsed}
        onClick={onToggle}
        className="flex min-w-0 flex-1 items-center gap-2 self-stretch rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
      >
        {collapsed ? (
          <ChevronRight className="h-4 w-4 text-muted-foreground shrink-0" />
        ) : (
          <ChevronDown className="h-4 w-4 text-muted-foreground shrink-0" />
        )}
        <Layers className="h-4 w-4 text-primary shrink-0" />
        <span className="min-w-0 text-body font-semibold break-all">{stackName}</span>
        {/* The stacks screen's colours: green only when everything runs. */}
        <span className={`inline-flex shrink-0 items-center px-2 py-0.5 rounded-full text-caption font-medium ${
          total > 0 && running === total ? 'bg-success/10 text-success'
            : running > 0 ? 'bg-warning/10 text-warning'
            : 'bg-secondary text-muted-foreground'
        }`}>
          {running}/{total}
        </span>
      </button>
      <div className="flex items-center gap-1 shrink-0">
        {running === 0 ? (
          <Button
            variant="ghost"
            size="icon"
            title={t('docker.compose.up')}
            aria-label={t('docker.compose.up')}
            disabled={loading}
            onClick={onUp}
          >
            {loading ? <Loader2 className="animate-spin" /> : <Play />}
          </Button>
        ) : (
          <Button
            variant="ghost"
            size="icon"
            title={t('docker.improvements.stop')}
            aria-label={t('docker.improvements.stop')}
            disabled={loading}
            onClick={onDown}
          >
            {loading ? <Loader2 className="animate-spin" /> : <Square />}
          </Button>
        )}
        <Button
          variant="ghost"
          size="icon"
          title={t('docker.containers.restart')}
          aria-label={t('docker.containers.restart')}
          disabled={loading}
          onClick={onRestart}
        >
          <RotateCw />
        </Button>
      </div>
    </div>
  )
}

const loadContainers = () => api.getContainers()

const rowNeedsAttention = (c: Container) => containerNeedsAttention(c.State, c.Status, c.stop_requested, c.start_failed, c.dismissed)

// Stacks start collapsed: a busy host lists dozens of containers, and opening
// every stack at once made the page hard to read. The ones a viewer opens
// are remembered in this browser only; storage that is missing or blocked
// just means they start collapsed again.
const EXPANDED_STACKS_KEY = 'sfpanel_docker_expanded_stacks'

function readExpandedStacks(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(EXPANDED_STACKS_KEY) ?? '[]')
    return Array.isArray(saved) ? saved.filter((name): name is string => typeof name === 'string') : []
  } catch {
    return []
  }
}

function writeExpandedStacks(names: Set<string>) {
  try {
    localStorage.setItem(EXPANDED_STACKS_KEY, JSON.stringify([...names]))
  } catch {
    // Blocked storage: stacks still open and close, they are just not remembered.
  }
}

export default function DockerContainers() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const [searchParams, setSearchParams] = useSearchParams()
  const { data: containers, loading, error, refresh: fetchContainers, updatedAt } = useDockerResource(loadContainers, 15000)
  const [actionLoading, setActionLoading] = useState<string | null>(null)
  const [selectedContainer, setSelectedContainer] = useState<Container | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailTab, setDetailTab] = useState<string>('inspect')
  const [searchQuery, setSearchQuery] = useState(searchParams.get('search') ?? '')
  const [filterState, setFilterState] = useState<'all' | 'running' | 'stopped' | 'attention'>('all')
  const [expandedStacks, setExpandedStacks] = useState<Set<string>>(() => new Set(readExpandedStacks()))
  const [statsMap, setStatsMap] = useState<Record<string, ContainerStatsResult>>({})
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [batchMode, setBatchMode] = useState(false)
  const [stackActionLoading, setStackActionLoading] = useState<string | null>(null)
  const [createOpen, setCreateOpen] = useState(false)

  // Dashboard links resolve after the list loads, without opening an unrelated container.
  // The running board's "view logs" adds tab=logs to open the logs tab.
  const linkedId = searchParams.get('container')
  const linkedTab = searchParams.get('tab') === 'logs' ? 'logs' : 'inspect'
  const linkedContainer = linkedId ? containers.find((container) => container.Id.startsWith(linkedId)) : undefined
  const detailContainer = linkedContainer ?? containers.find(c => c.Id === selectedContainer?.Id) ?? selectedContainer
  // The first list dropped a link this server lacks: the notice says so until dismissed.
  const [linkDropped, setLinkDropped] = useState(false)
  const closeDetail = (open: boolean) => {
    setDetailOpen(open)
    if (!open) setLinkDropped(false)
    if (!open && linkedId) {
      const next = new URLSearchParams(searchParams)
      next.delete('container')
      next.delete('tab')
      setSearchParams(next, { replace: true })
    }
  }

  // The first list after mount says whether this server has the container the
  // address names. Switching servers remounts the page, so a container the new
  // server lacks drops the parameter instead of a detail that cannot open, and
  // the notice still says why nothing opened.
  const linkChecked = useRef(false)
  useEffect(() => {
    if (linkChecked.current || loading) return
    linkChecked.current = true
    if (error || !linkedId || linkedContainer) return
    const next = new URLSearchParams(searchParams)
    next.delete('container')
    next.delete('tab')
    setSearchParams(next, { replace: true })
    setLinkDropped(true)
  }, [loading, error, linkedId, linkedContainer, searchParams, setSearchParams])

  // The locale confirm strings carry <strong> markup (from the old Trans-based
  // dialogs); useConfirm renders a plain string, so strip the tags.
  const confirmText = (key: string, values: Record<string, unknown>) =>
    t(key, values).replace(/<\/?strong>/g, '')

  // Batch poll stats for all running containers every 10 seconds; pauses while
  // the tab is hidden (useVisibleInterval handles visibilitychange).
  const fetchBatchStats = useCallback(async () => {
    if (!containers.some((c) => c.State === 'running')) {
      setStatsMap((prev) => (Object.keys(prev).length === 0 ? prev : {}))
      return
    }
    try {
      const results = await api.containerStatsBatch()
      const map: Record<string, ContainerStatsResult> = {}
      if (results) {
        for (const s of results) {
          map[s.id] = s
        }
      }
      setStatsMap(map)
    } catch {
      // ignore — stats are non-critical
    }
  }, [containers])

  useVisibleInterval(fetchBatchStats, 10000)

  // Refresh stats immediately when the container list changes (after actions)
  // instead of waiting out the polling interval.
  useEffect(() => {
    void fetchBatchStats()
  }, [fetchBatchStats])

  const handleAction = async (
    action: 'start' | 'stop' | 'restart',
    containerId: string
  ) => {
    setActionLoading(containerId)
    try {
      if (action === 'start') await api.startContainer(containerId)
      else if (action === 'stop') await api.stopContainer(containerId)
      else if (action === 'restart') await api.restartContainer(containerId)
      // One whole sentence per action: the action's own name used to be
      // dropped into a shared one ("컨테이너 stop 성공").
      const name = formatContainerName(containers.find((c) => c.Id === containerId)?.Names ?? [])
      toast.success(action === 'start' ? t('docker.containers.startDone', { name })
        : action === 'stop' ? t('docker.containers.stopDone', { name })
        : t('docker.containers.restartDone', { name }))
      await fetchContainers()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.containers.actionFailed')
      toast.error(message)
    } finally {
      setActionLoading(null)
    }
  }

  const confirmContainerAction = async (action: 'stop' | 'restart', c: Container) => {
    const ok = await confirm({
      title: action === 'stop' ? t('docker.containers.stopTitle') : t('docker.containers.restartTitle'),
      description: confirmText(
        action === 'stop' ? 'docker.containers.stopConfirm' : 'docker.containers.restartConfirm',
        { name: formatContainerName(c.Names) },
      ),
      confirmLabel: action === 'stop' ? t('docker.containers.stop') : t('docker.containers.restart'),
      danger: action === 'stop',
    })
    if (ok) await handleAction(action, c.Id)
  }

  const confirmDelete = async (c: Container) => {
    const ok = await confirm({
      title: t('docker.containers.deleteTitle'),
      description: confirmText('docker.containers.deleteConfirm', { name: formatContainerName(c.Names) }),
      confirmLabel: t('common.delete'),
      danger: true,
    })
    if (!ok) return
    setActionLoading(c.Id)
    try {
      await api.removeContainer(c.Id)
      toast.success(t('docker.containers.deleted'))
      await fetchContainers()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.containers.deleteFailed')
      toast.error(message)
    } finally {
      setActionLoading(null)
    }
  }

  const handlePause = async (id: string) => {
    setActionLoading(id)
    try {
      await api.pauseContainer(id)
      toast.success(t('docker.containers.paused'))
      await fetchContainers()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.containers.pauseFailed'))
    } finally {
      setActionLoading(null)
    }
  }

  const handleUnpause = async (id: string) => {
    setActionLoading(id)
    try {
      await api.unpauseContainer(id)
      toast.success(t('docker.containers.unpaused'))
      await fetchContainers()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.containers.unpauseFailed'))
    } finally {
      setActionLoading(null)
    }
  }



  // Deleting a stack is the stacks screen's: it removes the stack's folder,
  // compose file and .env as well, and its dialog says so.
  const handleStackAction = async (action: 'up' | 'down' | 'restart', stackName: string) => {
    setStackActionLoading(stackName)
    try {
      if (action === 'up') await api.composeUp(stackName)
      else if (action === 'down') await api.composeStop(stackName)
      else if (action === 'restart') {
        await api.composeStop(stackName)
        await api.composeUp(stackName)
      }
      toast.success(action === 'up' ? t('docker.compose.upSuccess', { name: stackName })
        : action === 'down' ? t('docker.compose.downSuccess', { name: stackName })
        : t('docker.containers.stackRestartDone', { name: stackName }))
      await fetchContainers()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.containers.stackActionFailed'))
    } finally {
      setStackActionLoading(null)
    }
  }

  const confirmStackAction = async (action: 'down' | 'restart', stackName: string) => {
    const ok = await confirm({
      title: action === 'down' ? t('docker.containers.stackDownTitle', { name: stackName }) : t('docker.containers.stackRestartTitle', { name: stackName }),
      description: action === 'down' ? t('docker.containers.stackDownConfirm') : t('docker.containers.stackRestartConfirm'),
      confirmLabel: action === 'down' ? t('docker.containers.stackDown') : t('docker.containers.stackRestart'),
      danger: action === 'down',
    })
    if (ok) await handleStackAction(action, stackName)
  }

  const nameOf = (id: string) => formatContainerName(containers.find((c) => c.Id === id)?.Names ?? [])

  const handleBatchAction = async (action: 'start' | 'stop' | 'restart' | 'remove') => {
    if (selectedIds.size === 0) return
    const ids = Array.from(selectedIds)
    // Stopping, restarting and removing take something away from every
    // container chosen (removal is forced, running or not), so the dialog
    // names each one first. Starting takes nothing away, as for one container.
    if (action !== 'start') {
      const count = ids.length
      const title = action === 'stop' ? t('docker.containers.batchStopTitle', { count })
        : action === 'restart' ? t('docker.containers.batchRestartTitle', { count })
        : t('docker.containers.batchDeleteTitle', { count })
      const ok = await confirm({
        title,
        description: (
          <span>
            {action === 'stop' ? t('docker.containers.batchStopConfirm')
              : action === 'restart' ? t('docker.containers.batchRestartConfirm')
              : t('docker.containers.batchDeleteConfirm')}
            <span className="mt-2 block max-h-40 space-y-0.5 overflow-y-auto font-mono text-caption">
              {ids.map((id) => <span key={id} className="block break-all">{nameOf(id)}</span>)}
            </span>
          </span>
        ),
        confirmLabel: title,
        danger: action !== 'restart',
      })
      if (!ok) return
    }
    setActionLoading('batch')
    try {
      const failed = await runEach(ids, (id) => action === 'start' ? api.startContainer(id)
        : action === 'stop' ? api.stopContainer(id)
        : action === 'restart' ? api.restartContainer(id)
        : api.removeContainer(id))
      const count = ids.length - failed.length
      // A failure is named, not folded into a count of everything attempted.
      if (failed.length > 0) {
        toast.error(t('docker.containers.batchFailed', { count: failed.length, names: failed.map(nameOf).join(', ') }))
      }
      if (count > 0) {
        toast.success(action === 'start' ? t('docker.containers.batchStartDone', { count })
          : action === 'stop' ? t('docker.containers.batchStopDone', { count })
          : action === 'restart' ? t('docker.containers.batchRestartDone', { count })
          : t('docker.containers.batchDeleteDone', { count }))
      }
      // Failed ones stay chosen, so the next try is one press away.
      setSelectedIds(new Set(failed))
      if (failed.length === 0) setBatchMode(false)
      await fetchContainers()
    } finally {
      setActionLoading(null)
    }
  }

  const toggleSelect = (id: string) => {
    setSelectedIds(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const toggleSelectAll = () => {
    if (selectedIds.size === filteredContainers.length) {
      setSelectedIds(new Set())
    } else {
      setSelectedIds(new Set(filteredContainers.map(c => c.Id)))
    }
  }

  const openDetail = (container: Container) => {
    setSelectedContainer(container)
    setDetailTab('inspect')
    setDetailOpen(true)
  }

  const openTerminal = (container: Container) => {
    setSelectedContainer(container)
    setDetailTab('shell')
    setDetailOpen(true)
  }

  // Filtered containers
  const filteredContainers = containers.filter((c) => {
    // By the compose project too: its containers are often named without it
    // (container_name: grafana), and the running board opens a project the
    // panel does not manage by searching here for its name.
    const matchesSearch = searchQuery === '' ||
      formatContainerName(c.Names).toLowerCase().includes(searchQuery.toLowerCase()) ||
      c.Image.toLowerCase().includes(searchQuery.toLowerCase()) ||
      (c.Labels?.['com.docker.compose.project'] ?? '').toLowerCase().includes(searchQuery.toLowerCase())
    const matchesState = filterState === 'all' ||
      (filterState === 'running' && c.State === 'running') ||
      (filterState === 'stopped' && ['exited', 'created'].includes(c.State)) ||
      (filterState === 'attention' && rowNeedsAttention(c))
    return matchesSearch && matchesState
  }).sort((a, b) => Number(rowNeedsAttention(b)) - Number(rowNeedsAttention(a)))

  // Group filtered containers by compose project
  const groupedContainers = (() => {
    const stacks = new Map<string, Container[]>()
    const standalone: Container[] = []
    for (const c of filteredContainers) {
      const project = c.Labels?.['com.docker.compose.project']
      if (project) {
        if (!stacks.has(project)) stacks.set(project, [])
        stacks.get(project)!.push(c)
      } else {
        standalone.push(c)
      }
    }
    // Sort stacks by name
    const sortedStacks = Array.from(stacks.entries()).sort((a, b) => a[0].localeCompare(b[0]))
    return { stacks: sortedStacks, standalone }
  })()

  useEffect(() => { writeExpandedStacks(expandedStacks) }, [expandedStacks])

  // A stack holding a container that needs attention starts open, so a
  // collapsed list never hides an unhealthy container. Decided once, on the
  // first load, and not remembered: closing it again sticks.
  const [attentionStacks, setAttentionStacks] = useState<Set<string> | null>(null)
  useEffect(() => {
    if (attentionStacks !== null || containers.length === 0) return
    setAttentionStacks(new Set(containers
      .filter(rowNeedsAttention)
      .map((c) => c.Labels?.['com.docker.compose.project'])
      .filter((name): name is string => !!name)))
  }, [containers, attentionStacks])

  // A search or a filter shows what it found rather than leave it inside a
  // closed stack. A stack closed during one stays closed until it changes.
  const showAllStacks = searchQuery !== '' || filterState !== 'all'
  const searchKey = `${filterState}\n${searchQuery}`
  const [closedInSearch, setClosedInSearch] = useState<{ key: string; names: Set<string> }>({ key: '', names: new Set() })
  const searchClosed = closedInSearch.key === searchKey ? closedInSearch.names : new Set<string>()
  const isStackOpen = (name: string) => showAllStacks
    ? !searchClosed.has(name)
    : expandedStacks.has(name) || !!attentionStacks?.has(name)

  const toggleStack = (name: string) => {
    if (showAllStacks) {
      const next = new Set(searchClosed)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      setClosedInSearch({ key: searchKey, names: next })
    } else if (isStackOpen(name)) {
      setExpandedStacks(prev => { const next = new Set(prev); next.delete(name); return next })
      setAttentionStacks(prev => { if (!prev?.has(name)) return prev; const next = new Set(prev); next.delete(name); return next })
    } else {
      setExpandedStacks(prev => new Set(prev).add(name))
    }
  }

  const stackNames = groupedContainers.stacks.map(([name]) => name)
  const allStacksExpanded = stackNames.length > 0 && stackNames.every(isStackOpen)
  const toggleAllStacks = () => {
    if (allStacksExpanded) {
      setExpandedStacks(new Set())
      setAttentionStacks(new Set())
    } else {
      setExpandedStacks(new Set(stackNames))
    }
  }

  // Shared action props for ContainerRow / MobileContainerCard
  const containerItemProps = {
    actionLoading,
    onDetail: openDetail,
    onTerminal: openTerminal,
    onLogs: (c: Container) => { setSelectedContainer(c); setDetailTab('logs'); setDetailOpen(true) },
    onStart: (id: string) => { void handleAction('start', id) },
    onStop: (c: Container) => { void confirmContainerAction('stop', c) },
    onPause: (id: string) => { void handlePause(id) },
    onUnpause: (id: string) => { void handleUnpause(id) },
    onRestart: (c: Container) => { void confirmContainerAction('restart', c) },
    onDelete: (c: Container) => { void confirmDelete(c) },
    t,
  }

  const runningCount = containers.filter(c => c.State === 'running').length
  const stoppedCount = containers.filter(c => ['exited', 'created'].includes(c.State)).length
  const attentionCount = containers.filter(rowNeedsAttention).length
  // The counts and "needs attention" all set the one filter, so they are one
  // row of pressed/unpressed buttons rather than cards plus a button below.
  const filters = [
    { key: 'all', label: t('docker.containers.total'), count: containers.length, tone: '' },
    { key: 'running', label: t('docker.containers.running'), count: runningCount, tone: 'text-success' },
    { key: 'stopped', label: t('docker.containers.stopped'), count: stoppedCount, tone: '' },
    { key: 'attention', label: t('docker.improvements.attention'), count: attentionCount, tone: attentionCount > 0 ? 'text-warning' : '' },
  ] as const

  return (
    <div className="space-y-4">
      {/* Search first: this screen is for finding a container and acting on it. */}
      <SearchField
        className="sm:max-w-xs"
        label={t('docker.containers.search')}
        placeholder={t('docker.containers.searchPlaceholder')}
        value={searchQuery}
        onChange={setSearchQuery}
      />

      <div className="grid grid-cols-4 gap-2 md:gap-3">
        {filters.map((f) => (
          <button
            key={f.key}
            type="button"
            aria-pressed={filterState === f.key}
            onClick={() => setFilterState(f.key)}
            className={`rounded-2xl p-2 md:p-4 text-left transition duration-200 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${filterState === f.key ? 'bg-primary/10 ring-2 ring-primary' : 'bg-card hover:card-shadow-hover'}`}
          >
            <span className={`block text-caption md:text-body ${f.tone || 'text-muted-foreground'}`}>{f.label}</span>
            <span className={`block text-base md:text-2xl font-bold mt-0.5 md:mt-1 ${f.tone}`}>{f.count}</span>
          </button>
        ))}
      </div>

      {/* Toolbar: wraps rather than squeezing its buttons. */}
      <div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-center gap-2">
        {batchMode && <Button variant="outline" className="md:hidden" onClick={toggleSelectAll}>{t('docker.improvements.selectVisible')}</Button>}
        {batchMode && selectedIds.size > 0 && (
          <div className="flex items-center gap-1 flex-wrap">
            <span className="text-body text-muted-foreground mr-1">
              {t('docker.containers.selected', { count: selectedIds.size })}
            </span>
            <Button variant="outline" size="sm" onClick={() => handleBatchAction('start')} disabled={actionLoading === 'batch'}>
              <Play />
              {t('docker.containers.batchStart')}
            </Button>
            <Button variant="outline" size="sm" onClick={() => handleBatchAction('stop')} disabled={actionLoading === 'batch'}>
              <Square />
              {t('docker.containers.batchStop')}
            </Button>
            <Button variant="outline" size="sm" onClick={() => handleBatchAction('restart')} disabled={actionLoading === 'batch'}>
              <RotateCw />
              {t('docker.containers.batchRestart')}
            </Button>
            <Button variant="destructive" size="sm" onClick={() => handleBatchAction('remove')} disabled={actionLoading === 'batch'}>
              <Trash2 />
              {t('docker.containers.batchDelete')}
            </Button>
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
          <p className="text-body text-muted-foreground mr-2 hidden sm:block">
            {t('docker.containers.count', { count: filteredContainers.length })}
          </p>
          <Button
            variant="outline"
            size="sm"
            aria-pressed={batchMode}
            onClick={() => { setBatchMode(!batchMode); setSelectedIds(new Set()) }}
           
          >
            <CheckSquare />
            {t('docker.containers.batchMode')}
          </Button>
          {stackNames.length > 0 && !showAllStacks && (
            <Button
              variant="outline"
              size="icon-sm"
              onClick={toggleAllStacks}
             
              title={allStacksExpanded ? t('docker.containers.collapseAll') : t('docker.containers.expandAll')}
              aria-label={allStacksExpanded ? t('docker.containers.collapseAll') : t('docker.containers.expandAll')}
            >
              {allStacksExpanded ? <ChevronsDownUp /> : <ChevronsUpDown />}
            </Button>
          )}
          {/* Not on a phone: the list refreshes itself every 15 seconds and a
              failed load offers its own retry. "New stack" is the stacks
              screen's own +. */}
          <Button variant="outline" size="sm" onClick={fetchContainers} disabled={loading} className="hidden md:inline-flex">
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            <span>{t('common.refresh')}</span>
          </Button>
          <Button variant="outline" size="sm" onClick={() => setCreateOpen(true)}>
            <Box />
            <span>{t('docker.create.button')}</span>
          </Button>
        </div>
      </div>

      <ResourceStatus resource={{ loading, error: !!error, updatedAt, retry: fetchContainers }} />
      {/* Load error / loading skeleton (first load only) */}
      {error ? (
        <div className="bg-destructive/10 text-destructive rounded-xl p-3 flex items-start gap-2">
          <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="text-body font-medium">{t('docker.containers.loadError')}</p>
            <p className="text-caption opacity-80 mt-0.5 break-words">{error}</p>
          </div>
          <Button variant="outline" size="sm" className="shrink-0" onClick={fetchContainers}>
            <RefreshCw className="h-3.5 w-3.5" />
            {t('common.retry')}
          </Button>
        </div>
      ) : loading && containers.length === 0 ? (
        <div className="bg-card rounded-2xl p-3 space-y-2">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-10 w-full rounded-xl" />
          ))}
        </div>
      ) : null}

      {/* Mobile card view */}
      {/* By the room there is, not by the window: a tablet beside the menu cut the buttons at the end of the table. */}
      <div className="@container">
      <div className="@min-[760px]:hidden space-y-2">
        {filteredContainers.length === 0 && !loading && !error && (
          <EmptyState>{searchQuery ? t('docker.containers.noResults') : t('docker.containers.empty')}</EmptyState>
        )}
        {/* Stack groups */}
        {groupedContainers.stacks.map(([stackName, stackContainers]) => {
          const isCollapsed = !isStackOpen(stackName)
          const stackRunning = stackContainers.filter(c => c.State === 'running').length
          const isStackLoading = stackActionLoading === stackName
          return (
            <React.Fragment key={`mobile-stack-${stackName}`}>
              <div className="bg-secondary/30 rounded-2xl p-3">
                <StackGroupHeader
                  stackName={stackName}
                  running={stackRunning}
                  total={stackContainers.length}
                  collapsed={isCollapsed}
                  loading={isStackLoading}
                  onToggle={() => toggleStack(stackName)}
                  onUp={() => { void handleStackAction('up', stackName) }}
                  onDown={() => { void confirmStackAction('down', stackName) }}
                  onRestart={() => { void confirmStackAction('restart', stackName) }}
                  t={t}
                />
              </div>
              {!isCollapsed && stackContainers.map((c) => (
                <MobileContainerCard
                  key={c.Id}
                  container={c}
                  stats={statsMap[c.Id]}
                  batchMode={batchMode} selected={selectedIds.has(c.Id)} onToggleSelect={toggleSelect}
                  grouped
                  {...containerItemProps}
                />
              ))}
            </React.Fragment>
          )
        })}
        {/* Standalone section header (only if stacks exist) */}
        {groupedContainers.stacks.length > 0 && groupedContainers.standalone.length > 0 && (
          <div className="px-1 py-2">
            <span className="text-body font-semibold text-muted-foreground">{t('docker.containers.standalone')}</span>
          </div>
        )}
        {/* Standalone containers */}
        {groupedContainers.standalone.map((c) => (
          <MobileContainerCard
            key={c.Id}
            container={c}
            stats={statsMap[c.Id]}
                  batchMode={batchMode} selected={selectedIds.has(c.Id)} onToggleSelect={toggleSelect}
            {...containerItemProps}
          />
        ))}
      </div>

      {/* Desktop table view */}
      <div className={`bg-card rounded-2xl overflow-hidden overflow-x-auto ${(error || loading) && containers.length === 0 ? 'hidden' : 'hidden @min-[760px]:block'}`}>
      <Table className="table-fixed w-full min-w-[760px]">
        <TableHeader>
          <TableRow className="border-border/50">
            {batchMode && (
              <TableHead className="w-10">
                <Checkbox
                  checked={filteredContainers.length > 0 && selectedIds.size === filteredContainers.length}
                  onCheckedChange={toggleSelectAll}
                />
              </TableHead>
            )}
            <TableHead className="text-caption w-[18%]">{t('docker.containers.name')}</TableHead>
            <TableHead className="text-caption w-[14%]">{t('docker.containers.image')}</TableHead>
            <TableHead className="text-caption w-[9%]">{t('docker.containers.status')}</TableHead>
            <TableHead className="text-caption w-[9%]">{t('docker.containers.resources')}</TableHead>
            <TableHead className="text-caption w-[10%]">{t('docker.containers.ports')}</TableHead>
            <TableHead className="text-caption w-[9%] max-lg:hidden">{t('common.created')}</TableHead>
            {/* The six row buttons at 32px, or 44px on a touch screen
                (index.css); a share of the width left them too narrow a
                column, and they ran over the date beside it. */}
            <TableHead className="text-right text-caption w-[232px] pointer-coarse:w-[300px]">{t('common.actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {filteredContainers.length === 0 && !loading && !error && (
            <TableRow>
              <TableCell colSpan={batchMode ? 8 : 7} className="text-center text-muted-foreground py-8">
                {searchQuery ? t('docker.containers.noResults') : t('docker.containers.empty')}
              </TableCell>
            </TableRow>
          )}
          {/* Stack groups */}
          {groupedContainers.stacks.map(([stackName, stackContainers]) => {
            const isCollapsed = !isStackOpen(stackName)
            const stackRunning = stackContainers.filter(c => c.State === 'running').length
            const isStackLoading = stackActionLoading === stackName
            return (
              <React.Fragment key={`stack-${stackName}`}>
                <TableRow className="bg-secondary/30 hover:bg-secondary/50 border-border/50">
                  <TableCell colSpan={batchMode ? 8 : 7}>
                    <StackGroupHeader
                      stackName={stackName}
                      running={stackRunning}
                      total={stackContainers.length}
                      collapsed={isCollapsed}
                      loading={isStackLoading}
                      onToggle={() => toggleStack(stackName)}
                      onUp={() => { void handleStackAction('up', stackName) }}
                      onDown={() => { void confirmStackAction('down', stackName) }}
                      onRestart={() => { void confirmStackAction('restart', stackName) }}
                          t={t}
                    />
                  </TableCell>
                </TableRow>
                {!isCollapsed && stackContainers.map((c) => (
                  <ContainerRow
                    key={c.Id}
                    container={c}
                    showService
                    statsMap={statsMap}
                    batchMode={batchMode}
                    selected={selectedIds.has(c.Id)}
                    onToggleSelect={toggleSelect}
                    {...containerItemProps}
                  />
                ))}
              </React.Fragment>
            )
          })}
          {/* Standalone section header (only if stacks exist) */}
          {groupedContainers.stacks.length > 0 && groupedContainers.standalone.length > 0 && (
            <TableRow className="bg-secondary/30 border-border/50">
              <TableCell colSpan={batchMode ? 8 : 7}>
                <div className="flex items-center gap-2">
                  <span className="text-body font-semibold text-muted-foreground">{t('docker.containers.standalone')}</span>
                </div>
              </TableCell>
            </TableRow>
          )}
          {/* Standalone containers */}
          {groupedContainers.standalone.map((c) => (
            <ContainerRow
              key={c.Id}
              container={c}
              statsMap={statsMap}
              batchMode={batchMode}
              selected={selectedIds.has(c.Id)}
              onToggleSelect={toggleSelect}
              {...containerItemProps}
            />
          ))}
        </TableBody>
      </Table>
      </div>
      </div>

      {/* Create container dialog */}
      <CreateContainerDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={fetchContainers}
      />

      {(linkDropped || (linkedId && !loading && !error && !linkedContainer)) && (
        <p role="status" className="rounded-lg border border-warning/30 p-3 text-sm text-muted-foreground">
          {t('dashboard.containerUnavailable')}
          <button type="button" onClick={() => closeDetail(false)} className="ml-2 min-h-11 rounded-md px-2 text-primary hover:underline focus-visible:outline-2 focus-visible:outline-ring">{t('dashboard.dismiss')}</button>
        </p>
      )}

      {/* Container detail dialog */}
      <Dialog open={detailOpen || !!linkedContainer} onOpenChange={closeDetail}>
        <DialogContent className="sm:max-w-4xl max-h-[90vh] overflow-y-auto overflow-x-hidden">
          <DialogHeader className="min-w-0">
            <DialogTitle className="flex items-center gap-2 min-w-0">
              {detailContainer && <ContainerStateBadge state={detailContainer.State} status={detailContainer.Status} stopRequested={detailContainer.stop_requested} startFailed={detailContainer.start_failed} dismissed={detailContainer.dismissed} />}
              <span className="truncate min-w-0">
                {detailContainer
                  ? formatContainerName(detailContainer.Names)
                  : 'Container'}
              </span>
            </DialogTitle>
            <DialogDescription className="font-mono text-caption truncate">
              {detailContainer?.Image} &middot; {detailContainer?.Id.substring(0, 12)}
            </DialogDescription>
          </DialogHeader>
          {detailContainer && (
            <Tabs defaultValue={linkedContainer ? linkedTab : detailTab} key={linkedContainer?.Id ?? detailTab}>
              <TabsList>
                <TabsTrigger value="inspect">
                  <Info className="h-3.5 w-3.5 mr-1" />
                  {t('docker.containers.inspect')}
                </TabsTrigger>
                <TabsTrigger value="history">
                  <Activity className="h-3.5 w-3.5 mr-1" />
                  {t('docker.containers.history', 'History')}
                </TabsTrigger>
                <TabsTrigger value="logs">
                  <Terminal className="h-3.5 w-3.5 mr-1" />
                  {t('docker.containers.logs')}
                </TabsTrigger>
                <TabsTrigger value="shell">
                  <Terminal className="h-3.5 w-3.5 mr-1" />
                  {t('docker.containers.shell')}
                </TabsTrigger>
              </TabsList>
              <TabsContent value="inspect">
                <ContainerInspect containerId={detailContainer.Id} />
              </TabsContent>
              <TabsContent value="history">
                <ContainerHistoryTab containerId={detailContainer.Id} />
              </TabsContent>
              <TabsContent value="logs">
                <ContainerLogs containerId={detailContainer.Id} />
              </TabsContent>
              <TabsContent value="shell">
                <ContainerShell containerId={detailContainer.Id} />
              </TabsContent>
            </Tabs>
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
