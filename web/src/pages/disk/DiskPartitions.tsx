import { useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus, Trash2, HardDrive } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { formatBytes } from '@/lib/utils'
import { useApiAction } from '@/hooks/useApiAction'
import { partitionNumber } from './partitionNumber'
import { deleteBlocked, logicalPartitions } from './partitionRules'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Checkbox } from '@/components/ui/checkbox'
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
import { NativeSelect } from './components/NativeSelect'
import { FieldNote } from './components/FieldNote'
import { focusFirst } from './focusFirst'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { PageActions } from '@/components/PageActions'
import { ListLoadState } from '@/components/ListLoadState'
import { TabLoading } from './components/TabToolbar'

import type { BlockDevice } from '@/types/api'

type PhysicalDisk = BlockDevice
type DiskPartitionChild = NonNullable<BlockDevice['children']>[number]

const FS_TYPES = ['ext4', 'xfs', 'btrfs', 'swap']

export default function DiskPartitions() {
  const { t } = useTranslation()
  const [disks, setDisks] = useState<PhysicalDisk[]>([])
  const [loading, setLoading] = useState(true)
  // A failed read is not an empty one: it is said in the list's place.
  const [failure, setFailure] = useState<string | null>(null)
  const [selectedDisk, setSelectedDisk] = useState<string>('')
  const [createOpen, setCreateOpen] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<DiskPartitionChild | null>(null)
  const [tableOpen, setTableOpen] = useState(false)

  // Create form state
  const [newStart, setNewStart] = useState('')
  const [newEnd, setNewEnd] = useState('')
  const [newFsType, setNewFsType] = useState('ext4')
  const [newFormat, setNewFormat] = useState(true)
  // Set by a press of Create with a field empty: from then on the field says so.
  const [createTried, setCreateTried] = useState(false)

  const fetchDisks = useCallback(async () => {
    try {
      const data = await api.getDiskOverview()
      setFailure(null)
      // A guest's volume on Proxmox VE (owner set) is not the host's to
      // partition, and the server refuses it.
      const diskDevices = (data || []).filter((d: PhysicalDisk) => (d.type === 'disk' || !d.type) && !d.owner)
      setDisks(diskDevices)
      if (diskDevices.length > 0) {
        // Functional update keeps selectedDisk out of the deps, so changing the
        // dropdown selection stays a pure local operation (no lsblk refetch).
        setSelectedDisk((cur) => cur || diskDevices[0].name)
      }
    } catch (err: unknown) {
      setFailure(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useVisibleInterval(() => void fetchDisks(), 60_000)

  const currentDisk = disks.find((d) => d.name === selectedDisk)
  const partitions = currentDisk?.children || []

  const resetCreateForm = () => {
    setNewStart('')
    setNewEnd('')
    setNewFsType('ext4')
    setNewFormat(true)
    setCreateTried(false)
  }

  const { run: runCreate, loading: creating } = useApiAction(
    api.createPartition.bind(api),
    {
      successMsg: newFormat
        ? t('disk.partitions.createdAndFormatted', { fs: newFsType })
        : t('disk.partitions.createSuccess'),
      errorMsg: t('disk.partitions.createFailed'),
      onSuccess: () => {
        setCreateOpen(false)
        resetCreateForm()
        void fetchDisks()
      },
    },
  )

  const startMissing = createTried && !newStart.trim()
  const endMissing = createTried && !newEnd.trim()

  const handleCreate = async () => {
    if (!selectedDisk) return
    if (!newStart.trim() || !newEnd.trim()) {
      setCreateTried(true)
      focusFirst([['part-start', !newStart.trim()], ['part-end', !newEnd.trim()]])
      return
    }
    const result = await runCreate(selectedDisk, {
      start: newStart.trim(),
      end: newEnd.trim(),
      fs_type: newFsType,
      format: newFormat,
    })
    // A partition that was made but could not be formatted is still there.
    if (result === undefined) void fetchDisks()
  }

  const { run: runDelete, loading: deleting } = useApiAction(
    api.deletePartition.bind(api),
    {
      successMsg: t('disk.partitions.deleted'),
      errorMsg: t('disk.partitions.deleteFailed'),
      onSuccess: () => {
        setDeleteTarget(null)
        void fetchDisks()
      },
    },
  )

  const { run: runCreateTable, loading: creatingTable } = useApiAction(
    api.createPartitionTable.bind(api),
    {
      successMsg: t('disk.partitions.tableCreated'),
      errorMsg: t('disk.partitions.tableCreateFailed'),
      onSuccess: () => {
        setTableOpen(false)
        void fetchDisks()
      },
    },
  )

  // A new disk arrives without a partition table, and parted will not make a
  // partition there. Offered only for a disk with nothing on it: a filesystem
  // across the whole disk has no partition table either.
  const needsTable = !!currentDisk && currentDisk.pttype === '' && !currentDisk.fstype && partitions.length === 0

  const handleDelete = () => {
    if (!deleteTarget) return
    const number = partitionNumber(selectedDisk, deleteTarget.name)
    if (!number) {
      toast.error(t('disk.partitions.deleteFailed'))
      return
    }
    void runDelete(selectedDisk, number)
  }

  if (loading) {
    return <TabLoading />
  }
  if (failure) return <ListLoadState loading={false} error={failure} errorTitle={t('disk.partitions.fetchFailed')} onRetry={() => void fetchDisks()} />

  return (
    <div className="space-y-4">
      <PageActions main={<Button size="sm" onClick={() => { setCreateTried(false); setCreateOpen(true) }} disabled={!selectedDisk}><Plus />{t('disk.partitions.createPartition')}</Button>} />
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-3 min-w-0">
          <div className="flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
            <Label htmlFor="partitions-disk" className="text-body">{t('disk.partitions.selectDisk')}</Label>
          </div>
          <NativeSelect
            id="partitions-disk"
            value={selectedDisk}
            onChange={(e) => setSelectedDisk(e.target.value)}
            className="min-w-0 max-w-full"
          >
            {disks.map((d) => (
              <option key={d.name} value={d.name}>
                {d.name} — {d.model || t('disk.overview.unknownModel')} ({formatBytes(d.size)})
              </option>
            ))}
          </NativeSelect>
        </div>
      </div>

      {/* Partitions Table */}
      <div className="bg-card rounded-2xl overflow-hidden">
        <Table>
          <TableHeader>
            <TableRow className="border-border/50">
              <TableHead className="text-caption">{t('common.name')}</TableHead>
              <TableHead className="text-caption">{t('disk.partitions.size')}</TableHead>
              <TableHead className="text-caption">{t('disk.partitions.type')}</TableHead>
              <TableHead className="text-caption">{t('disk.partitions.fsType')}</TableHead>
              <TableHead className="text-caption">{t('disk.partitions.mountPoint')}</TableHead>
              <TableHead className="text-right text-caption">{t('common.actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {partitions.length === 0 && (
              <TableRow>
                <TableCell colSpan={6} className="text-center text-muted-foreground py-8">
                  {needsTable ? (
                    <div className="flex flex-col items-center gap-3">
                      <span>{t('disk.partitions.noTable')}</span>
                      <Button size="sm" variant="outline" onClick={() => setTableOpen(true)}>
                        {t('disk.partitions.createTable')}
                      </Button>
                    </div>
                  ) : (
                    t('disk.partitions.empty')
                  )}
                </TableCell>
              </TableRow>
            )}
            {partitions.map((p) => {
              const logical = currentDisk ? logicalPartitions(currentDisk, p) : null
              const blocked = currentDisk ? deleteBlocked(currentDisk, p) : null
              return (
                <TableRow key={p.name}>
                  <TableCell className="font-medium font-mono text-sm">
                    <span className="inline-flex items-center gap-1.5">
                      {p.name}
                      {p.boot && (
                        <span className="inline-flex items-center px-1.5 py-0 rounded text-caption font-medium font-sans bg-warning/10 text-warning" title={t('disk.partitions.bootHint')}>
                          {t('disk.bootBadge')}
                        </span>
                      )}
                    </span>
                  </TableCell>
                  <TableCell className="text-muted-foreground">{formatBytes(p.size)}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {logical && logical.length > 0
                      ? t('disk.partitions.extendedHolding', { names: logical.join(', ') })
                      : p.parttypename || p.type || '-'}
                  </TableCell>
                  <TableCell>
                    {p.fstype ? (
                      <span className="inline-flex items-center px-1.5 py-0 rounded text-caption font-medium border border-border">
                        {p.fstype}
                      </span>
                    ) : (
                      <span className="text-muted-foreground">-</span>
                    )}
                  </TableCell>
                  <TableCell className="text-muted-foreground font-mono text-caption">
                    {p.mountpoint || '-'}
                  </TableCell>
                  <TableCell className="text-right">
                    {/* Why Delete is off, in the row: a disabled button's
                        title reaches no touch, keyboard or screen reader. */}
                    <div className="flex items-center justify-end gap-2">
                      {blocked && (
                        <span className="text-caption text-muted-foreground whitespace-nowrap text-right">
                          {blocked === 'system' ? t('disk.partitions.blockedSystem') : blocked === 'mounted' ? t('disk.partitions.blockedMounted') : blocked === 'boot' ? t('disk.partitions.blockedBoot') : t('disk.partitions.extendedNoDelete')}
                        </span>
                      )}
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title={t('common.delete')}
                        aria-label={t('common.delete')}
                        onClick={() => setDeleteTarget(p)}
                        disabled={blocked !== null}
                      >
                        <Trash2 />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>

      {/* Create Partition Dialog */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.partitions.createPartition')}</DialogTitle>
            <DialogDescription>
              {t('disk.partitions.createDescription', { disk: selectedDisk })}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="part-start">{t('disk.partitions.start')}</Label>
              <Input
                id="part-start"
                placeholder="0%"
                value={newStart}
                onChange={(e) => setNewStart(e.target.value)}
                aria-invalid={startMissing || undefined}
                aria-describedby="part-start-note"
              />
              <FieldNote id="part-start-note" missing={startMissing} hint={t('disk.partitions.startHint')} />
            </div>
            <div className="space-y-2">
              <Label htmlFor="part-end">{t('disk.partitions.end')}</Label>
              <Input
                id="part-end"
                placeholder="100%"
                value={newEnd}
                onChange={(e) => setNewEnd(e.target.value)}
                aria-invalid={endMissing || undefined}
                aria-describedby="part-end-note"
              />
              <FieldNote id="part-end-note" missing={endMissing} hint={t('disk.partitions.endHint')} />
            </div>
            <div className="space-y-2">
              <Label htmlFor="part-fs">{t('disk.partitions.fsType')}</Label>
              <NativeSelect
                id="part-fs"
                value={newFsType}
                onChange={(e) => setNewFsType(e.target.value)}
                className="w-full"
              >
                {FS_TYPES.map((fs) => (
                  <option key={fs} value={fs}>{fs}</option>
                ))}
              </NativeSelect>
              {/* Without it the choice is only the partition type parted
                  records, and the new partition is left empty. */}
              <label className="flex items-center gap-2 text-body">
                <Checkbox checked={newFormat} onCheckedChange={(v) => setNewFormat(v === true)} />
                {t('disk.partitions.formatAfterCreate')}
              </label>
              {!newFormat && (
                <p className="text-caption text-muted-foreground">{t('disk.partitions.typeOnlyHint')}</p>
              )}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { setCreateOpen(false); resetCreateForm() }}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => void handleCreate()} disabled={creating}>
              {creating ? t('common.creating') : t('common.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <TypeToConfirmDialog
        open={tableOpen}
        onOpenChange={setTableOpen}
        title={t('disk.partitions.createTableTitle', { name: selectedDisk })}
        description={t('disk.partitions.createTableDesc', { name: selectedDisk })}
        confirmPhrase={selectedDisk}
        confirmLabel={t('disk.partitions.createTable')}
        loading={creatingTable}
        onConfirm={() => void runCreateTable(selectedDisk)}
      />

      {/* Delete Confirmation Dialog */}
      <TypeToConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t('disk.partitions.deleteTitle', { name: deleteTarget?.name ?? '' })}
        description={t('disk.partitions.deleteConfirmDesc', { name: deleteTarget?.name ?? '' })}
        confirmPhrase={deleteTarget?.name ?? ''}
        confirmLabel={t('disk.partitions.deletePartition')}
        loading={deleting}
        onConfirm={handleDelete}
      />
    </div>
  )
}
