import { useState, useCallback, useEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import {
  MoreHorizontal,
  OctagonX,
  Loader2,
  Cpu,
  MemoryStick,
  HardDrive,
  Pause,
  Play,
  Gauge,
  List,
  ListTree,
  CornerDownRight,
  ShieldAlert,
} from 'lucide-react'
import { toast } from 'sonner'
import { useVirtualizer } from '@tanstack/react-virtual'
import { api } from '@/lib/api'
import { cn, formatBytes } from '@/lib/utils'
import { usageFill, usageText } from '@/lib/usage'
import { useWebSocket } from '@/hooks/useWebSocket'
import { useIsMobile } from '@/hooks/useIsMobile'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ListLoadState, StaleListNote } from '@/components/ListLoadState'
import { StatusPill } from '@/components/StatusPill'
import type { Metrics, ProcessInfo } from '@/types/api'
import { clampNice, nicesAsListed, reniceStart, reniceToSend, statusLabelKey } from './processes/processView'
import {
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'
import { SearchField } from '@/components/SearchField'

type SortField = 'cpu' | 'memory' | 'pid' | 'name'
type ViewMode = 'list' | 'tree'
// Estimates only: every row is measured once drawn. A phone card wraps to as
// many lines as its width needs, and a fixed 68px row let the next card cover
// the wrapped lines.
const ROW_HEIGHT = 44
const CARD_HEIGHT = 76

// A process plus its computed tree depth (for flattened-DFS tree rendering).
type TreeRow = { proc: ProcessInfo; depth: number }

/** What a state means, for the few that mean something; asleep is what most programs are. */
const TOLD_STATES = new Set(['zombie', 'stop', 'blocked'])
const TERMINAL_UNIT = /^sfpanel-ai-\d+\.service$/

export default function Processes() {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const isMobile = useIsMobile()
  const [allProcesses, setAllProcesses] = useState<ProcessInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatedAt, setUpdatedAt] = useState<number | null>(null)
  const [searchQuery, setSearchQuery] = useState('')
  const [sortField, setSortField] = useState<SortField>('cpu')
  const [killTarget, setKillTarget] = useState<ProcessInfo | null>(null)
  const [killing, setKilling] = useState(false)
  const [reniceTarget, setReniceTarget] = useState<ProcessInfo | null>(null)
  const [reniceValue, setReniceValue] = useState<number | null>(null)
  const [renicing, setRenicing] = useState(false)
  const [viewMode, setViewMode] = useState<ViewMode>('list')
  const [sysMetrics, setSysMetrics] = useState<Metrics | null>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  // Names of the containers the list only knows by id, asked for once there is one.
  const [containers, setContainers] = useState<Record<string, string>>({})
  const anyContainer = allProcesses.some((p) => p.container)
  useEffect(() => {
    if (!anyContainer) return
    api.getContainers().then((list) => setContainers(Object.fromEntries((list ?? []).map((c) => [c.Id, (c.Names?.[0] ?? '').replace(/^\//, '')]))), () => {})
  }, [anyContainer])

  // Real-time metrics via WebSocket
  const onMetrics = useCallback((data: Metrics) => {
    setSysMetrics(data)
  }, [])

  useWebSocket({ url: '/ws/metrics', onMessage: onMetrics })

  // A failed poll keeps the list it has, under a note that stays until a poll
  // answers.
  const fetchProcesses = useCallback(async () => {
    try {
      const data = await api.listProcesses()
      const listed = data.processes || []
      const nices = nicesAsListed(listed.map((p) => p.nice))
      setAllProcesses(listed.map((p, i) => (p.nice === nices[i] ? p : { ...p, nice: nices[i] })))
      setError(null)
      setUpdatedAt(Date.now())
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }, [])

  // Fetch on mount + every 15s while the tab is visible (paused when hidden).
  useVisibleInterval(fetchProcesses, 15000)
  const readAgain = () => {
    setLoading(true)
    void fetchProcesses()
  }

  // Client-side filtering
  const filtered = useMemo(() => {
    if (!searchQuery) return allProcesses
    const q = searchQuery.toLowerCase()
    return allProcesses.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.command.toLowerCase().includes(q) ||
        p.user.toLowerCase().includes(q) ||
        String(p.pid) === q
    )
  }, [allProcesses, searchQuery])

  // Client-side sorting
  const sorted = useMemo(() => {
    const arr = [...filtered]
    switch (sortField) {
      case 'cpu':
        arr.sort((a, b) => b.cpu - a.cpu)
        break
      case 'memory':
        arr.sort((a, b) => b.memory - a.memory)
        break
      case 'pid':
        arr.sort((a, b) => a.pid - b.pid)
        break
      case 'name':
        arr.sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
        break
    }
    return arr
  }, [filtered, sortField])

  // Tree view: build a flattened depth-first parent→child ordering from the
  // (already search-filtered) set. Roots are processes whose ppid is not present
  // in the filtered set, or whose ppid is <= 1 (init/kernel). Children inherit
  // the active sort order among siblings.
  const treeRows = useMemo<TreeRow[]>(() => {
    if (viewMode !== 'tree') return []
    const present = new Set(filtered.map((p) => p.pid))
    const childrenByPpid = new Map<number, ProcessInfo[]>()
    for (const p of sorted) {
      const arr = childrenByPpid.get(p.ppid)
      if (arr) arr.push(p)
      else childrenByPpid.set(p.ppid, [p])
    }
    const roots = sorted.filter((p) => p.ppid <= 1 || !present.has(p.ppid))
    const rows: TreeRow[] = []
    const seen = new Set<number>()
    const visit = (proc: ProcessInfo, depth: number) => {
      if (seen.has(proc.pid)) return // guard against cycles
      seen.add(proc.pid)
      rows.push({ proc, depth })
      const kids = childrenByPpid.get(proc.pid)
      if (kids) for (const k of kids) visit(k, depth + 1)
    }
    for (const r of roots) visit(r, 0)
    // Any process not reached (e.g. orphaned by a cycle) is appended as a root.
    for (const p of sorted) if (!seen.has(p.pid)) visit(p, 0)
    return rows
  }, [viewMode, filtered, sorted])

  // Virtual scrolling for large process lists — both view modes share the
  // same virtualizer; tree mode just counts (and indexes into) treeRows.
  const rowVirtualizer = useVirtualizer({
    count: viewMode === 'tree' ? treeRows.length : sorted.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => (isMobile ? CARD_HEIGHT : ROW_HEIGHT),
    // A measured height belongs to the process, not to the place in the list:
    // the list is sorted again every refresh, and a height kept by index left
    // one card overlapping the next when a taller and a shorter one swapped.
    getItemKey: (i) => (viewMode === 'tree' ? treeRows[i]?.proc.pid : sorted[i]?.pid) ?? i,
    overscan: 20,
  })
  // Only the layout on screen is measured: the other one is display:none and
  // would measure every row as 0.
  const measureRow = rowVirtualizer.measureElement

  // Row lookup for the virtualizer, normalized to {proc, depth}.
  const rowAt = (index: number): TreeRow | undefined => {
    if (viewMode === 'tree') return treeRows[index]
    const proc = sorted[index]
    return proc ? { proc, depth: 0 } : undefined
  }

  const killGuarded = !!(killTarget?.vmid || killTarget?.protected || killTarget?.holds_sessions)

  const handleKill = async (signal: string) => {
    if (!killTarget) return
    setKilling(true)
    try {
      await api.killProcess(killTarget.pid, signal)
      toast.success(signal === 'TERM' ? t('processes.askedToEnd') : signal === 'KILL' ? t('processes.forcedToEnd') : signal === 'STOP' ? t('processes.pausedNow') : t('processes.resumedNow'))
      setKillTarget(null)
      await fetchProcesses()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('processes.killFailed')
      toast.error(message)
    } finally {
      setKilling(false)
    }
  }

  const openRenice = (proc: ProcessInfo) => {
    setReniceValue(reniceStart(proc.nice))
    setReniceTarget(proc)
  }

  // Only a value the operator picked is ever sent (see reniceToSend).
  const reniceNext = reniceTarget ? reniceToSend(reniceValue, reniceTarget.nice) : null
  const reniceCurrent = reniceTarget ? reniceStart(reniceTarget.nice) : null
  const stepNice = (by: number) =>
    setReniceValue((v) => clampNice((v ?? reniceCurrent ?? 0) + by))

  const handleRenice = async () => {
    if (!reniceTarget || reniceNext === null) return
    setRenicing(true)
    try {
      const nice = reniceNext
      await api.reniceProcess(reniceTarget.pid, nice)
      toast.success(t('processes.reniceSuccess', { pid: reniceTarget.pid, nice }))
      setReniceTarget(null)
      await fetchProcesses()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('processes.reniceFailed')
      toast.error(message)
    } finally {
      setRenicing(false)
    }
  }

  const stateBadge = (proc: ProcessInfo) => {
    const key = TOLD_STATES.has(proc.status) ? statusLabelKey(proc.status) : null
    return key && <StatusPill tone={proc.status === 'zombie' ? 'destructive' : 'warning'} className="shrink-0">{t(key)}</StatusPill>
  }

  /** What it belongs to, in words and as a link; nothing for the rest. */
  const ownerOf = (proc: ProcessInfo): { text: string; to?: string } | null => {
    if (proc.container) return { text: t('processes.inContainer', { name: containers[proc.container] || proc.container.slice(0, 12) }), to: href(`/docker/containers?container=${proc.container}`) }
    if (!proc.service) return null
    if (TERMINAL_UNIT.test(proc.service)) return { text: t('processes.inTerminal'), to: href('/terminal') }
    return { text: t('processes.inService', { name: proc.service.replace(/\.service$/, '') }), to: href(`/services?service=${encodeURIComponent(proc.service)}`) }
  }
  const ownerLine = (proc: ProcessInfo) => {
    const owner = ownerOf(proc)
    return owner && (owner.to ? <Link to={owner.to} className="rounded-sm text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{owner.text}</Link> : owner.text)
  }

  // A VM's QEMU process, one the Proxmox node cannot lose, or the tmux server
  // of the terminal sessions: the server refuses every signal to it but Resume.
  const guardBadge = (proc: ProcessInfo) => {
    if (!proc.vmid && !proc.protected && !proc.holds_sessions) return null
    return (
      <span className="inline-flex shrink-0 items-center gap-1 rounded-md bg-warning/10 px-1.5 py-0.5 text-caption font-medium text-warning">
        <ShieldAlert className="h-3 w-3" />
        {proc.vmid ? t('processes.vm', { vmid: proc.vmid }) : proc.holds_sessions ? t('processes.sessionsLabel') : t('processes.protectedLabel')}
      </span>
    )
  }

  const rowActions = (proc: ProcessInfo) => (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" className="shrink-0" aria-label={t('docker.containers.moreFor', { name: proc.name })} title={t('common.moreActions')}><MoreHorizontal /></Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={() => openRenice(proc)}><Gauge />{t('processes.reniceMenu')}</DropdownMenuItem>
        <DropdownMenuItem variant="destructive" onSelect={() => setKillTarget(proc)}><OctagonX />{t('processes.endMenu')}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )

  // Shared desktop table row; `depth` indents the name cell in tree mode.
  const renderDesktopRow = (proc: ProcessInfo, depth: number, index: number) => (
    <TableRow
      key={proc.pid}
      data-index={index}
      ref={isMobile ? undefined : measureRow}
      className="group"
    >
      <TableCell>
        <div className="flex items-start gap-1" style={{ paddingLeft: depth * 16 }}>
          {depth > 0 && (
            <CornerDownRight className="h-3 w-3 mt-0.5 shrink-0 text-muted-foreground/50" />
          )}
          <div className="min-w-0">
            <span className="inline-flex items-center gap-1.5">
              <span className="block max-w-[400px] truncate font-medium" title={proc.name}>{proc.name}</span>
              {guardBadge(proc)}
              {stateBadge(proc)}
            </span>
            {ownerOf(proc) && <p className="text-caption">{ownerLine(proc)}</p>}
            {proc.command !== proc.name && (
              <p className="text-caption text-muted-foreground truncate max-w-[400px]" title={proc.command}>
                {proc.command}
              </p>
            )}
          </div>
        </div>
      </TableCell>
      <TableCell className="text-caption">{proc.user}</TableCell>
      <TableCell className="w-20 text-right text-body tabular-nums"><span className={usageText(proc.cpu)}>{proc.cpu.toFixed(1)}%</span></TableCell>
      <TableCell className="w-28 text-right text-body tabular-nums" title={`${proc.memory.toFixed(1)}%`}><span className={usageText(proc.memory)}>{formatBytes(proc.rss)}</span></TableCell>
      <TableCell className="w-20 text-right font-mono text-caption text-muted-foreground">{proc.pid}</TableCell>
      <TableCell className="w-14 text-right">{rowActions(proc)}</TableCell>
    </TableRow>
  )

  // A phone's row: the name, the number it is sorted by, and what it is.
  const renderMobileCard = (proc: ProcessInfo) => (
    <div className="flex items-center gap-2 rounded-xl bg-card py-2.5 pl-4 pr-1">
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          <p className="min-w-0 flex-1 truncate text-body font-semibold" title={proc.command}>{proc.name}</p>
          {guardBadge(proc)}
          {stateBadge(proc)}
          <span className={cn('shrink-0 text-body font-semibold tabular-nums', usageText(sortField === 'memory' ? proc.memory : proc.cpu))}>{sortField === 'memory' ? formatBytes(proc.rss) : `${proc.cpu.toFixed(1)}%`}</span>
        </div>
        <p className="truncate text-caption text-muted-foreground" title={proc.command}>{ownerLine(proc) ?? proc.command}</p>
      </div>
      {rowActions(proc)}
    </div>
  )

  return (
    <div className="space-y-4">
      <h2 className="sr-only">{t('layout.nav.processes')}</h2>

      {/* Resource summary cards */}
      {!sysMetrics ? <div className="h-16 sm:h-20" aria-hidden="true" /> : (
        <div className="grid grid-cols-3 gap-2 md:gap-4">
          {[
            {
              key: 'cpu',
              icon: Cpu,
              iconWrap: 'bg-primary/10',
              iconColor: 'text-primary',
              label: t('processes.cpuUsage'),
              value: `${sysMetrics.cpu.toFixed(1)}%`,
              percent: Math.min(100, sysMetrics.cpu),
              barColor: usageFill(sysMetrics.cpu),
              sub: null as string | null,
            },
            {
              key: 'mem',
              icon: MemoryStick,
              iconWrap: 'bg-success/10',
              iconColor: 'text-success',
              label: t('processes.memUsage'),
              value: `${sysMetrics.mem_percent.toFixed(1)}%`,
              percent: Math.min(100, sysMetrics.mem_percent),
              barColor: usageFill(sysMetrics.mem_percent),
              sub: `${formatBytes(sysMetrics.mem_used)} / ${formatBytes(sysMetrics.mem_total)}${sysMetrics.mem_arc ? ` · ${t('dashboard.zfsCache', { size: formatBytes(sysMetrics.mem_arc) })}` : ''}`,
            },
            {
              key: 'swap',
              icon: HardDrive,
              iconWrap: 'bg-warning/10',
              iconColor: 'text-warning',
              label: t('processes.swapUsage'),
              value: sysMetrics.swap_total > 0 ? `${sysMetrics.swap_percent.toFixed(1)}%` : t('processes.swapDisabled'),
              percent: Math.min(100, sysMetrics.swap_total > 0 ? sysMetrics.swap_percent : 0),
              barColor: usageFill(sysMetrics.swap_percent),
              sub: sysMetrics.swap_total > 0 ? `${formatBytes(sysMetrics.swap_used)} / ${formatBytes(sysMetrics.swap_total)}` : null,
            },
          ].map((card) => (
            <div key={card.key} className="bg-card rounded-2xl p-3 md:p-4">
              <div className="flex items-center gap-3">
                <div className={`hidden p-2 rounded-xl sm:block ${card.iconWrap}`}>
                  <card.icon className={`h-4 w-4 ${card.iconColor}`} />
                </div>
                <div className="flex-1 min-w-0">
                  <div className="sm:mb-1 sm:flex sm:items-center sm:justify-between">
                    <span className="block text-caption text-muted-foreground sm:text-body sm:font-medium sm:text-foreground">{card.label}</span>
                    <span className={cn('block text-body font-bold tabular-nums', usageText(card.percent))}>{card.value}</span>
                  </div>
                  <div className="hidden h-1.5 rounded-full bg-secondary overflow-hidden sm:block">
                    <div
                      className="h-full rounded-full transition-[width,background-color] duration-500 ease-standard"
                      style={{ width: `${card.percent}%`, backgroundColor: card.barColor }}
                    />
                  </div>
                  {card.sub && (
                    <p className="mt-1 hidden text-caption text-muted-foreground sm:block">{card.sub}</p>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      <StaleListNote resource={{ loading, error: error !== null, message: error ?? '', updatedAt, retry: readAgain }} />

      {/* Search and controls */}
      <div className="flex flex-col sm:flex-row gap-2 sm:items-center">
        <SearchField className="flex-1" label={t('processes.searchPlaceholder')} value={searchQuery} onChange={setSearchQuery} />
        <div role="group" aria-label={t('processes.viewMode')} className="hidden items-center rounded-xl bg-secondary/50 p-0.5 md:inline-flex">
          <Button
            variant="ghost"
            size="sm"
            className="h-8 rounded-lg text-caption"
            aria-pressed={viewMode === 'list'}
            onClick={() => setViewMode('list')}
          >
            <List className="h-3.5 w-3.5 mr-1" />
            {t('processes.viewList')}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            className="h-8 rounded-lg text-caption"
            aria-pressed={viewMode === 'tree'}
            onClick={() => setViewMode('tree')}
          >
            <ListTree className="h-3.5 w-3.5 mr-1" />
            {t('processes.viewTree')}
          </Button>
        </div>
      </div>

      {/* Sort buttons: each sorts one way only (CPU and memory highest first,
          PID and name ascending), so they carry no up/down arrow. */}
      <div role="group" aria-labelledby="process-sort-label" className="flex items-center gap-2 flex-wrap">
        <span id="process-sort-label" className="sr-only sm:not-sr-only sm:text-caption sm:text-muted-foreground">{t('processes.sortBy')}</span>
        {(['cpu', 'memory', 'pid', 'name'] as SortField[]).map((field) => (
          <Button
            key={field}
            variant="outline"
            size="sm"
            aria-pressed={sortField === field}
            onClick={() => setSortField(field)}
            className={cn('h-7 text-caption', (field === 'pid' || field === 'name') && 'hidden sm:inline-flex')}
          >
            {t(`processes.sort_${field}`)}
          </Button>
        ))}
        {searchQuery && (
          <span className="text-caption text-muted-foreground ml-2">
            {sorted.length} / {allProcesses.length}
          </span>
        )}
      </div>

      {/* Process list */}
      {(error || loading) && allProcesses.length === 0 ? (
        <ListLoadState
          loading={loading}
          error={error}
          errorTitle={t('processes.loadError')}
          onRetry={fetchProcesses}
        />
      ) : sorted.length === 0 ? (
        <div className="bg-card rounded-2xl p-8 text-center text-muted-foreground">
          {searchQuery ? t('processes.noResults') : t('processes.empty')}
        </div>
      ) : null}

      {sorted.length > 0 && (
        <>
          {/* Mobile card view */}
          <div className="md:hidden">
            {/* The floor keeps a short phone's list taller than two cards:
                100dvh - 420px is 148px on a 568px-tall screen. */}
            <div
              ref={isMobile ? scrollRef : undefined}
              className="overflow-auto"
              style={{ maxHeight: 'max(60dvh, calc(100dvh - 420px))' }}
            >
              <div style={{ height: rowVirtualizer.getTotalSize(), position: 'relative' }}>
                {rowVirtualizer.getVirtualItems().map((virtualRow) => {
                  const row = rowAt(virtualRow.index)
                  if (!row) return null
                  return (
                    <div
                      key={row.proc.pid}
                      data-index={virtualRow.index}
                      ref={isMobile ? measureRow : undefined}
                      className="absolute left-0 right-0 px-0.5 pb-2"
                      style={{ transform: `translateY(${virtualRow.start}px)` }}
                    >
                      {renderMobileCard(row.proc)}
                    </div>
                  )
                })}
              </div>
            </div>
          </div>

          {/* Desktop table view: one table, so the body's columns are the
              header's. A header table over a separate body table sized its
              columns apart, and CPU values stood under MEM %. */}
          <div className="hidden md:block bg-card rounded-2xl overflow-hidden">
            <div
              ref={isMobile ? undefined : scrollRef}
              className="overflow-auto"
              style={{ maxHeight: 'calc(100vh - 420px)' }}
            >
              {/* A plain table: the Table primitive wraps itself in an
                  overflow box, which the sticky header would stick to. */}
              <table data-slot="table" className="w-full caption-bottom text-sm">
                <TableHeader className="sticky top-0 z-10 bg-card shadow-[inset_0_-1px_0_var(--border)]">
                  <TableRow>
                    <TableHead>{t('processes.name')}</TableHead>
                    <TableHead>{t('processes.user')}</TableHead>
                    <TableHead className="w-20 text-right">CPU</TableHead>
                    <TableHead className="w-28 text-right">{t('processes.sort_memory')}</TableHead>
                    <TableHead className="w-20 text-right">PID</TableHead>
                    <TableHead className="w-14"><span className="sr-only">{t('common.actions')}</span></TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <tr style={{ height: rowVirtualizer.getVirtualItems()[0]?.start ?? 0 }} />
                  {rowVirtualizer.getVirtualItems().map((virtualRow) => {
                    const row = rowAt(virtualRow.index)
                    if (!row) return null
                    return renderDesktopRow(row.proc, row.depth, virtualRow.index)
                  })}
                  <tr style={{ height: rowVirtualizer.getTotalSize() - (rowVirtualizer.getVirtualItems().at(-1)?.end ?? 0) }} />
                </TableBody>
              </table>
            </div>
          </div>
        </>
      )}

      <Dialog open={!!killTarget} onOpenChange={(open) => !open && setKillTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('processes.endTitle', { name: killTarget?.name })}</DialogTitle>
            <DialogDescription>{killGuarded ? `PID ${killTarget?.pid}` : t('processes.endDesc')}</DialogDescription>
          </DialogHeader>
          {killGuarded ? (
            <p className="flex items-start gap-2 rounded-xl bg-warning/10 p-3 text-body text-warning">
              <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" />
              {killTarget?.vmid
                ? t('processes.isGuest', { vmid: killTarget.vmid })
                : killTarget?.holds_sessions
                  ? t('processes.holdsSessions')
                  : t('processes.protected', { name: killTarget?.name })}
            </p>
          ) : killTarget && (killTarget.container || (killTarget.service && !TERMINAL_UNIT.test(killTarget.service))) && (
            <div className="space-y-2 rounded-xl bg-secondary/50 p-3 text-body">
              <p>{killTarget.container ? t('processes.runsInContainer') : t('processes.runsInService')}</p>
              <Button asChild variant="outline" size="sm"><Link to={ownerOf(killTarget)?.to ?? '/'}>{ownerOf(killTarget)?.text}</Link></Button>
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            <Button variant="ghost" size="sm" disabled={killing || killGuarded} onClick={() => void handleKill('STOP')}><Pause />{t('processes.signal_stop')}</Button>
            <Button variant="ghost" size="sm" disabled={killing} onClick={() => void handleKill('CONT')}><Play />{t('processes.signal_cont')}</Button>
          </div>
          <DialogFooter>
            <Button variant="outline" disabled={killing} onClick={() => setKillTarget(null)}>{t('common.cancel')}</Button>
            <Button variant="outline" disabled={killing || killGuarded} onClick={() => void handleKill('KILL')}>{t('processes.forceEnd')}</Button>
            <Button variant="destructive" loading={killing} disabled={killing || killGuarded} onClick={() => void handleKill('TERM')}>{t('processes.end')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Renice dialog */}
      <Dialog open={!!reniceTarget} onOpenChange={(open) => !open && setReniceTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('processes.reniceTitle')}</DialogTitle>
            <DialogDescription>
              {t('processes.reniceConfirm', { name: reniceTarget?.name, pid: reniceTarget?.pid })}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <p className="text-muted-foreground">{t('processes.reniceDescription')}</p>
            <p className="text-muted-foreground">
              {reniceCurrent === null
                ? t('processes.niceCurrentUnknown')
                : t('processes.niceCurrent', { nice: reniceCurrent })}
            </p>
            <div className="flex items-center justify-center gap-3">
              <Button
                variant="outline"
                size="icon"
               
                onClick={() => stepNice(-1)}
                disabled={renicing || reniceValue === -20}
                aria-label={t('processes.niceDown')}
              >
                -
              </Button>
              <Input
                type="number"
                min={-20}
                max={19}
                value={reniceValue ?? ''}
                onChange={(e) => setReniceValue(e.target.value === '' ? null : clampNice(Number(e.target.value)))}
                aria-label={t('processes.nice')}
                className="w-20 h-10 text-center rounded-xl font-mono text-base"
              />
              <Button
                variant="outline"
                size="icon"
               
                onClick={() => stepNice(1)}
                disabled={renicing || reniceValue === 19}
                aria-label={t('processes.niceUp')}
              >
                +
              </Button>
            </div>
          </div>
          <DialogFooter className="gap-2">
            <Button variant="ghost" onClick={() => setReniceTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleRenice} disabled={renicing || reniceNext === null}>
              {renicing ? <Loader2 className="animate-spin h-4 w-4" /> : <Gauge className="h-4 w-4" />}
              {t('processes.renice')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
