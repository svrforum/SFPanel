import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowUp, Folder } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { mountOf, realFilesystems } from '@/lib/filesystems'
import { usageFill } from '@/lib/usage'
import { formatBytes, pathBasename, pathParent } from '@/lib/utils'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import { useConfirm } from '@/components/ConfirmDialog'
import DockerPrune from '@/components/docker/DockerPrune'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

interface FolderSize { path: string; size: number | null }

const loadFilesystems = () => api.getFilesystems()
/** Of the machine rather than on the disk. */
const NOT_ON_DISK = new Set(['/proc', '/sys', '/dev', '/run'])
/** How many folders of / are measured at once: each is a scan of its own. */
const AT_ONCE = 2

/** What can be freed at once on the disk that holds the server's own data. */
function FreeUp() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const [docker, setDocker] = useState(false)
  const [trash, setTrash] = useState({ count: 0, size: 0 })
  const [pruneOpen, setPruneOpen] = useState(false)
  const read = useCallback(() => {
    // No Docker, or nothing in the trash: the line is not drawn.
    Promise.all([api.getImages(), api.getContainers()]).then(([images, containers]) => setDocker(
      (images ?? []).some((i) => !i.in_use && (i.RepoTags ?? []).every((tag) => tag === '<none>:<none>'))
      || (containers ?? []).some((c) => ['exited', 'created', 'dead'].includes(c.State)),
    ), () => setDocker(false))
    api.listTrash().then((r) => setTrash({ count: (r.entries ?? []).length, size: (r.entries ?? []).reduce((sum, e) => sum + e.size, 0) }), () => setTrash({ count: 0, size: 0 }))
  }, [])
  useEffect(() => { read() }, [read])

  const empty = async () => {
    if (!await confirm({ title: t('files.emptyTrashTitle'), description: t('files.emptyTrashBody', { count: trash.count }), confirmLabel: t('files.emptyTrash'), danger: true })) return
    try {
      await api.purgeTrash()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('files.purgeFailed'))
    }
    read()
  }

  if (!docker && trash.count === 0) return null
  return (
    <section className="space-y-2">
      <h3 className="px-1 text-body font-semibold">{t('disk.usage.freeUp')}</h3>
      <ul className="divide-y divide-border rounded-2xl bg-card">
        {docker && (
          <li className="flex min-h-14 items-center justify-between gap-3 px-4 py-2">
            <span className="text-body">{t('disk.usage.unusedDocker')}</span>
            <Button variant="outline" size="sm" onClick={() => setPruneOpen(true)}>{t('docker.prune.open')}</Button>
          </li>
        )}
        {trash.count > 0 && (
          <li className="flex min-h-14 items-center justify-between gap-3 px-4 py-2">
            <span className="text-body">{t('disk.usage.trash', { size: formatBytes(trash.size) })}</span>
            <Button variant="outline" size="sm" onClick={() => void empty()}>{t('files.emptyTrash')}</Button>
          </li>
        )}
      </ul>
      <DockerPrune open={pruneOpen} onOpenChange={(open) => { setPruneOpen(open); if (!open) read() }} only="images" />
    </section>
  )
}

/**
 * Where the room went: the disks, fullest first and the fullest chosen, what
 * can be freed at once, and the largest folders, each a step further in.
 */
export default function DiskUsage() {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const [searchParams, setSearchParams] = useSearchParams()
  const { data, error, message, retry } = usePolledResource(loadFilesystems, 60_000)
  const disks = useMemo(() => realFilesystems(data), [data])

  // The folder on screen is the address's; without one it is the fullest disk.
  const asked = searchParams.get('path')
  const path = asked?.startsWith('/') ? asked : disks[0]?.mount_point ?? null
  const setPath = (p: string) => setSearchParams((prev) => { const next = new URLSearchParams(prev); next.set('path', p); return next })
  const disk = path ? mountOf(disks, path) : undefined

  const [folders, setFolders] = useState<FolderSize[] | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  // The folder waited for. A scan can outlast the reader's interest in it, and
  // its answer is then another folder's.
  const wanted = useRef<string | null>(null)

  const measure = useCallback(async (p: string) => {
    wanted.current = p
    setFolders(null)
    setFailure(null)
    setLoading(true)
    const still = () => wanted.current === p
    try {
      if (p !== '/') {
        const answer = await api.getDiskUsage(p, 1)
        if (still()) setFolders((answer?.children ?? []).filter((c) => c.path !== answer?.path).map((c) => ({ path: c.path, size: c.size })))
        return
      }
      // One scan of all of / did not end in the time a browser waits. Its
      // folders are measured one by one, and each shows its size as it comes.
      const mounts = new Set((data ?? []).map((fs) => fs.mount_point))
      const top = (await api.listFiles('/')).filter((e) => e.isDir && !NOT_ON_DISK.has(e.path) && !mounts.has(e.path)).map((e) => e.path)
      if (!still()) return
      setFolders(top.map((path) => ({ path, size: null })))
      const queue = [...top]
      await Promise.all(Array.from({ length: AT_ONCE }, async () => {
        for (let next = queue.shift(); next && still(); next = queue.shift()) {
          const folder = next
          const size = await api.getDiskUsage(folder, 1).then((a) => a?.size ?? 0, () => 0)
          if (still()) setFolders((prev) => prev && prev.map((f) => (f.path === folder ? { ...f, size } : f)))
        }
      }))
    } catch (err) {
      if (still()) setFailure(err instanceof Error ? err.message : t('common.error'))
    } finally {
      if (still()) setLoading(false)
    }
  }, [data, t])

  // Any folder but / is measured on arrival; / waits to be asked for.
  const measured = useRef<string | null>(null)
  useEffect(() => {
    if (!path || measured.current === path) return
    measured.current = path
    if (path === '/') {
      wanted.current = null
      setFolders(null)
      setFailure(null)
      setLoading(false)
    } else void measure(path)
  }, [path, measure])

  const [typed, setTyped] = useState<string | null>(null)
  const typedWrong = typed !== null && typed.trim() !== '' && !typed.trim().startsWith('/')
  const sorted = [...(folders ?? [])].sort((a, b) => (b.size ?? -1) - (a.size ?? -1))
  const largest = sorted[0]?.size || 1

  if (error && !data) return <ListLoadState loading={false} error={message || t('disk.filesystems.fetchFailed')} errorTitle={t('disk.filesystems.fetchFailed')} onRetry={retry} />
  if (!data && !path) return <LoadingBlock shape="rows" count={4} />

  return (
    <div className="space-y-4">
      <h2 className="sr-only">{t('disk.tabs.usage')}</h2>

      {disks.length > 0 && (
        <div className="space-y-3">
          <div className="-mx-1 flex gap-2 overflow-x-auto px-1 pb-1 no-scrollbar" role="group" aria-label={t('disk.overview.disks')}>
            {disks.map((fs) => (
              <Button key={fs.mount_point} variant="outline" size="sm" className="shrink-0" aria-pressed={disk?.mount_point === fs.mount_point} onClick={() => setPath(fs.mount_point)}>
                {fs.mount_point} <span className="tabular-nums">{fs.use_percent.toFixed(0)}%</span>
              </Button>
            ))}
          </div>
          {disk && (
            <div>
              <div className="h-2 overflow-hidden rounded-full bg-secondary" role="img" aria-label={`${disk.use_percent.toFixed(0)}%`}>
                <div className="h-full rounded-full" style={{ width: `${Math.min(disk.use_percent, 100)}%`, backgroundColor: usageFill(disk.use_percent) }} />
              </div>
              <p className="mt-1.5 text-body text-muted-foreground">{t('disk.overview.usedOf', { used: formatBytes(disk.used), size: formatBytes(disk.size) })} · {t('disk.overview.left', { free: formatBytes(disk.available) })}</p>
            </div>
          )}
        </div>
      )}

      {disk && disk === mountOf(disks, '/var/lib') && <FreeUp />}

      <section className="space-y-2">
        <h3 className="px-1 text-body font-semibold">{t('disk.usage.largest')}</h3>
        {path && (
          <form className="flex items-center gap-2" onSubmit={(e) => {
            e.preventDefault()
            const p = (typed ?? '').trim()
            if (p.startsWith('/')) { setPath(p); setTyped(null) }
          }}>
            <Button type="button" variant="outline" size="icon-sm" className="shrink-0" title={t('disk.usage.up')} aria-label={t('disk.usage.up')} disabled={path === '/'} onClick={() => { setTyped(null); setPath(pathParent(path)) }}><ArrowUp /></Button>
            <Input aria-label={t('disk.usage.path')} value={typed ?? path} onChange={(e) => setTyped(e.target.value)} aria-invalid={typedWrong || undefined} aria-describedby={typedWrong ? 'usage-path-error' : undefined} className="min-w-0 font-mono text-base md:text-body" spellCheck={false} />
          </form>
        )}
        {typedWrong && <p id="usage-path-error" role="alert" className="text-caption text-destructive">{t('disk.usage.pathAbsolute')}</p>}

        {failure ? <ListLoadState loading={false} error={failure} errorTitle={t('disk.usage.failed')} onRetry={() => path && void measure(path)} />
          : path === '/' && !folders && !loading ? <Button onClick={() => void measure('/')}>{t('disk.usage.findLargest')}</Button>
          : !folders ? <LoadingBlock shape="lines" count={6} />
          : sorted.length === 0 ? <EmptyState>{t('disk.usage.empty')}</EmptyState>
          : (
            <ul className="divide-y divide-border overflow-hidden rounded-2xl bg-card">
              {sorted.map((f) => (
                <li key={f.path}>
                  <button type="button" onClick={() => { setTyped(null); setPath(f.path) }} className="flex min-h-12 w-full items-center gap-3 px-4 py-2 text-left outline-none hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
                    <Folder className="size-4 shrink-0 text-primary" aria-hidden="true" />
                    <span className="min-w-0 flex-1">
                      <span className="block text-body font-medium wrap-anywhere">{pathBasename(f.path)}</span>
                      <span className="mt-1 block h-1 overflow-hidden rounded-full bg-secondary" aria-hidden="true"><span className="block h-full rounded-full bg-primary/70" style={{ width: `${((f.size ?? 0) / largest) * 100}%` }} /></span>
                    </span>
                    <span className="shrink-0 text-body tabular-nums text-muted-foreground">{f.size === null ? t('disk.usage.measuring') : formatBytes(f.size)}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        {path && <Link to={href(`/files?path=${encodeURIComponent(path)}`)} className="inline-flex min-h-11 items-center rounded-sm px-1 text-body font-semibold text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{t('disk.usage.openInFiles')}</Link>}
      </section>
    </div>
  )
}
