import { Link } from 'react-router-dom'
import { useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Trash2, RefreshCw, Plus, Sparkles, Check, AlertCircle } from 'lucide-react'
import { toast } from 'sonner'
import { ResourceFilters } from '@/pages/docker/components/ResourceFilters'
import { useDockerResource } from '@/hooks/useDockerResource'
import ResourceStatus from '@/components/ResourceStatus'
import { api } from '@/lib/api'
import { formatDate, formatDay, formatBytes } from '@/lib/utils'
import { useConfirm } from '@/components/ConfirmDialog'
import { UsagePill } from '@/pages/docker/components/UsagePill'
import type { DockerVolume } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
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
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/EmptyState'
import { useListMotion } from '@/hooks/useListMotion'

const loadVolumes = () => api.getVolumes()

export default function DockerVolumes() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { data: volumes, loading, error, refresh: fetchVolumes, updatedAt } = useDockerResource(loadVolumes, 15000)
  const [query, setQuery] = useState('')
  const [usage, setUsage] = useState('all')
  const [sort, setSort] = useState('name')
  const [createOpen, setCreateOpen] = useState(false)
  const [newName, setNewName] = useState('')
  const [creating, setCreating] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<DockerVolume | null>(null)
  const [actionLoading, setActionLoading] = useState(false)
  const [pruning, setPruning] = useState(false)

  const handleCreate = async () => {
    if (!newName.trim()) return
    setCreating(true)
    try {
      await api.createVolume(newName.trim())
      toast.success(t('docker.volumes.createSuccess', { name: newName }))
      setCreateOpen(false)
      setNewName('')
      await fetchVolumes()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.volumes.createFailed')
      toast.error(message)
    } finally {
      setCreating(false)
    }
  }

  const handleDelete = async () => {
    if (!deleteTarget) return
    setActionLoading(true)
    try {
      await api.removeVolume(deleteTarget.Name)
      toast.success(t('docker.volumes.deleted'))
      setDeleteTarget(null)
      await fetchVolumes()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.volumes.deleteFailed')
      toast.error(message)
    } finally {
      setActionLoading(false)
    }
  }

  const handlePrune = async () => {
    const ok = await confirm({
      title: t('docker.prune.title'),
      description: t('docker.prune.volumesConfirm'),
      confirmLabel: t('docker.prune.confirm'),
      danger: true,
    })
    if (!ok) return
    setPruning(true)
    try {
      const r = await api.pruneVolumes()
      toast.success(r.deleted > 0 ? t('docker.prune.deleted', { count: r.deleted }) : t('docker.prune.success'))
      fetchVolumes()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.prune.failed'))
    } finally {
      setPruning(false)
    }
  }

  // In-use volumes first; single sorted list keeps mobile and desktop in sync.
  const sortedVolumes = volumes.filter(item => [item.Name, item.Driver, ...(item.used_by || [])].join(' ').toLowerCase().includes(query.toLowerCase()) && (usage === 'all' || (usage === 'used' ? item.in_use : !item.in_use))).sort((a, b) => sort === 'size' ? (b.size_bytes ?? 0) - (a.size_bytes ?? 0) : a.Name.localeCompare(b.Name))

  // Rows are seen to move when the list is sorted, filtered or changed.
  const order = sortedVolumes.map((v) => v.Name).join('\n')
  const cardsRef = useListMotion<HTMLDivElement>(order)
  const rowsRef = useListMotion<HTMLTableSectionElement>(order)

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center px-3 py-1 rounded-full text-body font-semibold bg-primary/10 text-primary">
          {t('docker.volumes.count', { count: volumes.length })}
        </span>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={handlePrune} disabled={pruning}>
            <Sparkles className={pruning ? 'animate-spin' : ''} />
            {t('docker.sidebar.prune')}
          </Button>
          <Button variant="outline" size="sm" onClick={fetchVolumes} disabled={loading}>
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            {t('common.refresh')}
          </Button>
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('docker.volumes.createVolume')}
          </Button>
        </div>
      </div>

      <ResourceFilters of="volumes" query={query} onQuery={setQuery} usage={usage} onUsage={setUsage} sort={sort} onSort={setSort} count={sortedVolumes.length} />
      {sortedVolumes.length === 0 && volumes.length > 0 && <EmptyState>{t('docker.improvements.noResults')}</EmptyState>}
      <ResourceStatus resource={{ loading, error: !!error, updatedAt, retry: fetchVolumes }} />
      {/* Load error / loading skeleton (first load only) */}
      {error ? (
        <div className="bg-destructive/10 text-destructive rounded-xl p-3 flex items-start gap-2">
          <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="text-body font-medium">{t('docker.volumes.loadError')}</p>
            <p className="text-caption opacity-80 mt-0.5 break-words">{error}</p>
          </div>
          <Button variant="outline" size="sm" className="shrink-0" onClick={fetchVolumes}>
            <RefreshCw className="h-3.5 w-3.5" />
            {t('common.retry')}
          </Button>
        </div>
      ) : loading && volumes.length === 0 ? (
        <div className="bg-card rounded-2xl p-3 space-y-2">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-10 w-full rounded-xl" />
          ))}
        </div>
      ) : null}

      {/* Mobile card view */}
      {/* By the room there is, not by the window, as the container list. */}
      <div className="@container">
      <div ref={cardsRef} className={`@min-[760px]:hidden space-y-2 ${(error || loading) && volumes.length === 0 ? 'hidden' : ''}`}>
        {volumes.length === 0 && !loading && !error && (
          <EmptyState action={<Button size="sm" onClick={() => setCreateOpen(true)}><Plus />{t('docker.volumes.createVolume')}</Button>}>
            {t('docker.volumes.empty')}
          </EmptyState>
        )}
        {sortedVolumes.map((v) => (
          <div key={v.Name} data-row={v.Name} className="bg-card rounded-2xl p-4">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 flex-1">
                <p className="text-body font-medium font-mono break-all">{v.Name}</p>
                <div className="flex items-center gap-2 mt-1">
                  <span className="text-caption text-muted-foreground">{v.Driver}</span>
                  {typeof v.size_bytes === 'number' && (
                    <span className="text-caption text-muted-foreground font-mono">{formatBytes(v.size_bytes)}</span>
                  )}
                  <span className="text-caption text-muted-foreground">{formatDate(v.CreatedAt)}</span>
                </div>
                <div className="mt-1.5">
                  <UsagePill inUse={v.in_use} usedBy={v.used_by} />
                  <div className="flex flex-wrap gap-3 text-caption text-primary">{v.Mountpoint && <Link className="inline-flex min-h-11 items-center underline" to={`/files?path=${encodeURIComponent(v.Mountpoint)}`}>{t('docker.improvements.browse')}</Link>}<Link className="inline-flex min-h-11 items-center underline" to={`/files?path=${encodeURIComponent(v.Mountpoint.substring(0, v.Mountpoint.lastIndexOf('/')) || '/')}`}>{t('docker.improvements.openParent')}</Link></div>
                </div>
              </div>
              <Button
                variant="ghost"
                size="icon"
                title={t('common.delete')}
                aria-label={t('common.delete')}
                onClick={() => setDeleteTarget(v)}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </div>
          </div>
        ))}
      </div>

      {/* Desktop table */}
      {/* Fixed columns, as on the images table: a 64-character volume name
          used to widen its column until size, date and delete were past the
          card's edge, with the scrollbar at the bottom of a long table. */}
      <div className={`bg-card rounded-2xl overflow-hidden overflow-x-auto ${(error || loading) && volumes.length === 0 ? 'hidden' : 'hidden @min-[760px]:block'}`}>
      <Table className="table-fixed w-full min-w-[760px]">
        <TableHeader>
          <TableRow>
            <TableHead className="w-[24%]">{t('common.name')}</TableHead>
            <TableHead className="w-[20%]">{t('common.status')}</TableHead>
            <TableHead className="w-[9%]">{t('docker.volumes.driver')}</TableHead>
            <TableHead className="w-[22%]">{t('docker.volumes.mountpoint')}</TableHead>
            <TableHead className="text-right w-[10%]">{t('docker.volumes.size', 'Size')}</TableHead>
            <TableHead className="w-[11%]">{t('common.created')}</TableHead>
            <TableHead className="text-right w-[56px]">{t('common.actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody ref={rowsRef}>
          {volumes.length === 0 && !loading && !error && (
            <TableRow>
              <TableCell colSpan={7} className="text-center text-muted-foreground py-8">
                {t('docker.volumes.empty')}
              </TableCell>
            </TableRow>
          )}
          {sortedVolumes.map((v) => (
            <TableRow key={v.Name} data-row={v.Name}>
              <TableCell className="font-medium font-mono text-sm overflow-hidden">
                <div className="flex items-center gap-1.5 min-w-0">
                  {v.in_use && <Check className="h-3.5 w-3.5 text-success shrink-0" />}
                  <span className="truncate" title={v.Name}>{v.Name}</span>
                </div>
              </TableCell>
              <TableCell className="overflow-hidden">
                <UsagePill inUse={v.in_use} usedBy={v.used_by} />
                  <div className="flex flex-wrap gap-3 text-caption text-primary">{v.Mountpoint && <Link className="inline-flex min-h-11 items-center underline" to={`/files?path=${encodeURIComponent(v.Mountpoint)}`}>{t('docker.improvements.browse')}</Link>}<Link className="inline-flex min-h-11 items-center underline" to={`/files?path=${encodeURIComponent(v.Mountpoint.substring(0, v.Mountpoint.lastIndexOf('/')) || '/')}`}>{t('docker.improvements.openParent')}</Link></div>
              </TableCell>
              <TableCell className="text-muted-foreground truncate">{v.Driver}</TableCell>
              <TableCell className="text-muted-foreground text-caption font-mono truncate" title={v.Mountpoint}>
                {v.Mountpoint}
              </TableCell>
              <TableCell className="text-right font-mono text-caption">
                {typeof v.size_bytes === 'number' && v.size_bytes !== null ? (
                  formatBytes(v.size_bytes)
                ) : (
                  <span className="text-muted-foreground">{t('docker.volumes.measuring', 'Measuring…')}</span>
                )}
              </TableCell>
              <TableCell className="text-muted-foreground truncate" title={formatDate(v.CreatedAt)}>{formatDay(v.CreatedAt)}</TableCell>
              <TableCell className="text-right">
                <Button
                  variant="ghost"
                  size="icon"
                  title={t('common.delete')}
                  aria-label={t('common.delete')}
                  onClick={() => setDeleteTarget(v)}
                >
                  <Trash2 />
                </Button>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      </div>
      </div>

      {/* Create volume dialog */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('docker.volumes.createVolume')}</DialogTitle>
            <DialogDescription>
              {t('docker.volumes.createDescription')}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="volume-name">{t('docker.volumes.volumeName')}</Label>
            <Input
              id="volume-name"
              placeholder="e.g., my-volume"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && handleCreate()}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={creating} onClick={handleCreate} disabled={!newName.trim()}>
              {t('common.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Delete confirmation dialog */}
      <Dialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('docker.volumes.deleteTitle')}</DialogTitle>
            <DialogDescription>
              <Trans
                i18nKey="docker.volumes.deleteConfirm"
                values={{ name: deleteTarget?.Name ?? '' }}
                components={{ strong: <span className="font-semibold font-mono" /> }}
              />
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={handleDelete} disabled={actionLoading}>
              {t('common.delete')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
