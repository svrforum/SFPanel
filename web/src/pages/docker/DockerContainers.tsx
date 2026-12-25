import { useState, useEffect, useCallback, useMemo, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'
import { Play, Square, RotateCw, Trash2, RefreshCw, Terminal, Info, Cpu, MemoryStick, ChevronRight, ChevronDown, Layers, Pause, CheckSquare, Activity, Box, AlertCircle, ChevronsDownUp, ChevronsUpDown, MoreHorizontal, ScrollText, Sparkles } from 'lucide-react'
import { toast } from 'sonner'
import { containerNeedsAttention } from '@/lib/containerState'
import { runEach } from '@/pages/docker/stackStream'
import { ContainerLine, ContainerLines } from '@/components/docker/ContainerLine'
import { ContainerStateBadge } from '@/components/docker/ContainerStateBadge'
import DockerPrune from '@/components/docker/DockerPrune'
import { PortChips } from '@/components/docker/PortChips'
import { useDockerResource } from '@/hooks/useDockerResource'
import { usePortHost } from '@/hooks/usePortHost'
import { useServerScope } from '@/hooks/useServerScope'
import { PageActions } from '@/components/PageActions'
import ResourceStatus from '@/components/ResourceStatus'
import { api } from '@/lib/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import ContainerInspect from '@/components/docker/ContainerInspect'
import { CreateContainerDialog } from '@/pages/docker/components/CreateContainerDialog'
import { matchesPort, nodeContents, PROJECT_LABEL, stackInPart, type RunningContainer, type RunningStack } from '@/lib/running'
import { problemText } from '@/pages/running/words'
import type { Container, ContainerStatsResult } from '@/types/api'

import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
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
import { SearchField } from '@/components/SearchField'
import { EmptyState } from '@/components/EmptyState'

function formatContainerName(names: string[]): string {
  if (!names || names.length === 0) return 'unknown'
  return names[0].replace(/^\//, '')
}

// Container stats display in table rows — receives stats from batch polling
function ContainerStatsCell({ containerId, stats, state }: { containerId: string; stats?: ContainerStatsResult; state: string }) {
  if (state !== 'running' || !stats) return null

  return (
    <div className="flex items-center gap-2 text-caption whitespace-nowrap">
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

type ActionKey = 'logs' | 'shell' | 'start' | 'stop' | 'restart' | 'pause' | 'unpause' | 'inspect' | 'delete'
interface ContainerAction {
  key: ActionKey
  icon: ReactNode
  label: string
  run: () => void
  disabled?: boolean
}

/**
 * What can be done with one container: the ones the list names stand on the
 * line, in the order it names them, and the rest behind its dots.
 */
function ContainerActions({ name, actions, shown, words }: { name: string; actions: ContainerAction[]; shown: ActionKey[]; words?: boolean }) {
  const { t } = useTranslation()
  const front = shown.flatMap((key) => actions.filter((a) => a.key === key))
  const rest = actions.filter((a) => !shown.includes(a.key))
  return (
    <>
      {front.map((a) => words ? (
        <Button key={a.key} variant="outline" size="sm" disabled={a.disabled} onClick={a.run}>{a.icon}{a.label}</Button>
      ) : (
        <Button key={a.key} variant="ghost" size="icon-sm" title={a.label} aria-label={a.label} disabled={a.disabled} onClick={a.run}>{a.icon}</Button>
      ))}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label={t('docker.containers.moreFor', { name })} title={t('common.moreActions')}><MoreHorizontal /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {rest.map((a) => (
            <DropdownMenuItem key={a.key} disabled={a.disabled} variant={a.key === 'delete' ? 'destructive' : 'default'} onSelect={a.run}>{a.icon}{a.label}</DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  )
}

// A stack's row: its name folds it, and the stack's own page is one press
// away. Stopping and starting a stack is that page's.
function StackGroupHeader({ stack, collapsed, onToggle, to }: { stack: RunningStack; collapsed: boolean; onToggle: () => void; to?: string }) {
  const { t } = useTranslation()
  return (
    <div className="flex min-w-0 items-center gap-2 px-1">
      <button
        type="button"
        aria-expanded={!collapsed}
        onClick={onToggle}
        className="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {collapsed ? <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" /> : <ChevronDown className="h-4 w-4 shrink-0 text-muted-foreground" />}
        <Layers className="h-4 w-4 shrink-0 text-primary" />
        <span className="min-w-0 text-body font-semibold break-all">{stack.name}</span>
        {/* Amber only when something is wrong: a stack with a job that is done is always short of one. */}
        <span className={`inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-caption font-medium ${
          stack.state === 'running' ? 'bg-success/10 text-success'
            : stackInPart(stack) ? 'bg-warning/10 text-warning'
            : 'bg-secondary text-muted-foreground'
        }`}>
          {stack.running}/{stack.total}
        </span>
      </button>
      {to && <Link to={to} aria-label={t('docker.containers.openStackNamed', { name: stack.name })} className="inline-flex min-h-11 shrink-0 items-center rounded-md px-2 text-caption font-semibold text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{t('running.attention.openStack')}</Link>}
    </div>
  )
}

const loadContainers = () => api.getContainers()
const loadProjects = () => api.getComposeProjects()

const badgeOf = (c: Container) => <ContainerStateBadge state={c.State} status={c.Status} stopRequested={c.stop_requested} startFailed={c.start_failed} dismissed={c.dismissed} />

const rowNeedsAttention = (c: Container) => containerNeedsAttention(c.State, c.Status, c.stop_requested, c.start_failed, c.dismissed)
const isStopped = (c: Container) => ['exited', 'created'].includes(c.State) && !rowNeedsAttention(c)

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
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const host = usePortHost()
  const { href } = useServerScope()
  const [searchParams, setSearchParams] = useSearchParams()
  const { data: containers, loading, error, refresh: fetchContainers, updatedAt } = useDockerResource(loadContainers, 15000)
  // Which of the stacks the panel has a page for. Without the answer the rows
  // are the same, short of the way there.
  const { data: projects } = useDockerResource(loadProjects, 15000)
  const [actionLoading, setActionLoading] = useState<string | null>(null)
  const [selectedContainer, setSelectedContainer] = useState<Container | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailTab, setDetailTab] = useState<string>('inspect')
  const [searchQuery, setSearchQuery] = useState(searchParams.get('search') ?? '')
  const [filterState, setFilterState] = useState<'all' | 'running' | 'stopped'>('all')
  const [expandedStacks, setExpandedStacks] = useState<Set<string>>(() => new Set(readExpandedStacks()))
  const [statsMap, setStatsMap] = useState<Record<string, ContainerStatsResult>>({})
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [batchMode, setBatchMode] = useState(false)
  const [pruneOpen, setPruneOpen] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)

  // Dashboard links resolve after the list loads, without opening an unrelated container.
  // The running board's "view logs" adds tab=logs to open the logs tab.
  const linkedId = searchParams.get('container')
  const linkedContainer = linkedId ? containers.find((container) => container.Id.startsWith(linkedId)) : undefined
  // Something is wrong with it: what it wrote last says why.
  const firstTab = (c: Container) => (rowNeedsAttention(c) ? 'logs' : 'inspect')
  const linkedTab = searchParams.get('tab') === 'logs' || !linkedContainer ? 'logs' : firstTab(linkedContainer)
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
    if (selectedIds.size === shownContainers.length) {
      setSelectedIds(new Set())
    } else {
      setSelectedIds(new Set(shownContainers.map(c => c.Id)))
    }
  }

  const openDetail = (container: Container, tab = firstTab(container)) => {
    setSelectedContainer(container)
    setDetailTab(tab)
    setDetailOpen(true)
  }

  // The stacks as the stacks page and the running board tell them apart, and
  // every container as they read it.
  const contents = useMemo(() => nodeContents(projects, containers, host), [projects, containers, host])
  const known = useMemo(() => {
    const byId = new Map<string, { c: RunningContainer; stack?: RunningStack }>()
    for (const stack of contents.stacks) for (const c of stack.containers) byId.set(c.id, { c, stack })
    for (const c of contents.standalone) byId.set(c.id, { c })
    return byId
  }, [contents])

  const query = searchQuery.trim().toLowerCase()
  const shownContainers = containers.filter((c) => {
    // By the compose project too: its containers are often named without it
    // (container_name: grafana), and the running board opens a project the
    // panel does not manage by searching here for its name.
    const own = known.get(c.Id)
    const matchesSearch = query === '' ||
      [formatContainerName(c.Names), c.Image, c.Labels?.[PROJECT_LABEL] ?? '', own?.stack?.name ?? ''].some((text) => text.toLowerCase().includes(query)) ||
      (!!own && matchesPort(own.c, query))
    // What needs a look is not "stopped" here, as it is not on the dashboard.
    const matchesState = filterState === 'all' ||
      (filterState === 'running' && c.State === 'running') ||
      (filterState === 'stopped' && isStopped(c))
    return matchesSearch && matchesState
  })
  const attention = shownContainers.filter(rowNeedsAttention)
  const settled = new Map(shownContainers.filter((c) => !rowNeedsAttention(c)).map((c) => [c.Id, c]))
  // A container that needs a look stands in the first group alone; its stack
  // still counts it.
  const stacks = contents.stacks.flatMap((stack) => {
    const rows = stack.containers.flatMap((c) => settled.get(c.id) ?? [])
    return rows.length > 0 ? [{ stack, rows }] : []
  })
  const standalone = contents.standalone.flatMap((c) => settled.get(c.id) ?? [])

  useEffect(() => { writeExpandedStacks(expandedStacks) }, [expandedStacks])

  // A search or a filter shows what it found rather than leave it inside a
  // closed stack. A stack closed during one stays closed until it changes.
  const showAllStacks = searchQuery !== '' || filterState !== 'all'
  const searchKey = `${filterState}\n${searchQuery}`
  const [closedInSearch, setClosedInSearch] = useState<{ key: string; names: Set<string> }>({ key: '', names: new Set() })
  const searchClosed = closedInSearch.key === searchKey ? closedInSearch.names : new Set<string>()
  const isStackOpen = (name: string) => showAllStacks
    ? !searchClosed.has(name)
    : expandedStacks.has(name)

  const toggleStack = (name: string) => {
    if (showAllStacks) {
      const next = new Set(searchClosed)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      setClosedInSearch({ key: searchKey, names: next })
    } else if (isStackOpen(name)) {
      setExpandedStacks(prev => { const next = new Set(prev); next.delete(name); return next })
    } else {
      setExpandedStacks(prev => new Set(prev).add(name))
    }
  }

  const stackNames = stacks.map(({ stack }) => stack.name)
  const allStacksExpanded = stackNames.length > 0 && stackNames.every(isStackOpen)
  const toggleAllStacks = () => {
    if (allStacksExpanded) {
      setExpandedStacks(new Set())
    } else {
      setExpandedStacks(new Set(stackNames))
    }
  }

  const actionsOf = (c: Container): ContainerAction[] => {
    const working = actionLoading === c.Id
    const runs = c.State === 'running'
    return [
      { key: 'logs', icon: <ScrollText />, label: t('docker.containers.logs'), run: () => openDetail(c, 'logs') },
      { key: 'shell', icon: <Terminal />, label: t('docker.containers.shell'), run: () => openDetail(c, 'shell'), disabled: !runs },
      ...(runs || c.State === 'restarting'
        ? [{ key: 'stop' as const, icon: <Square />, label: t('docker.containers.stop'), run: () => { void confirmContainerAction('stop', c) }, disabled: working }]
        : c.State === 'paused'
          ? [{ key: 'unpause' as const, icon: <Play />, label: t('docker.containers.unpause'), run: () => { void handleUnpause(c.Id) }, disabled: working }]
          : [{ key: 'start' as const, icon: <Play />, label: t('docker.containers.start'), run: () => { void handleAction('start', c.Id) }, disabled: working }]),
      { key: 'restart', icon: <RotateCw />, label: t('docker.containers.restart'), run: () => { void confirmContainerAction('restart', c) }, disabled: working },
      ...(runs ? [{ key: 'pause' as const, icon: <Pause />, label: t('docker.containers.pause'), run: () => { void handlePause(c.Id) }, disabled: working }] : []),
      { key: 'inspect', icon: <Info />, label: t('docker.containers.inspect'), run: () => openDetail(c, 'inspect') },
      { key: 'delete', icon: <Trash2 />, label: t('common.delete'), run: () => { void confirmDelete(c) }, disabled: working },
    ]
  }

  const line = (c: Container) => {
    const own = known.get(c.Id)?.c
    const name = formatContainerName(c.Names)
    const wrong = rowNeedsAttention(c)
    return (
      <ContainerLine
        key={c.Id}
        name={name}
        onOpen={() => openDetail(c)}
        badge={badgeOf(c)}
        reason={own && problemText(own, t, i18n.language)}
        // Listed by its id when its name has moved on to a newer image.
        detail={c.Image.startsWith('sha256:') ? c.Image.slice(0, 19) : c.Image}
        ports={own?.ports ?? []}
        stats={wrong ? undefined : <ContainerStatsCell containerId={c.Id} stats={statsMap[c.Id]} state={c.State} />}
        lead={batchMode && <Checkbox aria-label={name} checked={selectedIds.has(c.Id)} onCheckedChange={() => toggleSelect(c.Id)} />}
        actions={(
          <ContainerActions
            name={name}
            actions={actionsOf(c)}
            shown={wrong ? ['logs', c.State === 'running' || c.State === 'restarting' ? 'restart' : 'start'] : ['logs', 'shell', 'start', 'stop', 'unpause', 'restart']}
            words={wrong}
          />
        )}
      />
    )
  }

  const filters = [
    { key: 'all', label: t('docker.containers.total'), count: containers.length },
    { key: 'running', label: t('docker.containers.running'), count: containers.filter(c => c.State === 'running').length },
    { key: 'stopped', label: t('docker.containers.stopped'), count: containers.filter(isStopped).length },
  ] as const

  const detail = detailContainer && known.get(detailContainer.Id)
  const detailReason = detail && problemText(detail.c, t, i18n.language)
  const detailUp = detailContainer?.State === 'running' || detailContainer?.State === 'restarting'

  return (
    <div className="space-y-4">
      <PageActions menu={(
        <>
          <DropdownMenuItem onSelect={() => { setBatchMode(!batchMode); setSelectedIds(new Set()) }}><CheckSquare />{batchMode ? t('docker.containers.batchEnd') : t('docker.containers.batchMode')}</DropdownMenuItem>
          {stackNames.length > 0 && !showAllStacks && (
            <DropdownMenuItem onSelect={toggleAllStacks}>
              {allStacksExpanded ? <ChevronsDownUp /> : <ChevronsUpDown />}
              {allStacksExpanded ? t('docker.containers.collapseAll') : t('docker.containers.expandAll')}
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onSelect={() => setCreateOpen(true)}><Box />{t('docker.create.button')}</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => setPruneOpen(true)}><Sparkles />{t('docker.prune.open')}</DropdownMenuItem>
        </>
      )} />

      {/* Search first: this screen is for finding a container and acting on it. */}
      <div className="flex flex-wrap items-center gap-2">
        <SearchField
          className="min-w-0 flex-1 basis-60 sm:max-w-xs"
          label={t('docker.containers.search')}
          placeholder={t('docker.containers.search')}
          value={searchQuery}
          onChange={setSearchQuery}
        />
        <div className="flex items-center gap-1">
          {filters.map((f) => (
            <Button key={f.key} variant="ghost" size="sm" aria-pressed={filterState === f.key} onClick={() => setFilterState(f.key)}>
              {f.label} <span className="tabular-nums">{f.count}</span>
            </Button>
          ))}
        </div>
      </div>

      {batchMode && (
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={toggleSelectAll}>{t('docker.improvements.selectVisible')}</Button>
          <span className="text-body text-muted-foreground">{t('docker.containers.selected', { count: selectedIds.size })}</span>
          {selectedIds.size > 0 && (
            <>
              <Button variant="outline" size="sm" onClick={() => handleBatchAction('start')} disabled={actionLoading === 'batch'}><Play />{t('docker.containers.batchStart')}</Button>
              <Button variant="outline" size="sm" onClick={() => handleBatchAction('stop')} disabled={actionLoading === 'batch'}><Square />{t('docker.containers.batchStop')}</Button>
              <Button variant="outline" size="sm" onClick={() => handleBatchAction('restart')} disabled={actionLoading === 'batch'}><RotateCw />{t('docker.containers.batchRestart')}</Button>
              <Button variant="destructive" size="sm" onClick={() => handleBatchAction('remove')} disabled={actionLoading === 'batch'}><Trash2 />{t('docker.containers.batchDelete')}</Button>
            </>
          )}
        </div>
      )}

      {!error && <ResourceStatus resource={{ loading, error: false, updatedAt, retry: fetchContainers }} />}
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

      {shownContainers.length === 0 && !loading && !error && (
        <EmptyState>{containers.length > 0 ? t('docker.containers.noResults') : t('docker.containers.empty')}</EmptyState>
      )}
      {attention.length > 0 && (
        <section className="space-y-2">
          <h2 className="px-1 text-body font-semibold">{t('docker.containers.attention', { count: attention.length })}</h2>
          <ContainerLines>{attention.map(line)}</ContainerLines>
        </section>
      )}
      {stacks.length > 0 && (
        <div className="space-y-1">
          {stacks.map(({ stack, rows }) => {
            const collapsed = !isStackOpen(stack.name)
            return (
              <div key={`${stack.managed}-${stack.name}`}>
                <StackGroupHeader
                  stack={stack}
                  collapsed={collapsed}
                  onToggle={() => toggleStack(stack.name)}
                  to={stack.managed ? href(`/docker/stacks/${encodeURIComponent(stack.name)}`) : undefined}
                />
                {!collapsed && <ContainerLines label={stack.name}>{rows.map(line)}</ContainerLines>}
              </div>
            )
          })}
        </div>
      )}
      {standalone.length > 0 && (
        <section className="space-y-2">
          {stacks.length > 0 && <h2 className="px-1 text-body font-semibold text-muted-foreground">{t('docker.containers.standalone')}</h2>}
          <ContainerLines label={t('docker.containers.standalone')}>{standalone.map(line)}</ContainerLines>
        </section>
      )}

      <DockerPrune open={pruneOpen} onOpenChange={setPruneOpen} only="containers" />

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
              {detailContainer && badgeOf(detailContainer)}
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
            <div className="flex flex-wrap items-center gap-2">
              {detailReason && <p className="min-w-0 basis-full text-body text-destructive">{detailReason}</p>}
              <Button variant="outline" size="sm" disabled={actionLoading === detailContainer.Id} onClick={() => { if (detailUp) void confirmContainerAction('restart', detailContainer); else void handleAction('start', detailContainer.Id) }}>
                {detailUp ? <RotateCw /> : <Play />}
                {detailUp ? t('docker.containers.restart') : t('docker.containers.start')}
              </Button>
              {detail?.stack?.managed && (
                <Button asChild variant="outline" size="sm">
                  <Link to={href(`/docker/stacks/${encodeURIComponent(detail.stack.name)}`)}><Layers />{t('running.attention.openStack')}</Link>
                </Button>
              )}
              {detail && <PortChips ports={detail.c.ports} />}
            </div>
          )}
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
                  <ScrollText className="h-3.5 w-3.5 mr-1" />
                  {t('docker.containers.logs')}
                </TabsTrigger>
                <TabsTrigger value="shell" disabled={detailContainer.State !== 'running'}>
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
                <ContainerLogs containerId={detailContainer.Id} running={detailContainer.State !== 'exited' && detailContainer.State !== 'created' && detailContainer.State !== 'dead'} />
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
