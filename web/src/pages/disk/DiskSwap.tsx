import { useState, useEffect, useCallback } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Plus, PowerOff, MemoryStick, Save, Maximize2, AlertTriangle } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { formatBytes } from '@/lib/utils'
import { usageFill } from '@/lib/usage'
import { useApiAction } from '@/hooks/useApiAction'
import { useServerScope } from '@/hooks/useServerScope'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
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
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { SwapResizeDialog } from './components/SwapResizeDialog'
import { DeviceFacts, FreeDeviceSelect } from './components/FreeDeviceSelect'
import { TabLoading, RefreshButton } from './components/TabToolbar'
import { useFreeDevices } from './useFreeDevices'
import { FieldNote } from './components/FieldNote'
import { focusFirst } from './focusFirst'

import type { SwapEntry, SwapInfo } from '@/types/api'

// The kernel takes 0–200 (100 weighs swap and file cache alike), and a server
// swapping to compressed memory is tuned above 100: a slider that ended there
// showed 180 at its end and could only ever lower it.
const SWAPPINESS_MAX = 200

export default function DiskSwap() {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const [summary, setSummary] = useState<Omit<SwapInfo, 'entries'>>({ total: 0, used: 0, free: 0, swappiness: 60 })
  const [entries, setEntries] = useState<SwapEntry[]>([])
  const [loading, setLoading] = useState(true)

  // Swappiness
  const [swappiness, setSwappiness] = useState(60)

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

  const fetchSwap = useCallback(async () => {
    try {
      setLoading(true)
      const data = await api.getSwapInfo()
      setSummary({
        total: data.total ?? 0,
        used: data.used ?? 0,
        free: data.free ?? 0,
        swappiness: data.swappiness ?? 60,
      })
      setSwappiness(data.swappiness ?? 60)
      setEntries(data.entries || [])
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('disk.swap.fetchFailed')
      toast.error(message)
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    fetchSwap()
  }, [fetchSwap])

  const resetCreateForm = () => {
    setCreateMode('file')
    setCreatePath('')
    setCreateSizeMB('')
    setCreateDevice('')
    setCreateTried(false)
  }

  const { run: runSaveSwappiness, loading: savingSwappiness } = useApiAction(
    api.setSwappiness.bind(api),
    {
      successMsg: t('disk.swap.swappinessSaved'),
      errorMsg: t('disk.swap.swappinessFailed'),
      onSuccess: () => {
        void fetchSwap()
      },
    },
  )

  const { run: runCreate, loading: creating } = useApiAction(
    api.createSwap.bind(api),
    {
      successMsg: t('disk.swap.createSuccess'),
      errorMsg: t('disk.swap.createFailed'),
      onSuccess: () => {
        setCreateOpen(false)
        resetCreateForm()
        void fetchSwap()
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
      await api.createSwap({ type: 'partition', device, force })
      toast.success(t('disk.swap.createSuccess'))
      setDeviceConfirmOpen(false)
      setOverwrite(null)
      setCreateOpen(false)
      resetCreateForm()
      void fetchSwap()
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
      successMsg: t('disk.swap.removed'),
      errorMsg: t('disk.swap.removeFailed'),
      onSuccess: () => {
        setRemoveTarget(null)
        void fetchSwap()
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

  const usedPercent = summary.total > 0 ? (summary.used / summary.total) * 100 : 0

  if (loading) {
    return <TabLoading />
  }

  return (
    <div className="space-y-4 mt-4">
      {/* Toolbar */}
      <div className="flex items-center justify-end gap-2">
        <RefreshButton onClick={fetchSwap} loading={loading} />
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <Plus />
          {t('disk.swap.createSwap')}
        </Button>
      </div>

      {/* Summary Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <div className="bg-card rounded-2xl p-4">
          <div className="flex items-center gap-2 mb-1">
            <MemoryStick className="h-4 w-4 text-primary" />
            <span className="text-body text-muted-foreground">{t('disk.swap.total')}</span>
          </div>
          <div className="text-2xl font-bold">{formatBytes(summary.total)}</div>
        </div>
        <div className="bg-card rounded-2xl p-4">
          <div className="flex items-center gap-2 mb-1">
            <MemoryStick className="h-4 w-4 text-warning" />
            <span className="text-body text-muted-foreground">{t('disk.swap.used')}</span>
          </div>
          <div className="text-2xl font-bold">{formatBytes(summary.used)}</div>
          {summary.total > 0 && (
            <div className="mt-2 h-1.5 bg-secondary rounded-full overflow-hidden">
              <div
                className="h-full rounded-full transition-[width] duration-500"
                style={{
                  width: `${Math.min(usedPercent, 100)}%`,
                  backgroundColor: usageFill(usedPercent),
                }}
              />
            </div>
          )}
        </div>
        <div className="bg-card rounded-2xl p-4">
          <div className="flex items-center gap-2 mb-1">
            <MemoryStick className="h-4 w-4 text-success" />
            <span className="text-body text-muted-foreground">{t('disk.swap.free')}</span>
          </div>
          <div className="text-2xl font-bold text-success">{formatBytes(summary.free)}</div>
        </div>
      </div>

      {/* Swappiness Control */}
      <div className="bg-card rounded-2xl p-5">
        <div className="flex items-center justify-between mb-3">
          <div>
            <h2 id="swappiness-title" className="text-body font-semibold">{t('disk.swap.swappiness')}</h2>
            <p className="text-caption text-muted-foreground mt-0.5">{t('disk.swap.swappinessDescription')}</p>
            <p className="text-caption text-muted-foreground mt-0.5">
              {t('disk.swap.alsoInTuning')}{' '}
              <Link to={href('/tuning')} className="text-primary underline underline-offset-2">{t('disk.swap.openTuning')}</Link>
            </p>
          </div>
          <div className="flex items-center gap-3">
            <span className="text-lg font-bold min-w-[40px] text-right">{swappiness}</span>
            <Button
              variant="outline"
              size="sm"
              onClick={() => void runSaveSwappiness(swappiness)}
              disabled={savingSwappiness || swappiness === summary.swappiness}
             
            >
              <Save className="h-3.5 w-3.5" />
              {t('common.save')}
            </Button>
          </div>
        </div>
        <div className="flex items-center gap-3">
          <span className="text-caption text-muted-foreground w-4">0</span>
          <input
            type="range"
            aria-labelledby="swappiness-title"
            min={0}
            max={SWAPPINESS_MAX}
            value={swappiness}
            onChange={(e) => setSwappiness(parseInt(e.target.value, 10))}
            className="flex-1 h-2 bg-secondary rounded-full appearance-none cursor-pointer accent-primary outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
          />
          <span className="text-caption text-muted-foreground w-7">{SWAPPINESS_MAX}</span>
        </div>
        <div className="flex items-center justify-between mt-1 text-caption text-muted-foreground">
          <span>{t('disk.swap.preferRAM')}</span>
          <span>{t('disk.swap.preferSwap')}</span>
        </div>
      </div>

      {/* Swap Entries Table */}
      <div className="bg-card rounded-2xl overflow-hidden">
        <Table>
          <TableHeader>
            <TableRow className="border-border/50">
              <TableHead className="text-caption">{t('common.name')}</TableHead>
              <TableHead className="text-caption">{t('disk.swap.type')}</TableHead>
              <TableHead className="text-caption">{t('disk.swap.size')}</TableHead>
              <TableHead className="text-caption">{t('disk.swap.usedCol')}</TableHead>
              <TableHead className="text-caption">{t('disk.swap.priority')}</TableHead>
              <TableHead className="text-right text-caption">{t('common.actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.length === 0 && (
              <TableRow>
                <TableCell colSpan={6} className="text-center text-muted-foreground py-8">
                  {t('disk.swap.empty')}
                </TableCell>
              </TableRow>
            )}
            {entries.map((entry) => (
              <TableRow key={entry.name}>
                <TableCell className="font-medium font-mono text-sm max-w-[200px] truncate" title={entry.name}>
                  {entry.name}
                </TableCell>
                <TableCell>
                  <span className="inline-flex items-center px-1.5 py-0 rounded text-caption font-medium border border-border">
                    {entry.type}
                  </span>
                </TableCell>
                <TableCell className="text-muted-foreground">{formatBytes(entry.size)}</TableCell>
                <TableCell className="text-muted-foreground">{formatBytes(entry.used)}</TableCell>
                <TableCell className="text-muted-foreground font-mono text-caption">{entry.priority}</TableCell>
                <TableCell className="text-right">
                  <div className="flex items-center justify-end gap-1">
                    {entry.type === 'file' && (
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title={t('disk.swap.resize')}
                        aria-label={t('disk.swap.resize')}
                        onClick={() => setResizeTarget(entry)}
                      >
                        <Maximize2 />
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      title={t('disk.swap.remove')}
                      aria-label={t('disk.swap.remove')}
                      onClick={() => openRemove(entry)}
                    >
                      <PowerOff />
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>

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
        onResized={fetchSwap}
      />
    </div>
  )
}
