import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Search, Loader2 } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'

import type { NetworkShareInput, NetworkShareTools } from '@/types/api'

const EMPTY_FORM: NetworkShareInput = {
  type: 'cifs',
  server: '',
  share: '',
  mount_point: '',
  username: '',
  password: '',
  domain: '',
  options: '',
  read_only: false,
}

/** Attaches a share of a NAS or a file server: tried first, and kept in fstab once it mounts. */
export function NetworkShareDialog({ open, onClose, onAdded }: { open: boolean; onClose: () => void; onAdded: () => void }) {
  const { t } = useTranslation()
  const [tools, setTools] = useState<NetworkShareTools | null>(null)
  const [form, setForm] = useState<NetworkShareInput>(EMPTY_FORM)
  const [busy, setBusy] = useState(false)
  const [testing, setTesting] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [discovered, setDiscovered] = useState<string[] | null>(null)

  const isSMB = form.type === 'cifs'
  // The mount helper for the selected type. Its absence is the difference
  // between a clear "install cifs-utils" and the kernel's opaque
  // "unknown filesystem type 'cifs'".
  const toolReady = tools ? (isSMB ? tools.cifs.installed : tools.nfs.installed) : true

  useEffect(() => {
    if (!open) return
    setForm(EMPTY_FORM)
    setDiscovered(null)
    // Without the answer the server is the judge of what is installed.
    api.getNetworkShareTools().then(setTools, () => {})
  }, [open])

  // Suggest a mount point from the share name so the common case needs no
  // typing, but never overwrite something the operator already edited.
  const suggestMountPoint = (share: string) => {
    if (!share) return
    const leaf = share.replace(/^\/+/, '').split('/').filter(Boolean).pop() ?? ''
    const slug = leaf.replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '').toLowerCase()
    if (slug) setForm((f) => (f.mount_point ? f : { ...f, mount_point: `/mnt/${slug}` }))
  }

  const handleDiscover = async () => {
    if (!form.server) {
      toast.error(t('disk.shares.serverRequired'))
      return
    }
    setDiscovering(true)
    try {
      const res = await api.discoverNetworkShares(form.type, form.server, form.username || undefined)
      setDiscovered(res.shares ?? [])
      if (!res.shares?.length) toast.info(t('disk.shares.noSharesFound'))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('disk.shares.discoverFailed'))
    } finally {
      setDiscovering(false)
    }
  }

  const handleTest = async () => {
    setTesting(true)
    try {
      const res = await api.testNetworkShare(form)
      if (res.warning) toast.warning(res.warning)
      else toast.success(t('disk.shares.testOk'))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('disk.shares.testFailed'))
    } finally {
      setTesting(false)
    }
  }

  const handleAdd = async () => {
    setBusy(true)
    try {
      await api.addNetworkShare(form)
      toast.success(t('disk.shares.added'))
      onClose()
      onAdded()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('disk.shares.addFailed'))
    } finally {
      setBusy(false)
    }
  }

  const handleInstallTool = async () => {
    setBusy(true)
    try {
      await api.installNetworkShareTools(form.type)
      toast.success(t('disk.shares.installDone', { pkg: isSMB ? tools?.cifs.package : tools?.nfs.package }))
      setTools(await api.getNetworkShareTools())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('disk.shares.installFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
      <Dialog open={open} onOpenChange={(next) => { if (!next) onClose() }}>
        <DialogContent className="sm:max-w-lg max-h-[85vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t('disk.shares.add')}</DialogTitle>
            <DialogDescription>{t('disk.shares.addDescription')}</DialogDescription>
          </DialogHeader>

          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label id="share-type">{t('disk.shares.type')}</Label>
              <div className="flex gap-2" role="group" aria-labelledby="share-type">
                {(['cifs', 'nfs'] as const).map((v) => (
                  <button
                    key={v}
                    type="button"
                    aria-pressed={form.type === v}
                    onClick={() => setForm((f) => ({ ...f, type: v, share: '' }))}
                    className={cn(
                      'flex-1 rounded-lg border px-3 py-2 text-body font-medium transition-colors',
                      form.type === v
                        ? 'border-primary bg-primary/10 text-primary'
                        : 'border-border hover:bg-accent',
                    )}
                  >
                    {v === 'cifs' ? t('disk.shares.typeSmb') : t('disk.shares.typeNfs')}
                  </button>
                ))}
              </div>
            </div>

            {!toolReady && (
              <div className="rounded-lg border border-warning/40 bg-warning/10 p-3 space-y-2">
                <p className="text-caption text-foreground">
                  {t('disk.shares.toolMissing', {
                    pkg: isSMB ? tools?.cifs.package : tools?.nfs.package,
                  })}
                </p>
                <Button loading={busy} size="sm" variant="outline" onClick={() => void handleInstallTool()} disabled={busy}>
                  {t('disk.shares.install')}
                </Button>
              </div>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="share-server">{t('disk.shares.server')}</Label>
              <div className="flex gap-2">
                <Input
                  id="share-server"
                  value={form.server}
                  onChange={(e) => setForm((f) => ({ ...f, server: e.target.value }))}
                  placeholder="192.168.1.50"
                />
                <Button variant="outline" size="sm" onClick={() => void handleDiscover()} disabled={discovering} aria-label={t('disk.shares.browse')}>
                  {discovering ? <Loader2 className="h-4 w-4 animate-spin" /> : <Search className="h-4 w-4" />}
                  <span className="ml-1.5 hidden sm:inline">{t('disk.shares.browse')}</span>
                </Button>
              </div>
            </div>

            {discovered !== null && discovered.length > 0 && (
              <div className="rounded-lg border border-border bg-secondary/40 p-2">
                <p id="share-picks" className="text-caption text-muted-foreground mb-1.5 px-1">{t('disk.shares.pickShare')}</p>
                <div className="flex flex-wrap gap-1.5" role="group" aria-labelledby="share-picks">
                  {discovered.map((name) => (
                    <button
                      key={name}
                      type="button"
                      aria-pressed={form.share === name}
                      onClick={() => { setForm((f) => ({ ...f, share: name })); suggestMountPoint(name) }}
                      className={cn(
                        'rounded-md border px-2 py-1 text-caption font-mono transition-colors',
                        form.share === name ? 'border-primary bg-primary/10 text-primary' : 'border-border hover:bg-accent',
                      )}
                    >
                      {name}
                    </button>
                  ))}
                </div>
              </div>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="share-name">
                {isSMB ? t('disk.shares.shareName') : t('disk.shares.exportPath')}
              </Label>
              <Input
                id="share-name"
                value={form.share}
                onChange={(e) => setForm((f) => ({ ...f, share: e.target.value }))}
                onBlur={(e) => suggestMountPoint(e.target.value)}
                placeholder={isSMB ? 'photos' : '/export/media'}
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="share-mount">{t('disk.shares.mountPoint')}</Label>
              <Input
                id="share-mount"
                value={form.mount_point}
                onChange={(e) => setForm((f) => ({ ...f, mount_point: e.target.value }))}
                placeholder="/mnt/photos"
              />
            </div>

            {isSMB && (
              <div className="grid grid-cols-2 gap-2">
                <div className="space-y-1.5">
                  <Label htmlFor="share-user">{t('disk.shares.username')}</Label>
                  <Input
                    id="share-user"
                    value={form.username}
                    autoComplete="off"
                    onChange={(e) => setForm((f) => ({ ...f, username: e.target.value }))}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="share-pass">{t('disk.shares.password')}</Label>
                  <Input
                    id="share-pass"
                    type="password"
                    value={form.password}
                    autoComplete="new-password"
                    onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
                  />
                </div>
              </div>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="share-opts">{t('disk.shares.options')}</Label>
              <Input
                id="share-opts"
                value={form.options}
                onChange={(e) => setForm((f) => ({ ...f, options: e.target.value }))}
                placeholder={isSMB ? 'uid=1000,gid=1000,vers=3.0' : 'rsize=131072,wsize=131072'}
              />
              <p className="text-caption text-muted-foreground">{t('disk.shares.optionsHint')}</p>
            </div>

            <label className="flex items-center gap-2 text-body">
              <input
                type="checkbox"
                checked={form.read_only}
                onChange={(e) => setForm((f) => ({ ...f, read_only: e.target.checked }))}
                className="h-4 w-4 rounded border-border"
              />
              {t('disk.shares.readOnly')}
            </label>

            <p className="text-caption text-muted-foreground">{t('disk.shares.bootSafetyNote')}</p>
          </div>

          <DialogFooter className="gap-2">
            <Button loading={testing} variant="outline" onClick={() => void handleTest()} disabled={testing || busy || !toolReady}>
              {t('disk.shares.test')}
            </Button>
            <Button loading={busy} onClick={() => void handleAdd()} disabled={busy || testing || !toolReady}>
              {t('disk.shares.connect')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
  )
}
