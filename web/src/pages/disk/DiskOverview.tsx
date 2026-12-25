import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowUpFromLine, ChevronDown, ChevronRight, HardDrive, MoreHorizontal, Network, Plug, Plus, Trash2, Unplug } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { realFilesystems } from '@/lib/filesystems'
import { formatBytes } from '@/lib/utils'
import { usageFill, usageText } from '@/lib/usage'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import { useConfirm } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { PageActions } from '@/components/PageActions'
import ResourceStatus from '@/components/ResourceStatus'
import { StatusPill } from '@/components/StatusPill'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { FilesystemDialogs, type FilesystemAction } from './components/FilesystemDialogs'
import { FilesystemLine } from './components/FilesystemLine'
import { NetworkShareDialog } from './components/NetworkShareDialog'
import { SmartInfoDialog } from './components/SmartInfoDialog'
import type { BlockDevice, Filesystem, NetworkShare } from '@/types/api'

const EVERY_MS = 60_000
const loadFilesystems = () => api.getFilesystems()
const loadShares = () => api.getNetworkShares()
const loadDisks = () => api.getDiskOverview()

/** The drive itself: what it is, and behind its line its partitions. */
function DiskLine({ disk, onSmart }: { disk: BlockDevice; onSmart?: () => void }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const kind = !disk.rotational || disk.type === 'ssd' ? 'SSD' : 'HDD'
  return (
    <li className="px-4 py-2">
      <div className="flex items-center gap-2">
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring">
          {open ? <ChevronDown className="size-4 shrink-0 text-muted-foreground" /> : <ChevronRight className="size-4 shrink-0 text-muted-foreground" />}
          <span className="min-w-0">
            <span className="block text-body font-semibold wrap-anywhere">{disk.model || disk.name}</span>
            <span className="block text-caption text-muted-foreground wrap-anywhere">{[disk.owner, kind, formatBytes(disk.size), disk.name].filter(Boolean).join(' · ')}</span>
          </span>
        </button>
        {onSmart && <Button variant="outline" size="sm" className="shrink-0" onClick={onSmart}>{t('disk.smart.title')}</Button>}
      </div>
      {open && (
        <div className="space-y-2 pb-2 pl-6 text-caption text-muted-foreground">
          <p className="wrap-anywhere">{[disk.serial && `${t('disk.overview.serial')} ${disk.serial}`, disk.transport && disk.transport.toUpperCase()].filter(Boolean).join(' · ')}</p>
          {(disk.children ?? []).length > 0 && (
            <ul className="space-y-1">
              {(disk.children ?? []).map((c) => (
                <li key={c.name} className="flex flex-wrap items-center gap-x-2">
                  <span className="font-mono text-foreground">{c.name}</span>
                  <span>{[formatBytes(c.size), c.fstype, c.mountpoint].filter(Boolean).join(' · ')}</span>
                  {/* It holds a boot loader; Proxmox keeps its own unmounted, so no mount point says so. */}
                  {c.boot && <StatusPill tone="warning">{t('disk.bootBadge')}</StatusPill>}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </li>
  )
}

/**
 * How full every disk is, fullest first, with the network drives among them:
 * one that is not connected or does not answer stands first and can be
 * connected there. The drives themselves come after. Each of the three lists
 * is read on its own, so that one that fails hides none of the others.
 */
export default function DiskOverview() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { href } = useServerScope()
  const filesystems = usePolledResource(loadFilesystems, EVERY_MS)
  const shares = usePolledResource(loadShares, EVERY_MS)
  const disks = usePolledResource(loadDisks, EVERY_MS)
  const [action, setAction] = useState<FilesystemAction | null>(null)
  const [unmountTarget, setUnmountTarget] = useState<Filesystem | null>(null)
  const [shareOpen, setShareOpen] = useState(false)
  const [smartDisk, setSmartDisk] = useState<string | null>(null)
  const [systemOpen, setSystemOpen] = useState(false)
  const [guestsOpen, setGuestsOpen] = useState(false)
  const [busy, setBusy] = useState<string | null>(null)

  const { retry: readFilesystems } = filesystems
  const { retry: readShares } = shares
  const { retry: readDisks } = disks
  const readAgain = useCallback(() => { readFilesystems(); readShares(); readDisks() }, [readFilesystems, readShares, readDisks])

  const all = filesystems.data ?? []
  const drives = shares.data?.shares ?? []
  const driveAt = new Map(drives.map((d) => [d.mount_point, d]))
  const real = realFilesystems(all)
  const silent = all.filter((fs) => fs.unresponsive)
  const off = drives.filter((d) => !d.mounted)
  const system = all.filter((fs) => !real.includes(fs) && !fs.unresponsive)

  const onDrive = async (drive: NetworkShare, run: () => Promise<unknown>, done: string) => {
    setBusy(drive.mount_point)
    try {
      await run()
      toast.success(done)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setBusy(null)
      readAgain()
    }
  }
  const connect = (d: NetworkShare) => onDrive(d, () => api.mountNetworkShare(d.mount_point), t('disk.shares.mountDone', { mount: d.mount_point }))
  const disconnect = (d: NetworkShare) => onDrive(d, () => api.unmountNetworkShare(d.mount_point), t('disk.shares.unmountDone', { mount: d.mount_point }))
  const remove = async (d: NetworkShare) => {
    if (!await confirm({
      title: t('disk.shares.removeTitle'),
      description: t('disk.shares.removeConfirm', { mount: d.mount_point }),
      confirmLabel: t('disk.shares.removeTitle'),
      danger: true,
    })) return
    await onDrive(d, () => api.removeNetworkShare(d.mount_point), t('disk.shares.removed', { mount: d.mount_point }))
  }

  // What can be done with a line: a drive is disconnected or removed, a disk
  // unmounted where the server would do it. Nothing, and there is no menu.
  const menu = (mountPoint: string, fs?: Filesystem) => {
    const drive = driveAt.get(mountPoint)
    if (!drive && (!fs || fs.protected)) return undefined
    if (drive && !drive.mounted && !drive.managed) return undefined
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" disabled={busy === mountPoint} aria-label={t('docker.containers.moreFor', { name: mountPoint })} title={t('common.moreActions')}><MoreHorizontal /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {drive?.mounted && <DropdownMenuItem onSelect={() => void disconnect(drive)}><Unplug />{t('disk.shares.disconnect')}</DropdownMenuItem>}
          {drive?.managed && <DropdownMenuItem variant="destructive" onSelect={() => void remove(drive)}><Trash2 />{t('disk.shares.removeTitle')}</DropdownMenuItem>}
          {!drive && fs && <DropdownMenuItem onSelect={() => setUnmountTarget(fs)}><Unplug />{t('disk.filesystems.unmount')}</DropdownMenuItem>}
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }
  const usageAt = (path: string) => href(`/disk/usage?path=${encodeURIComponent(path)}`)
  const byHand = (d?: NetworkShare) => (d && !d.managed ? t('disk.shares.byHand') : undefined)

  const list = disks.data ?? []
  // On Proxmox VE every guest's volume is listed beside the host's disks; the
  // server names their owner.
  const hostDisks = list.filter((d) => !d.owner)
  const guestVolumes = list.filter((d) => d.owner)

  return (
    <div className="space-y-4">
      <PageActions
        main={(
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button size="sm"><Plus />{t('disk.overview.attach')}</Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={() => setAction('mount')}><HardDrive />{t('disk.overview.attachDisk')}</DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setShareOpen(true)}><Network />{t('disk.tabs.shares')}</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        menu={(
          <>
            <DropdownMenuItem onSelect={() => setAction('expand')}><ArrowUpFromLine />{t('disk.filesystems.expand')}</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onSelect={() => setAction('format')}><HardDrive />{t('disk.filesystems.format')}</DropdownMenuItem>
          </>
        )}
      />
      <h2 className="sr-only">{t('disk.tabs.overview')}</h2>

      {filesystems.error && !filesystems.data ? (
        <ListLoadState loading={false} error={filesystems.message || t('disk.filesystems.fetchFailed')} errorTitle={t('disk.filesystems.fetchFailed')} onRetry={readFilesystems} />
      ) : !filesystems.data && filesystems.loading ? <LoadingBlock shape="rows" count={4} /> : (
        <>
          <ResourceStatus resource={filesystems} />
          {shares.error && <ListLoadState loading={false} error={shares.message || t('disk.shares.loadFailed')} errorTitle={t('disk.shares.loadFailed')} onRetry={readShares} />}
          {real.length + silent.length + off.length === 0 ? <EmptyState>{t('disk.filesystems.empty')}</EmptyState> : (
            <ul className="divide-y divide-border overflow-hidden rounded-2xl bg-card">
              {off.map((d) => (
                <FilesystemLine key={`off-${d.mount_point}`} name={d.mount_point} state={t('disk.shares.notConnected')} meta={[d.type === 'nfs' ? 'NFS' : 'SMB', d.source, byHand(d)]}
                  action={<Button size="sm" variant="outline" loading={busy === d.mount_point} onClick={() => void connect(d)}><Plug />{t('disk.shares.connect')}</Button>}
                  menu={menu(d.mount_point)} />
              ))}
              {silent.map((fs) => (
                <FilesystemLine key={`silent-${fs.mount_point}`} name={fs.mount_point} state={t('disk.filesystems.unresponsive')} meta={[driveAt.has(fs.mount_point) ? driveAt.get(fs.mount_point)!.type === 'nfs' ? 'NFS' : 'SMB' : fs.fstype, fs.source]} menu={menu(fs.mount_point, fs)} />
              ))}
              {real.map((fs) => {
                const drive = driveAt.get(fs.mount_point)
                return (
                  <FilesystemLine
                    key={`${fs.source}-${fs.mount_point}`}
                    name={fs.mount_point}
                    to={usageAt(fs.mount_point)}
                    percent={fs.use_percent}
                    percentClass={usageText(fs.use_percent)}
                    fill={usageFill(fs.use_percent)}
                    meta={[t('disk.overview.usedOf', { used: formatBytes(fs.used), size: formatBytes(fs.size) }), t('disk.overview.left', { free: formatBytes(fs.available) }), drive ? drive.type === 'nfs' ? 'NFS' : 'SMB' : fs.fstype, fs.source.replace(/^\/dev\//, ''), byHand(drive)]}
                    menu={menu(fs.mount_point, fs)}
                  />
                )
              })}
            </ul>
          )}
          {system.length > 0 && (
            <div>
              <Button variant="ghost" size="sm" className="text-muted-foreground" aria-expanded={systemOpen} onClick={() => setSystemOpen(!systemOpen)}>
                {systemOpen ? <ChevronDown /> : <ChevronRight />}{t('disk.overview.systemMounts', { count: system.length })}
              </Button>
              {systemOpen && (
                <ul className="mt-1 divide-y divide-border overflow-hidden rounded-2xl bg-card">
                  {system.map((fs, i) => (
                    <FilesystemLine key={`${fs.source}-${fs.mount_point}-${i}`} name={fs.mount_point} meta={[fs.fstype, fs.size > 0 && t('disk.overview.usedOf', { used: formatBytes(fs.used), size: formatBytes(fs.size) })]} />
                  ))}
                </ul>
              )}
            </div>
          )}
        </>
      )}

      <section className="space-y-2">
        <h2 className="px-1 text-body font-semibold">{t('disk.overview.disks')}</h2>
        {disks.error && !disks.data ? (
          <ListLoadState loading={false} error={disks.message || t('disk.overview.fetchFailed')} errorTitle={t('disk.overview.fetchFailed')} onRetry={readDisks} />
        ) : !disks.data ? <LoadingBlock shape="rows" count={2} /> : (
          <>
            {list.length === 0 && <EmptyState>{t('disk.overview.noDisks')}</EmptyState>}
            {hostDisks.length > 0 && (
              <ul className="divide-y divide-border overflow-hidden rounded-2xl bg-card">
                {hostDisks.map((d) => <DiskLine key={d.name} disk={d} onSmart={() => setSmartDisk(d.name)} />)}
              </ul>
            )}
            {guestVolumes.length > 0 && (
              <div>
                <Button variant="ghost" size="sm" className="text-muted-foreground" aria-expanded={guestsOpen} onClick={() => setGuestsOpen(!guestsOpen)}>
                  {guestsOpen ? <ChevronDown /> : <ChevronRight />}{t('disk.overview.guestVolumes', { count: guestVolumes.length })}
                </Button>
                {guestsOpen && (
                  <>
                    <p className="px-1 py-1 text-caption text-muted-foreground">{t('disk.overview.guestVolumesHint')}</p>
                    <ul className="divide-y divide-border overflow-hidden rounded-2xl bg-card">{guestVolumes.map((d) => <DiskLine key={d.name} disk={d} />)}</ul>
                  </>
                )}
              </div>
            )}
          </>
        )}
      </section>

      <FilesystemDialogs action={action} onClose={() => setAction(null)} unmountTarget={unmountTarget} onUnmountClose={() => setUnmountTarget(null)} onChanged={readAgain} />
      <NetworkShareDialog open={shareOpen} onClose={() => setShareOpen(false)} onAdded={readAgain} />
      <SmartInfoDialog diskName={smartDisk} onOpenChange={(open) => { if (!open) setSmartDisk(null) }} />
    </div>
  )
}
