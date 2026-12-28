import { useState } from 'react'
import { toast } from 'sonner'
import { Trans, useTranslation } from 'react-i18next'
import { Plus, Trash2 } from 'lucide-react'
import { api } from '@/lib/api'
import { useApiAction } from '@/hooks/useApiAction'
import { Button } from '@/components/ui/button'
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
import { TabsContent } from '@/components/ui/tabs'
import { FreeDeviceSelect } from '../FreeDeviceSelect'
import { FieldNote } from '../FieldNote'
import { focusFirst } from '../../focusFirst'
import { useFreeDevices } from '../../useFreeDevices'

import type { PhysicalVolume } from '@/types/api'

/** Physical Volumes tab: PV table + create/delete dialogs. */
export function PVSection({ pvs, onChanged }: {
  pvs: PhysicalVolume[]
  /** Called after any successful mutation so the parent can refetch. */
  onChanged: () => void
}) {
  const { t } = useTranslation()
  const [createOpen, setCreateOpen] = useState(false)
  const [device, setDevice] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<PhysicalVolume | null>(null)
  // Picked from the devices nothing holds, not typed.
  const devices = useFreeDevices(createOpen, { arrays: true })
  // Set by a press of Create with nothing picked: from then on it says so.
  const [createTried, setCreateTried] = useState(false)

  // Single close-and-reset path, used by onOpenChange and the cancel button.
  const closeCreate = () => {
    setCreateOpen(false)
    setDevice('')
    setCreateTried(false)
  }

  const [creating, setCreating] = useState(false)
  // The picked device holds something: what, and the question whether to lose it.
  const [overwrite, setOverwrite] = useState<{ device: string; signature: string } | null>(null)

  const create = async (name: string, force: boolean) => {
    setCreating(true)
    try {
      await api.createPV(name, force)
      toast.success(t('disk.lvm.pv.createSuccess'))
      setOverwrite(null)
      closeCreate()
      onChanged()
    } catch (err: unknown) {
      const e = err as { code?: string; details?: Record<string, string> }
      if (!force && e.code === 'DISK_NOT_EMPTY') {
        setOverwrite({ device: name, signature: e.details?.signature ?? '' })
        return
      }
      toast.error(err instanceof Error ? err.message : t('disk.lvm.pv.createFailed'))
    } finally {
      setCreating(false)
    }
  }

  const handleCreate = () => {
    if (!device.trim()) {
      setCreateTried(true)
      focusFirst([['pv-device', true]])
      return
    }
    void create(device.trim(), false)
  }

  const { run: runDelete, loading: deleting } = useApiAction(
    api.removePV.bind(api),
    {
      successMsg: t('disk.lvm.pv.deleted'),
      errorMsg: t('disk.lvm.pv.deleteFailed'),
      onSuccess: () => {
        setDeleteTarget(null)
        onChanged()
      },
    },
  )

  const handleDelete = () => {
    if (deleteTarget) void runDelete(deleteTarget.name)
  }

  return (
    <TabsContent value="pv">
      <div className="space-y-3 mt-3">
        <div className="flex items-center justify-end">
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('disk.lvm.pv.create')}
          </Button>
        </div>
        <div className="bg-card rounded-2xl overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow className="border-border/50">
                <TableHead className="text-caption">{t('common.name')}</TableHead>
                <TableHead className="text-caption">{t('disk.lvm.pv.vgName')}</TableHead>
                <TableHead className="text-caption">{t('disk.lvm.size')}</TableHead>
                <TableHead className="text-caption">{t('disk.lvm.free')}</TableHead>
                <TableHead className="text-caption">{t('disk.lvm.attr')}</TableHead>
                <TableHead className="text-right text-caption">{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pvs.length === 0 && (
                <TableRow>
                  <TableCell colSpan={6} className="text-center text-muted-foreground py-8">
                    {t('disk.lvm.pv.empty')}
                  </TableCell>
                </TableRow>
              )}
              {pvs.map((pv) => (
                <TableRow key={pv.name}>
                  <TableCell className="font-medium font-mono text-sm">{pv.name}</TableCell>
                  <TableCell className="text-muted-foreground">{pv.vg_name || '-'}</TableCell>
                  <TableCell className="text-muted-foreground">{pv.size}</TableCell>
                  <TableCell className="text-muted-foreground">{pv.free}</TableCell>
                  <TableCell className="font-mono text-caption text-muted-foreground">{pv.attr}</TableCell>
                  <TableCell className="text-right">
                    {/* Why Delete is off, in the row: a disabled button's
                        title reaches no touch, keyboard or screen reader. */}
                    <div className="flex items-center justify-end gap-2">
                      {pv.vg_name && (
                        <span className="text-caption text-muted-foreground whitespace-normal text-right">{t('disk.lvm.pv.inVg')}</span>
                      )}
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        title={t('common.delete')}
                        aria-label={t('common.delete')}
                        onClick={() => setDeleteTarget(pv)}
                        disabled={!!pv.vg_name}
                      >
                        <Trash2 />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      </div>

      {/* Create PV Dialog */}
      <Dialog open={createOpen} onOpenChange={(open) => { if (open) setCreateOpen(true); else closeCreate() }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.lvm.pv.create')}</DialogTitle>
            <DialogDescription>{t('disk.lvm.pv.createDescription')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="pv-device">{t('disk.lvm.pv.device')}</Label>
            <FreeDeviceSelect allowOther id="pv-device" value={device} onChange={setDevice} {...devices} invalid={createTried && !device} describedBy="pv-device-note" />
            <FieldNote id="pv-device-note" missing={createTried && !device} />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={closeCreate}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleCreate} disabled={creating}>
              {creating ? t('common.creating') : t('common.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* The device holds a file system or a partition table. */}
      <Dialog open={!!overwrite} onOpenChange={(open) => !open && setOverwrite(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.swap.overwriteTitle', { device: overwrite?.device ?? '' })}</DialogTitle>
            <DialogDescription>
              {t('disk.lvm.pv.overwriteDesc', { device: overwrite?.device ?? '', signature: overwrite?.signature ?? '' })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOverwrite(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={() => { if (overwrite) void create(overwrite.device, true) }} disabled={creating}>
              {t('disk.swap.overwrite')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Delete PV Dialog */}
      <Dialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.lvm.pv.deleteTitle', { name: deleteTarget?.name ?? '' })}</DialogTitle>
            <DialogDescription>
              <Trans
                i18nKey="disk.lvm.pv.deleteConfirm"
                values={{ name: deleteTarget?.name ?? '' }}
                components={{ strong: <span className="font-semibold font-mono" /> }}
              />
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={handleDelete} disabled={deleting}>
              {t('disk.lvm.pv.remove')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </TabsContent>
  )
}
