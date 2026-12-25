import { useState, useEffect } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Plus, PowerOff, Maximize2, AlertTriangle, MoreHorizontal } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { formatBytes } from '@/lib/utils'
import { usageFill } from '@/lib/usage'
import { useApiAction } from '@/hooks/useApiAction'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { PageActions } from '@/components/PageActions'
import ResourceStatus from '@/components/ResourceStatus'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { SwapResizeDialog } from './components/SwapResizeDialog'
import { DeviceFacts, FreeDeviceSelect } from './components/FreeDeviceSelect'
import { useFreeDevices } from './useFreeDevices'
import { FieldNote } from './components/FieldNote'
import { focusFirst } from './focusFirst'

import type { SwapEntry } from '@/types/api'

const loadSwap = () => api.getSwapInfo()

/** Memory's overflow: how much of it is used, and each place it goes to. */
export default function DiskSwap() {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const swap = usePolledResource(loadSwap, 60_000)
  const { retry: readSwap } = swap

  // Create dialog
  const [createOpen, setCreateOpen] = useState(false)
  const [createMode, setCreateMode] = useState<'file' | 'partition'>('file')
  const [createPath, setCreatePath] = useState('')
  const [createSizeMB, setCreateSizeMB] = useState('')
  const [createDevice, setCreateDevice] = useState('')

  // Swap on a device writes over whatever is on it: typed confirmation first,
  // and the server refuses a device that holds data until told to overwrite.
  const [deviceConfirmOpen, setDeviceConfirmOpen] = useState(false)
  const [overwrite, setOverwrite] = useState<{ device: string; signature: string } | null>(null)
  const [creatingDevice, setCreatingDevice] = useState(false)
  // Picked from the devices nothing holds, not typed.
  const devices = useFreeDevices(createOpen && createMode === 'partition', { arrays: true })
  // Set by a press of Create with a field empty: from then on the field says so.
  const [createTried, setCreateTried] = useState(false)

  // Turn off: the route only runs swapoff (see disk_swap.go RemoveSwap).
  // swapoff pulls what is in the swap back into RAM, so the same RAM check the
  // resize dialog makes applies here.
  const [removeTarget, setRemoveTarget] = useState<SwapEntry | null>(null)
  const [removeUnsafe, setRemoveUnsafe] = useState(false)

  // Resize
  const [resizeTarget, setResizeTarget] = useState<SwapEntry | null>(null)

  const resetCreateForm = () => {
    setCreateMode('file')
    setCreatePath('')
    setCreateSizeMB('')
    setCreateDevice('')
    setCreateTried(false)
  }

  // The swap is on; an fstab that could not be written is told apart.
  const sayCreated = (r: { persisted?: boolean; message?: string }) => {
    if (r?.persisted === false) toast.warning(t('disk.swap.notKept'), { description: r.message })
    else toast.success(t('disk.swap.createSuccess'))
  }

  const { run: runCreate, loading: creating } = useApiAction(
    api.createSwap.bind(api),
    {
      errorMsg: t('disk.swap.createFailed'),
      onSuccess: (r) => {
        sayCreated(r)
        setCreateOpen(false)
        resetCreateForm()
        readSwap()
      },
    },
  )

  const pathMissing = createTried && !createPath.trim()
  const sizeMissing = createTried && !createSizeMB.trim()
  const deviceMissing = createTried && !createDevice.trim()

  const handleCreate = () => {
    if (createMode === 'file') {
      if (!createPath.trim() || !createSizeMB.trim()) {
        setCreateTried(true)
        focusFirst([['swap-path', !createPath.trim()], ['swap-size', !createSizeMB.trim()]])
        return
      }
      void runCreate({
        type: 'file',
        path: createPath.trim(),
        size_mb: parseInt(createSizeMB, 10),
      })
    } else {
      if (!createDevice.trim()) {
        setCreateTried(true)
        focusFirst([['swap-device', true]])
        return
      }
      setDeviceConfirmOpen(true)
    }
  }

  const createDeviceSwap = async (force: boolean) => {
    const device = createDevice.trim()
    setCreatingDevice(true)
    try {
      sayCreated(await api.createSwap({ type: 'partition', device, force }))
      setDeviceConfirmOpen(false)
      setOverwrite(null)
      setCreateOpen(false)
      resetCreateForm()
      readSwap()
    } catch (err: unknown) {
      const e = err as { code?: string; details?: Record<string, string> }
      if (!force && e.code === 'DISK_NOT_EMPTY') {
        setDeviceConfirmOpen(false)
        setOverwrite({ device, signature: e.details?.signature ?? '' })
        return
      }
      toast.error(err instanceof Error ? err.message : t('disk.swap.createFailed'))
    } finally {
      setCreatingDevice(false)
    }
  }

  const { run: runRemove, loading: removing } = useApiAction(
    api.removeSwap.bind(api),
    {
      errorMsg: t('disk.swap.removeFailed'),
      onSuccess: (r) => {
        if (r?.kept) toast.warning(t('disk.swap.removedKept'))
        else toast.success(t('disk.swap.removed'))
        setRemoveTarget(null)
        readSwap()
      },
    },
  )

  const handleRemove = () => {
    if (removeTarget) void runRemove(removeTarget.name)
  }

  const openRemove = (entry: SwapEntry) => {
    setRemoveUnsafe(false)
    setRemoveTarget(entry)
  }

  useEffect(() => {
    if (!removeTarget) return
    let cancelled = false
    api.checkSwapResize(removeTarget.name)
      .then((c) => {
        if (!cancelled) setRemoveUnsafe(!c.swapoff_safe)
      })
      .catch(() => {
        // An older node, or nothing to measure: no warning to show.
      })
    return () => { cancelled = true }
  }, [removeTarget])

  if (swap.error && !swap.data) return <ListLoadState loading={false} error={swap.message || t('disk.swap.fetchFailed')} errorTitle={t('disk.swap.fetchFailed')} onRetry={readSwap} />
  if (!swap.data) return <LoadingBlock shape="rows" count={3} />

  const { total = 0, used = 0 } = swap.data
  const entries = swap.data.entries ?? []
  const usedPercent = total > 0 ? (used / total) * 100 : 0
  const kindOf = (e: SwapEntry) => (e.name.startsWith('/dev/zram') ? t('disk.swap.kindMemory') : e.type === 'file' ? t('disk.swap.kindFile') : t('disk.swap.kindPartition'))

  return (
    <div className="space-y-4">
      <PageActions main={<Button size="sm" onClick={() => setCreateOpen(true)}><Plus />{t('disk.swap.createSwap')}</Button>} />
      <h2 className="sr-only">{t('disk.tabs.swap')}</h2>
      <ResourceStatus resource={swap} />

      {entries.length === 0 ? <EmptyState>{t('disk.swap.empty')}</EmptyState> : (
        <>
          <div>
            <p className="text-body">{t('disk.overview.usedOf', { used: formatBytes(used), size: formatBytes(total) })}</p>
            <div className="mt-1.5 h-2 overflow-hidden rounded-full bg-secondary" aria-hidden="true">
              <div className="h-full rounded-full" style={{ width: `${Math.min(usedPercent, 100)}%`, backgroundColor: usageFill(usedPercent) }} />
            </div>
          </div>
          <ul className="divide-y divide-border overflow-hidden rounded-2xl bg-card">
            {entries.map((entry) => (
              <li key={entry.name} className="flex min-h-14 items-center gap-2 py-2 pl-4 pr-2">
                <span className="min-w-0 flex-1">
                  <span className="block text-body font-semibold wrap-anywhere">{entry.name}</span>
                  <span className="block text-caption text-muted-foreground">{kindOf(entry)} · {t('disk.overview.usedOf', { used: formatBytes(entry.used), size: formatBytes(entry.size) })}</span>
                </span>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon-sm" className="shrink-0" aria-label={t('docker.containers.moreFor', { name: entry.name })} title={t('common.moreActions')}><MoreHorizontal /></Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    {entry.type === 'file' && <DropdownMenuItem onSelect={() => setResizeTarget(entry)}><Maximize2 />{t('disk.swap.resize')}</DropdownMenuItem>}
                    <DropdownMenuItem variant="destructive" onSelect={() => openRemove(entry)}><PowerOff />{t('disk.swap.remove')}</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </li>
            ))}
          </ul>
        </>
      )}

      <Link to={href('/tuning')} className="inline-flex min-h-11 items-center rounded-sm px-1 text-body font-semibold text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{t('disk.swap.tuning')}</Link>

      {/* Create Swap Dialog */}
      <Dialog open={createOpen} onOpenChange={(open) => { setCreateOpen(open); if (!open) resetCreateForm() }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.swap.createSwap')}</DialogTitle>
            <DialogDescription>{t('disk.swap.createDescription')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            {/* Mode Toggle */}
            <div className="space-y-2">
              <Label id="swap-create-mode">{t('disk.swap.createMode')}</Label>
              <div className="flex gap-2" role="group" aria-labelledby="swap-create-mode">
                <button
                  type="button"
                  aria-pressed={createMode === 'file'}
                  onClick={() => setCreateMode('file')}
                  className={`flex-1 rounded-xl px-4 py-2.5 text-body font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${
                    createMode === 'file'
                      ? 'bg-primary/10 text-primary ring-1 ring-primary/30'
                      : 'bg-secondary/50 text-muted-foreground hover:bg-secondary'
                  }`}
                >
                  {t('disk.swap.fileBased')}
                </button>
                <button
                  type="button"
                  aria-pressed={createMode === 'partition'}
                  onClick={() => setCreateMode('partition')}
                  className={`flex-1 rounded-xl px-4 py-2.5 text-body font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${
                    createMode === 'partition'
                      ? 'bg-primary/10 text-primary ring-1 ring-primary/30'
                      : 'bg-secondary/50 text-muted-foreground hover:bg-secondary'
                  }`}
                >
                  {t('disk.swap.partitionBased')}
                </button>
              </div>
            </div>

            {createMode === 'file' ? (
              <>
                <div className="space-y-2">
                  <Label htmlFor="swap-path">{t('disk.swap.filePath')}</Label>
                  <Input
                    id="swap-path"
                    placeholder="/swapfile"
                    value={createPath}
                    onChange={(e) => setCreatePath(e.target.value)}
                    aria-invalid={pathMissing || undefined}
                    aria-describedby="swap-path-note"
                  />
                  <FieldNote id="swap-path-note" missing={pathMissing} />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="swap-size">{t('disk.swap.sizeMB')}</Label>
                  <Input
                    id="swap-size"
                    type="number"
                    placeholder="2048"
                    value={createSizeMB}
                    onChange={(e) => setCreateSizeMB(e.target.value)}
                    aria-invalid={sizeMissing || undefined}
                    aria-describedby="swap-size-note"
                  />
                  <FieldNote id="swap-size-note" missing={sizeMissing} hint={t('disk.swap.sizeHint')} />
                </div>
              </>
            ) : (
              <div className="space-y-2">
                <Label htmlFor="swap-device">{t('disk.swap.device')}</Label>
                <FreeDeviceSelect allowOther id="swap-device" value={createDevice} onChange={setCreateDevice} {...devices} invalid={deviceMissing} describedBy="swap-device-note" />
                <FieldNote id="swap-device-note" missing={deviceMissing} />
              </div>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setCreateOpen(false); resetCreateForm() }}>
              {t('common.cancel')}
            </Button>
            <Button
              onClick={handleCreate}
              disabled={creating || creatingDevice}
            >
              {creating ? t('common.creating') : t('common.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <TypeToConfirmDialog
        open={deviceConfirmOpen}
        onOpenChange={setDeviceConfirmOpen}
        title={t('disk.swap.deviceConfirmTitle', { device: createDevice.trim() })}
        description={t('disk.swap.deviceConfirmDesc', { device: createDevice.trim() })}
        confirmPhrase={createDevice.trim()}
        confirmLabel={t('common.create')}
        loading={creatingDevice}
        onConfirm={() => void createDeviceSwap(false)}
      >
        <DeviceFacts device={devices.free.find((d) => d.name === createDevice.trim())} disks={devices.disks} />
      </TypeToConfirmDialog>

      {/* The device holds a file system or a partition table. */}
      <Dialog open={!!overwrite} onOpenChange={(open) => !open && setOverwrite(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.swap.overwriteTitle', { device: overwrite?.device ?? '' })}</DialogTitle>
            <DialogDescription>
              {t('disk.swap.overwriteDesc', { device: overwrite?.device ?? '', signature: overwrite?.signature ?? '' })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOverwrite(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={() => void createDeviceSwap(true)} disabled={creatingDevice}>
              {t('disk.swap.overwrite')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Remove Swap Dialog */}
      <Dialog open={!!removeTarget} onOpenChange={(open) => !open && setRemoveTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.swap.removeTitle', { name: removeTarget?.name ?? '' })}</DialogTitle>
            <DialogDescription>
              <Trans
                i18nKey="disk.swap.removeConfirm"
                values={{ name: removeTarget?.name ?? '' }}
                components={{ strong: <span className="font-semibold font-mono" /> }}
              />
            </DialogDescription>
          </DialogHeader>
          {removeUnsafe && (
            <div role="alert" className="flex items-start gap-2 bg-destructive/10 border border-destructive/30 rounded-xl px-3 py-2.5">
              <AlertTriangle className="h-4 w-4 text-destructive shrink-0 mt-0.5" aria-hidden="true" />
              <p className="text-caption text-destructive">{t('disk.swap.swapoffWarning')}</p>
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setRemoveTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={handleRemove} disabled={removing}>
              {removing ? t('disk.swap.removing') : t('disk.swap.remove')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Resize Swap Dialog */}
      <SwapResizeDialog
        target={resizeTarget}
        onOpenChange={(open) => { if (!open) setResizeTarget(null) }}
        onResized={readSwap}
      />
    </div>
  )
}
