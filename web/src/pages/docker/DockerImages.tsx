import { useState } from 'react'
import { appendOutputTask, finishOutputTask, startOutputTask } from '@/components/OutputDialog'
import { Trans, useTranslation } from 'react-i18next'
import { Trash2, RefreshCw, Download, Sparkles, Check, Loader2, AlertCircle } from 'lucide-react'
import { toast } from 'sonner'
import { ResourceFilters } from '@/pages/docker/components/ResourceFilters'
import { useDockerResource } from '@/hooks/useDockerResource'
import ResourceStatus from '@/components/ResourceStatus'
import { api } from '@/lib/api'
import { formatBytes, formatDate, formatDay } from '@/lib/utils'
import { useConfirm } from '@/components/ConfirmDialog'
import DockerHubSearch from '@/components/docker/DockerHubSearch'
import { UsagePill } from '@/pages/docker/components/UsagePill'
import type { DockerImage, ImageUpdateStatus } from '@/types/api'
import { Button } from '@/components/ui/button'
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

function shortId(id: string): string {
  return id.replace('sha256:', '').substring(0, 12)
}

const loadImages = () => api.getImages()

export default function DockerImages() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { data: images, loading, error, refresh: fetchImages, updatedAt } = useDockerResource(loadImages, 15000)
  const [query, setQuery] = useState('')
  const [usage, setUsage] = useState('all')
  const [sort, setSort] = useState('name')
  const [pullDialogOpen, setPullDialogOpen] = useState(false)
  const [pullImage, setPullImage] = useState('nginx:latest')
  const [deleteTarget, setDeleteTarget] = useState<DockerImage | null>(null)
  const [actionLoading, setActionLoading] = useState<string | null>(null)
  const [pruning, setPruning] = useState(false)
  const [updateResults, setUpdateResults] = useState<ImageUpdateStatus[]>([])
  const [checkingUpdates, setCheckingUpdates] = useState(false)

  // A pull can take minutes. It runs as the shell's one long task, so the
  // dialog closes at once and the pull can be set aside like an install.
  const handlePull = async () => {
    const image = pullImage.trim()
    if (!image) return
    const task = startOutputTask(t('docker.images.pullTitle', { name: image }))
    if (task === 0) return
    setPullDialogOpen(false)
    setPullImage('nginx:latest')
    // Docker reports a layer's progress many times a second. The log keeps
    // one line per step a layer reaches, not one per report.
    const reached = new Map<string, string>()
    try {
      await api.pullImageStream(image, (event) => {
        if (event.id) {
          if (reached.get(event.id) === event.status) return
          reached.set(event.id, event.status ?? '')
          appendOutputTask(task, `[${event.id}] ${event.status}\n`)
        } else if (event.status) {
          appendOutputTask(task, event.status + '\n')
        }
      })
      finishOutputTask(task, false)
      toast.success(t('docker.images.pullSuccess', { name: image }))
      await fetchImages()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.images.pullFailed')
      appendOutputTask(task, message + '\n')
      finishOutputTask(task, true)
      toast.error(message)
    }
  }

  const handleDelete = async () => {
    if (!deleteTarget) return
    setActionLoading(deleteTarget.Id)
    try {
      await api.removeImage(deleteTarget.Id)
      toast.success(t('docker.images.deleted'))
      setDeleteTarget(null)
      await fetchImages()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('docker.images.deleteFailed')
      toast.error(message)
    } finally {
      setActionLoading(null)
    }
  }

  const getRepoTag = (image: DockerImage): string => {
    if (image.RepoTags && image.RepoTags.length > 0) {
      return image.RepoTags.join(' · ')
    }
    return '<none>:<none>'
  }

  const handleCheckUpdates = async () => {
    setCheckingUpdates(true)
    try {
      const results = await api.checkImageUpdates()
      setUpdateResults(results)
      const updateCount = results.filter(r => r.has_update).length
      const unchecked = results.filter(r => r.error).length
      if (unchecked > 0) toast.warning(t('docker.images.updatesUnchecked', { count: unchecked }))
      if (updateCount > 0) {
        toast.info(t('docker.images.updatesFound', { count: updateCount }))
      } else if (unchecked === 0) {
        toast.success(t('docker.images.upToDate'))
      }
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.images.updateCheckFailed'))
    } finally {
      setCheckingUpdates(false)
    }
  }

  const getUpdateStatus = (imageName: string) => {
    return updateResults.find(r => r.image === imageName)
  }

  const handlePrune = async () => {
    const ok = await confirm({
      title: t('docker.prune.title'),
      description: t('docker.prune.imagesConfirm'),
      confirmLabel: t('docker.prune.confirm'),
      danger: true,
    })
    if (!ok) return
    setPruning(true)
    try {
      const r = await api.pruneImages()
      toast.success(r.deleted > 0 ? t('docker.prune.deleted', { count: r.deleted }) : t('docker.prune.success'))
      fetchImages()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('docker.prune.failed'))
    } finally {
      setPruning(false)
    }
  }

  // In-use images first; single sorted list keeps mobile and desktop in sync.
  const sortedImages = images.filter(item => [...(item.RepoTags || []), item.Id, ...(item.used_by || [])].join(' ').toLowerCase().includes(query.toLowerCase()) && (usage === 'all' || (usage === 'used' ? item.in_use : !item.in_use))).sort((a, b) => sort === 'size' ? (b.Size ?? 0) - (a.Size ?? 0) : (a.RepoTags || []).join(' ').localeCompare((b.RepoTags || []).join(' ')))

  // Rows are seen to move when the list is sorted, filtered or changed.
  const order = sortedImages.map((img) => img.Id).join('\n')
  const cardsRef = useListMotion<HTMLDivElement>(order)
  const rowsRef = useListMotion<HTMLTableSectionElement>(order)

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between flex-wrap gap-2">
        <span className="inline-flex items-center px-3 py-1 rounded-full text-body font-semibold bg-primary/10 text-primary shrink-0">
          {t('docker.images.count', { count: images.length })}
        </span>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" className="shrink-0" onClick={() => setPullDialogOpen(true)}>
            <Download />
            {t('docker.images.pullImage')}
          </Button>
          <Button variant="outline" size="sm" className="shrink-0" onClick={handlePrune} disabled={pruning}>
            <Sparkles className={pruning ? 'animate-spin' : ''} />
            {t('docker.sidebar.prune')}
          </Button>
          <Button variant="outline" size="sm" className="shrink-0"
            onClick={handleCheckUpdates} disabled={checkingUpdates}>
            {checkingUpdates ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
            {t('docker.images.checkUpdates')}
          </Button>
          <Button variant="outline" size="sm" className="shrink-0" onClick={fetchImages} disabled={loading}>
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            {t('common.refresh')}
          </Button>

        </div>
      </div>

      <ResourceFilters of="images" query={query} onQuery={setQuery} usage={usage} onUsage={setUsage} sort={sort} onSort={setSort} count={sortedImages.length} />
      {sortedImages.length === 0 && images.length > 0 && <EmptyState>{t('docker.improvements.noResults')}</EmptyState>}
      <ResourceStatus resource={{ loading, error: !!error, updatedAt, retry: fetchImages }} />
      {/* Load error / loading skeleton (first load only) */}
      {error ? (
        <div className="bg-destructive/10 text-destructive rounded-xl p-3 flex items-start gap-2">
          <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
          <div className="min-w-0 flex-1">
            <p className="text-body font-medium">{t('docker.images.loadError')}</p>
            <p className="text-caption opacity-80 mt-0.5 break-words">{error}</p>
          </div>
          <Button variant="outline" size="sm" className="shrink-0" onClick={fetchImages}>
            <RefreshCw className="h-3.5 w-3.5" />
            {t('common.retry')}
          </Button>
        </div>
      ) : loading && images.length === 0 ? (
        <div className="bg-card rounded-2xl p-3 space-y-2">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-10 w-full rounded-xl" />
          ))}
        </div>
      ) : null}

      {/* Mobile card view */}
      {/* By the room there is, not by the window, as the container list. */}
      <div className="@container">
      <div ref={cardsRef} className={`@min-[700px]:hidden space-y-2 ${(error || loading) && images.length === 0 ? 'hidden' : ''}`}>
        {images.length === 0 && !loading && !error && (
          <EmptyState action={<Button size="sm" onClick={() => setPullDialogOpen(true)}><Download />{t('docker.images.pullImage')}</Button>}>
            {t('docker.images.empty')}
          </EmptyState>
        )}
        {sortedImages.map((img) => (
          <div key={img.Id} data-row={img.Id} className="bg-card rounded-2xl p-4">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 flex-1">
                <p className="text-body font-medium font-mono break-all">{getRepoTag(img)}</p>
                <div className="flex items-center gap-2 mt-1">
                  <span className="text-caption text-muted-foreground font-mono">{shortId(img.Id)}</span>
                  <span className="text-caption text-muted-foreground">{formatBytes(img.Size)}</span>
                </div>
                <div className="flex items-center gap-1.5 mt-1.5 flex-wrap">
                  <UsagePill inUse={img.in_use} usedBy={img.used_by} />
                  {getUpdateStatus(img.RepoTags?.[0] || '')?.has_update && (
                    <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-primary/10 text-primary">
                      <button className="min-h-11 underline" onClick={() => { setPullImage(img.RepoTags?.[0] || ''); setPullDialogOpen(true) }}>{t('docker.images.updateAvailable')} · {t('docker.images.pull')}</button>
                    </span>
                  )}
                </div>
              </div>
              <Button
                variant="ghost"
                size="icon"
                title={t('common.delete')}
                aria-label={t('common.delete')}
                onClick={() => setDeleteTarget(img)}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </div>
          </div>
        ))}
      </div>

      {/* Desktop table */}
      {/* Fixed columns: one long repository name used to widen its column until
          the size, date and delete button were cut off past the card's edge. */}
      <div className={`bg-card rounded-2xl overflow-hidden overflow-x-auto ${(error || loading) && images.length === 0 ? 'hidden' : 'hidden @min-[700px]:block'}`}>
      <Table className="table-fixed w-full min-w-[700px]">
        <TableHeader>
          <TableRow>
            <TableHead className="w-[36%]">{t('docker.images.repoTag')}</TableHead>
            <TableHead className="w-[12%]">{t('docker.images.imageId')}</TableHead>
            <TableHead className="w-[20%]">{t('common.status')}</TableHead>
            <TableHead className="w-[11%]">{t('docker.images.size')}</TableHead>
            <TableHead className="w-[13%]">{t('common.created')}</TableHead>
            <TableHead className="text-right w-[56px]">{t('common.actions')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody ref={rowsRef}>
          {images.length === 0 && !loading && !error && (
            <TableRow>
              <TableCell colSpan={6} className="text-center text-muted-foreground py-8">
                {t('docker.images.empty')}
              </TableCell>
            </TableRow>
          )}
          {sortedImages.map((img) => (
            <TableRow key={img.Id} data-row={img.Id}>
              <TableCell className="font-medium font-mono text-sm overflow-hidden">
                <div className="flex items-center gap-1.5 min-w-0">
                  {img.in_use && <Check className="h-3.5 w-3.5 text-success shrink-0" />}
                  <span className="truncate" title={getRepoTag(img)}>{getRepoTag(img)}</span>
                </div>
              </TableCell>
              <TableCell className="text-muted-foreground font-mono text-caption truncate">
                {shortId(img.Id)}
              </TableCell>
              <TableCell className="overflow-hidden">
                <div className="flex items-center gap-1.5 flex-wrap">
                  <UsagePill inUse={img.in_use} usedBy={img.used_by} />
                  {getUpdateStatus(img.RepoTags?.[0] || '')?.has_update && (
                    <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-primary/10 text-primary">
                      <button className="min-h-11 underline" onClick={() => { setPullImage(img.RepoTags?.[0] || ''); setPullDialogOpen(true) }}>{t('docker.images.updateAvailable')} · {t('docker.images.pull')}</button>
                    </span>
                  )}
                </div>
              </TableCell>
              <TableCell className="text-muted-foreground truncate">{formatBytes(img.Size)}</TableCell>
              <TableCell className="text-muted-foreground truncate" title={formatDate(img.Created)}>
                {formatDay(img.Created)}
              </TableCell>
              <TableCell className="text-right">
                <Button
                    variant="ghost"
                    size="icon"
                    title={t('common.delete')}
                    aria-label={t('common.delete')}
                    onClick={() => setDeleteTarget(img)}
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

      {/* Pull image dialog */}
      <Dialog open={pullDialogOpen} onOpenChange={setPullDialogOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('docker.images.pullImage')}</DialogTitle>
            <DialogDescription>
              {t('docker.images.pullDescription')}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="pull-image">{t('docker.images.imageReference')}</Label>
            <p className="text-sm text-muted-foreground">{t('docker.improvements.pullHint')}</p>
            <DockerHubSearch
              id="pull-image"
              value={pullImage}
              onChange={setPullImage}
              placeholder="e.g., nginx:latest"
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setPullDialogOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handlePull} disabled={!pullImage.trim()}>
              {t('docker.images.pull')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Delete confirmation dialog */}
      <Dialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('docker.images.deleteTitle')}</DialogTitle>
            <DialogDescription>
              <Trans
                i18nKey="docker.images.deleteConfirm"
                values={{ name: deleteTarget ? getRepoTag(deleteTarget) : '' }}
                components={{ strong: <span className="font-semibold font-mono" /> }}
              />
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={handleDelete} disabled={!!actionLoading}>
              {t('common.delete')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
