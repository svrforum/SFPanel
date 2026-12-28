import { useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { TriangleAlert } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useApiAction } from '@/hooks/useApiAction'
import type { Filesystem } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { ExpandFilesystemDialog } from './ExpandFilesystemDialog'
import { NativeSelect } from './NativeSelect'
import { DeviceFacts, FreeDeviceSelect } from './FreeDeviceSelect'
import { useFreeDevices } from '../useFreeDevices'
import { FieldNote } from './FieldNote'
import { focusFirst } from '../focusFirst'

const FORMAT_FS_TYPES = ['ext4', 'xfs', 'btrfs']

/** What a disk can be mounted for: a file system, not a member of something else. */
const NOT_MOUNTABLE = new Set(['LVM2_member', 'zfs_member', 'linux_raid_member', 'swap', 'crypto_LUKS'])

export type FilesystemAction = 'mount' | 'format' | 'expand'

/**
 * What is done to a server's file systems, each in a dialog of its own that
 * the overview opens: mounting, formatting, growing, and unmounting the one
 * named by unmountTarget.
 */
export function FilesystemDialogs({ action, onClose, unmountTarget, onUnmountClose, onChanged }: {
  action: FilesystemAction | null
  onClose: () => void
  unmountTarget: Filesystem | null
  onUnmountClose: () => void
  onChanged: () => void
}) {
  const { t } = useTranslation()
  const formatOpen = action === 'format'
  const mountOpen = action === 'mount'
  // Format dialog
  const [formatDevice, setFormatDevice] = useState('')
  const [formatFsType, setFormatFsType] = useState('ext4')
  const [formatLabel, setFormatLabel] = useState('')
  const [formatConfirmOpen, setFormatConfirmOpen] = useState(false)
  // The device is picked from those nothing holds, not typed: the typed-out
  // confirmation only asked for the same typo again.
  const formatDevices = useFreeDevices(formatOpen, { arrays: true, volumes: true })
  // Set by a press of Format or Mount with a field empty: from then on the
  // field says so.
  const [formatTried, setFormatTried] = useState(false)
  const [mountTried, setMountTried] = useState(false)

  // Mount dialog
  const [mountDevice, setMountDevice] = useState('')
  const devices = useFreeDevices(mountOpen, { arrays: true, volumes: true })
  const mountDevices = { ...devices, free: devices.free.filter((d) => d.fstype && !NOT_MOUNTABLE.has(d.fstype)) }
  // A place of its own for it, until one is typed: by its label, else its name.
  const [pointTyped, setPointTyped] = useState(false)
  const pickMountDevice = (name: string) => {
    setMountDevice(name)
    if (pointTyped) return
    const picked = mountDevices.free.find((d) => d.name === name)
    const leaf = (picked?.label || picked?.name || '').replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '').toLowerCase()
    setMountPoint(leaf ? `/mnt/${leaf}` : '')
  }
  const [mountPoint, setMountPoint] = useState('')
  const [mountFsType, setMountFsType] = useState('')
  const [mountOptions, setMountOptions] = useState('')
  // Default on: someone mounting a disk from the panel almost always means it
  // to still be there tomorrow, and the surprise runs the other way — a data
  // disk that silently vanished on the next boot.
  const [mountPersist, setMountPersist] = useState(true)
  const [unmountForget, setUnmountForget] = useState(true)

  const resetFormatForm = () => {
    setFormatTried(false)
    setFormatDevice('')
    setFormatFsType('ext4')
    setFormatLabel('')
  }

  const resetMountForm = () => {
    setMountTried(false)
    setPointTyped(false)
    setMountDevice('')
    setMountPoint('')
    setMountFsType('')
    setMountOptions('')
    setMountPersist(true)
  }

  const { run: runFormat, loading: formatting } = useApiAction(
    api.formatPartition.bind(api),
    {
      successMsg: t('disk.filesystems.formatSuccess'),
      errorMsg: t('disk.filesystems.formatFailed'),
      onSuccess: () => {
        setFormatConfirmOpen(false)
        onClose()
        resetFormatForm()
        onChanged()
      },
    },
  )

  const handleFormat = () => {
    if (!formatDevice.trim() || !formatFsType) return
    void runFormat({
      device: formatDevice.trim(),
      fs_type: formatFsType,
      label: formatLabel.trim() || undefined,
    })
  }

  const { run: runMount, loading: mounting } = useApiAction(
    api.mountFilesystem.bind(api),
    {
      errorMsg: t('disk.filesystems.mountFailed'),
      onSuccess: (result) => {
        // Mounted, but the fstab line was refused: that is not the success
        // the operator asked for, and the server's reason is the useful part.
        if (mountPersist && result?.persisted === false) {
          toast.warning(t('disk.filesystems.mountNotKept'), { description: result.message, duration: 12000 })
        } else {
          toast.success(t('disk.filesystems.mountSuccess'))
        }
        onClose()
        resetMountForm()
        onChanged()
      },
    },
  )

  const handleMount = () => {
    if (!mountDevice.trim() || !mountPoint.trim()) {
      setMountTried(true)
      focusFirst([['mount-device', !mountDevice.trim()], ['mount-point', !mountPoint.trim()]])
      return
    }
    void runMount({
      device: mountDevice.trim(),
      mount_point: mountPoint.trim(),
      fs_type: mountFsType.trim() || undefined,
      options: mountOptions.trim() || undefined,
      persist: mountPersist,
    })
  }

  const { run: runUnmount, loading: unmounting } = useApiAction(
    api.unmountFilesystem.bind(api),
    {
      errorMsg: t('disk.filesystems.unmountFailed'),
      onSuccess: (result) => {
        if (unmountForget && result?.forgot === false) {
          toast.warning(t('disk.filesystems.unmountNotForgotten'), { description: result.message, duration: 12000 })
        } else {
          toast.success(t('disk.filesystems.unmountSuccess'))
        }
        onUnmountClose()
        onChanged()
      },
    },
  )

  const handleUnmount = () => {
    // Forget the fstab entry too, or the disk comes back at the next boot and
    // the unmount looks like it did not take.
    if (unmountTarget) void runUnmount(unmountTarget.mount_point, unmountForget)
  }

  return (
    <>
      {/* Format Dialog */}
      <Dialog open={formatOpen} onOpenChange={(open) => { if (!open) { onClose(); resetFormatForm() } }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.filesystems.formatTitle')}</DialogTitle>
            <DialogDescription>{t('disk.filesystems.formatDescription')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="format-device">{t('disk.filesystems.device')}</Label>
              <FreeDeviceSelect
                allowOther
                id="format-device"
                value={formatDevice}
                onChange={setFormatDevice}
                {...formatDevices}
                invalid={formatTried && !formatDevice}
                describedBy="format-device-note"
              />
              <FieldNote id="format-device-note" missing={formatTried && !formatDevice} />
            </div>
            <div className="space-y-2">
              <Label htmlFor="format-fs">{t('disk.filesystems.fsType')}</Label>
              <NativeSelect
                id="format-fs"
                value={formatFsType}
                onChange={(e) => setFormatFsType(e.target.value)}
                className="w-full"
              >
                {FORMAT_FS_TYPES.map((fs) => (
                  <option key={fs} value={fs}>{fs}</option>
                ))}
              </NativeSelect>
            </div>
            <div className="space-y-2">
              <Label htmlFor="format-label">{t('disk.filesystems.label')}</Label>
              <Input
                id="format-label"
                placeholder={t('disk.filesystems.labelPlaceholder')}
                value={formatLabel}
                onChange={(e) => setFormatLabel(e.target.value)}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { onClose(); resetFormatForm() }}>
              {t('common.cancel')}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                if (!formatDevice) {
                  setFormatTried(true)
                  focusFirst([['format-device', true]])
                  return
                }
                setFormatConfirmOpen(true)
              }}
              disabled={formatting}
            >
              {formatting ? t('disk.filesystems.formatting') : t('disk.filesystems.format')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Format Type-to-Confirm */}
      <TypeToConfirmDialog
        open={formatConfirmOpen}
        onOpenChange={setFormatConfirmOpen}
        title={t('disk.filesystems.formatConfirmTitle', { device: formatDevice })}
        description={t('disk.filesystems.formatConfirmDesc', { device: formatDevice })}
        confirmPhrase={formatDevice}
        confirmLabel={t('disk.filesystems.format')}
        loading={formatting}
        onConfirm={handleFormat}
      >
        <DeviceFacts device={formatDevices.free.find((d) => d.name === formatDevice)} disks={formatDevices.disks} />
      </TypeToConfirmDialog>

      {/* Mount Dialog */}
      <Dialog open={mountOpen} onOpenChange={(open) => { if (!open) { onClose(); resetMountForm() } }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.filesystems.mountTitle')}</DialogTitle>
            <DialogDescription>{t('disk.filesystems.mountDescription')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="mount-device">{t('disk.filesystems.device')}</Label>
              <FreeDeviceSelect
                allowOther
                none={t('disk.filesystems.nothingToMount')}
                id="mount-device"
                value={mountDevice}
                onChange={pickMountDevice}
                {...mountDevices}
                invalid={mountTried && !mountDevice.trim()}
                describedBy="mount-device-note"
              />
              <FieldNote id="mount-device-note" missing={mountTried && !mountDevice.trim()} />
            </div>
            <div className="space-y-2">
              <Label htmlFor="mount-point">{t('disk.filesystems.mountPoint')}</Label>
              <Input
                id="mount-point"
                placeholder="/mnt/data"
                value={mountPoint}
                onChange={(e) => { setPointTyped(true); setMountPoint(e.target.value) }}
                aria-invalid={(mountTried && !mountPoint.trim()) || undefined}
                aria-describedby="mount-point-note"
              />
              <FieldNote id="mount-point-note" missing={mountTried && !mountPoint.trim()} />
            </div>
            <details className="rounded-xl bg-secondary/40 px-3 py-2">
              <summary className="cursor-pointer text-body font-medium">{t('disk.filesystems.advanced')}</summary>
              <div className="mt-3 space-y-4">
                <div className="space-y-2">
                  <Label htmlFor="mount-fstype">{t('disk.filesystems.fsType')}</Label>
                  <Input
                    id="mount-fstype"
                    placeholder={t('disk.filesystems.autoDetect')}
                    value={mountFsType}
                    onChange={(e) => setMountFsType(e.target.value)}
                  />
                </div>
                <div className="space-y-2">
                  <Label htmlFor="mount-options">{t('disk.filesystems.options')}</Label>
                  <Input
                    id="mount-options"
                    placeholder="defaults,noatime"
                    value={mountOptions}
                    onChange={(e) => setMountOptions(e.target.value)}
                  />
                </div>
              </div>
            </details>
            <label className="flex cursor-pointer items-start gap-3">
              <input
                type="checkbox"
                checked={mountPersist}
                onChange={(e) => setMountPersist(e.target.checked)}
                className="mt-0.5 h-4 w-4 rounded border-border accent-primary"
              />
              <span>
                <span className="block text-body font-medium">{t('disk.filesystems.persist')}</span>
                <span className="block text-caption text-muted-foreground">{t('disk.filesystems.persistDesc')}</span>
              </span>
            </label>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => { onClose(); resetMountForm() }}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleMount} disabled={mounting}>
              {mounting ? t('disk.filesystems.mounting') : t('disk.filesystems.mount')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Unmount Confirmation Dialog */}
      <Dialog open={!!unmountTarget} onOpenChange={(open) => !open && onUnmountClose()}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('disk.filesystems.unmountTitle')}</DialogTitle>
            <DialogDescription>
              <Trans
                i18nKey="disk.filesystems.unmountConfirm"
                values={{ device: unmountTarget?.source ?? '', mountPoint: unmountTarget?.mount_point ?? '' }}
                components={{ strong: <span className="font-semibold font-mono" /> }}
              />
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-3">
            {/* General warning */}
            <div className="flex gap-3 rounded-xl bg-warning/10 p-3">
              <TriangleAlert className="h-4 w-4 text-warning flex-shrink-0 mt-0.5" />
              <p className="text-caption text-warning/90 leading-relaxed">
                {t('disk.filesystems.unmountWarning')}
              </p>
            </div>

            {/* The fstab side of the same action. Leaving the entry behind
                means the disk returns at the next boot, which reads as the
                unmount not having worked. Only entries this panel wrote are
                touched — a hand-written one is left alone by the server. */}
            <label className="flex cursor-pointer items-start gap-3">
              <input
                type="checkbox"
                checked={unmountForget}
                onChange={(e) => setUnmountForget(e.target.checked)}
                className="mt-0.5 h-4 w-4 rounded border-border accent-primary"
              />
              <span>
                <span className="block text-body font-medium">{t('disk.filesystems.forget')}</span>
                <span className="block text-caption text-muted-foreground">{t('disk.filesystems.forgetDesc')}</span>
              </span>
            </label>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => onUnmountClose()}>
              {t('common.cancel')}
            </Button>
            <Button variant="destructive" onClick={handleUnmount} disabled={unmounting}>
              {unmounting ? t('disk.filesystems.unmounting') : t('disk.filesystems.unmount')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Expand Dialog */}
      <ExpandFilesystemDialog open={action === 'expand'} onOpenChange={(open) => { if (!open) onClose() }} onExpanded={async () => onChanged()} />
    </>
  )
}
