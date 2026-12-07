import { useState, useEffect, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Shield,
  Download,
  Loader2,
  RefreshCw,
  Power,
  PowerOff,
  Plus,
  Trash2,
  Settings2,
  Upload,
  Clock,
  ArrowUpDown,
  Key,
  Copy,
  Check,
  UserPlus,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { toastWarnings } from '@/lib/warnings'
import { formatBytes } from '@/lib/utils'
import { useCopyFeedback } from '@/hooks/useCopyFeedback'
import type { WireGuardStatus, WireGuardInterface } from '@/types/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { AddPeerDialog } from './components/AddPeerDialog'
import { panelHost, reachedOver } from './reachedOver'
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

export default function NetworkWireGuard() {
  const { t } = useTranslation()
  const confirm = useConfirm()

  const [status, setStatus] = useState<WireGuardStatus | null>(null)
  const [interfaces, setInterfaces] = useState<WireGuardInterface[]>([])
  const [loading, setLoading] = useState(true)
  const [installing, setInstalling] = useState(false)

  // Create config dialog
  const [createOpen, setCreateOpen] = useState(false)
  const [createName, setCreateName] = useState('')
  const [createContent, setCreateContent] = useState('')
  const [creating, setCreating] = useState(false)
  // Set by a press of Create with a field empty: from then on the field says so.
  const [createTried, setCreateTried] = useState(false)

  // Edit config dialog
  const [editTarget, setEditTarget] = useState<string | null>(null)
  const [editContent, setEditContent] = useState('')
  const [editSaving, setEditSaving] = useState(false)

  // Toggle (up/down) loading
  const [toggling, setToggling] = useState<string | null>(null)

  // Copied flash for public key buttons
  const { copy, copiedKey } = useCopyFeedback()

  // Add-peer dialog target (form state lives in AddPeerDialog)
  const [peerIface, setPeerIface] = useState<WireGuardInterface | null>(null)

  // Autostart action loading (per interface)
  const [autostartBusy, setAutostartBusy] = useState<string | null>(null)

  // Remove-peer loading (per public key)
  const [removingPeer, setRemovingPeer] = useState<string | null>(null)

  const fetchData = useCallback(async () => {
    try {
      setLoading(true)
      const statusData = await api.getWireGuardStatus()
      setStatus(statusData)

      if (statusData.installed) {
        const ifaceData = await api.getWireGuardInterfaces()
        // An older node answers "peers": null for an interface without peers.
        setInterfaces((ifaceData || []).map((i) => ({ ...i, peers: i.peers ?? [] })))
      }
    } catch {
      toast.error(t('network.wireguard.fetchFailed'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    fetchData()
  }, [fetchData])

  const handleInstall = async () => {
    setInstalling(true)
    try {
      const result = await api.installWireGuard()
      toast.success(t('network.wireguard.installSuccess'))
      // A repository apt could not refresh, which the install went past.
      toastWarnings(result?.warnings, t)
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.installFailed')
      toast.error(msg)
    } finally {
      setInstalling(false)
    }
  }

  const handleToggle = async (iface: WireGuardInterface) => {
    const { name, active } = iface
    // Bringing a tunnel down cuts off whoever reaches this panel through it,
    // and a VPN is often the only way in: asked first, the warning leading
    // when it is this page.
    if (active) {
      const here = reachedOver(panelHost(api.serverUrl, api.currentNode), [iface.address])
      if (!(await confirm({
        title: t('network.wireguard.downTitle', { name }),
        description: `${t('network.wireguard.downConfirm', { name })} ${here ? t('network.wireguard.cutWarningHere') : t('network.wireguard.cutWarning')}`,
        confirmLabel: t('network.wireguard.down'),
        danger: true,
      }))) return
    }
    setToggling(name)
    try {
      if (active) {
        await api.wireGuardInterfaceDown(name)
      } else {
        await api.wireGuardInterfaceUp(name)
      }
      toast.success(active ? t('network.wireguard.downSuccess') : t('network.wireguard.upSuccess'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.toggleFailed')
      toast.error(msg)
    } finally {
      setToggling(null)
    }
  }

  const createNameMissing = createTried && !createName.trim()
  const createContentMissing = createTried && !createContent.trim()

  const handleCreate = async () => {
    if (!createName.trim() || !createContent.trim()) {
      setCreateTried(true)
      document.getElementById(!createName.trim() ? 'wg-create-name' : 'wg-create-content')?.focus()
      return
    }
    setCreating(true)
    try {
      await api.createWireGuardConfig(createName.trim(), createContent)
      toast.success(t('network.wireguard.createSuccess'))
      setCreateOpen(false)
      setCreateName('')
      setCreateContent('')
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.createFailed')
      toast.error(msg)
    } finally {
      setCreating(false)
    }
  }

  const openEdit = async (name: string) => {
    try {
      const data = await api.getWireGuardConfig(name)
      setEditContent(data.content)
      setEditTarget(name)
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.fetchFailed')
      toast.error(msg)
    }
  }

  const handleEditSave = async () => {
    if (!editTarget || !editContent.trim()) return
    // Validate that masked keys are not being saved back
    if (editContent.includes('********')) {
      toast.error(t('network.wireguard.maskedKeyError'))
      return
    }
    setEditSaving(true)
    try {
      await api.updateWireGuardConfig(editTarget, editContent)
      toast.success(t('network.wireguard.updateSuccess'))
      setEditTarget(null)
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.updateFailed')
      toast.error(msg)
    } finally {
      setEditSaving(false)
    }
  }

  const handleDelete = async (name: string) => {
    if (!(await confirm({
      title: t('network.wireguard.deleteTitle'),
      description: t('network.wireguard.deleteConfirm', { name }),
      confirmLabel: t('network.wireguard.deleteTitle'),
      danger: true,
    }))) return
    try {
      await api.deleteWireGuardConfig(name)
      toast.success(t('network.wireguard.deleteSuccess'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.wireguard.deleteFailed')
      toast.error(msg)
    }
  }

  const handleRemovePeer = async (name: string, publicKey: string) => {
    if (!(await confirm({
      title: t('network.wireguard.peers.removePeer'),
      description: t('network.wireguard.peers.removeConfirm', { name, key: `${publicKey.substring(0, 16)}…` }),
      confirmLabel: t('network.wireguard.peers.removePeer'),
      danger: true,
    }))) return
    setRemovingPeer(publicKey)
    try {
      await api.removeWireGuardPeer(name, publicKey)
      toast.success(t('network.wireguard.peers.removed'))
      await fetchData()
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('network.wireguard.peers.removeFailed'))
    } finally {
      setRemovingPeer(null)
    }
  }

  const handleAutostart = async (name: string, enabled: boolean) => {
    setAutostartBusy(name)
    try {
      await api.setWireGuardAutostart(name, enabled)
      // The switch shows the new state; the two-button form (state unknown)
      // stays as it is rather than turning into a switch under the pointer.
      setInterfaces((prev) => prev.map((i) =>
        i.name === name && typeof i.autostart === 'boolean' ? { ...i, autostart: enabled } : i))
      toast.success(enabled
        ? t('network.wireguard.peers.autostartEnabled')
        : t('network.wireguard.peers.autostartDisabled'))
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : t('network.wireguard.peers.autostartFailed'))
    } finally {
      setAutostartBusy(null)
    }
  }

  const handleFileUpload = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    if (!file) return

    const reader = new FileReader()
    reader.onload = () => {
      setCreateContent(reader.result as string)
      // Auto-fill name from filename (without .conf)
      const name = file.name.replace(/\.conf$/, '')
      if (!createName) setCreateName(name)
    }
    reader.readAsText(file)
    e.target.value = ''
  }

  const copyToClipboard = async (text: string, key: string) => {
    if (!(await copy(text, key))) {
      toast.error(t('network.copyFailed'))
    }
  }

  const formatHandshake = (ts: number) => {
    if (!ts || ts === 0) return t('network.wireguard.never')
    const seconds = Math.floor(Date.now() / 1000) - ts
    if (seconds < 60) return t('network.wireguard.secondsAgo', { count: seconds })
    if (seconds < 3600) return t('network.wireguard.minutesAgo', { count: Math.floor(seconds / 60) })
    if (seconds < 86400) return t('network.wireguard.hoursAgo', { count: Math.floor(seconds / 3600) })
    return t('network.wireguard.daysAgo', { count: Math.floor(seconds / 86400) })
  }

  // Loading
  if (loading && !status) {
    return (
      <div className="flex items-center justify-center py-16">
        <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
        <span className="ml-2 text-body text-muted-foreground">{t('common.loading')}</span>
      </div>
    )
  }

  // Not installed
  if (status && !status.installed) {
    return (
      <div className="bg-card rounded-2xl p-8 card-shadow text-center max-w-lg mx-auto">
        <Shield className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
        <h3 className="text-heading font-semibold mb-2">{t('network.wireguard.notInstalled')}</h3>
        <p className="text-body text-muted-foreground mb-6">{t('network.wireguard.notInstalledDesc')}</p>
        <Button onClick={handleInstall} disabled={installing}>
          {installing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
          {installing ? t('network.wireguard.installing') : t('network.wireguard.install')}
        </Button>
      </div>
    )
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-3">
          {status?.version && (
            <span className="text-caption text-muted-foreground">{status.version}</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={fetchData} disabled={loading}>
            <RefreshCw className={loading ? 'animate-spin' : ''} />
            {t('common.refresh')}
          </Button>
          <Button size="sm" onClick={() => { setCreateTried(false); setCreateOpen(true) }}>
            <Plus className="h-3.5 w-3.5" />
            {t('network.wireguard.addConfig')}
          </Button>
        </div>
      </div>

      {/* Empty state */}
      {interfaces.length === 0 && (
        <div className="bg-card rounded-2xl p-8 card-shadow text-center">
          <Shield className="h-10 w-10 text-muted-foreground mx-auto mb-3" />
          <h3 className="text-heading font-semibold mb-1">{t('network.wireguard.noInterfaces')}</h3>
          <p className="text-body text-muted-foreground mb-4">{t('network.wireguard.noInterfacesDesc')}</p>
          <Button size="sm" onClick={() => { setCreateTried(false); setCreateOpen(true) }}>
            <Plus className="h-3.5 w-3.5" />
            {t('network.wireguard.addConfig')}
          </Button>
        </div>
      )}

      {/* Interface Cards */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {interfaces.map((iface) => (
          <div key={iface.name} className="bg-card rounded-2xl p-5 card-shadow">
            {/* Interface Header */}
            <div className="flex items-center justify-between gap-2 mb-4">
              <div className="flex items-center gap-2 min-w-0">
                <Shield className="h-4 w-4 text-primary shrink-0" />
                <span className="text-heading font-semibold truncate min-w-0" title={iface.name}>{iface.name}</span>
                <span className={`inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium shrink-0 ${
                  iface.active
                    ? 'bg-success/10 text-success'
                    : 'bg-secondary text-muted-foreground'
                }`}>
                  {iface.active ? t('network.wireguard.active') : t('network.wireguard.inactive')}
                </span>
              </div>
              <div className="flex items-center gap-1 shrink-0">
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => setPeerIface(iface)}
                  title={t('network.wireguard.peers.addPeer')}
                  aria-label={t('network.wireguard.peers.addPeer')}
                >
                  <UserPlus className="h-4 w-4 text-primary" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => handleToggle(iface)}
                  disabled={toggling === iface.name}
                  title={iface.active ? t('network.wireguard.down') : t('network.wireguard.up')}
                  aria-label={iface.active ? t('network.wireguard.down') : t('network.wireguard.up')}
                >
                  {toggling === iface.name ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : iface.active ? (
                    <PowerOff className="h-4 w-4 text-destructive" />
                  ) : (
                    <Power className="h-4 w-4 text-success" />
                  )}
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => openEdit(iface.name)}
                  title={t('common.edit')}
                  aria-label={t('common.edit')}
                >
                  <Settings2 className="h-4 w-4" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  className="text-destructive hover:text-destructive"
                  onClick={() => handleDelete(iface.name)}
                  title={t('common.delete')}
                  aria-label={t('common.delete')}
                >
                  <Trash2 className="h-4 w-4" />
                </Button>
              </div>
            </div>

            {/* Info */}
            <div className="space-y-2 text-body">
              {iface.address && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground shrink-0">{t('network.wireguard.address')}</span>
                  <span className="font-mono truncate min-w-0 text-right" title={iface.address}>{iface.address}</span>
                </div>
              )}
              {iface.dns && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground shrink-0">DNS</span>
                  <span className="font-mono truncate min-w-0 text-right" title={iface.dns}>{iface.dns}</span>
                </div>
              )}
              {iface.public_key && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground flex items-center gap-1 shrink-0">
                    <Key className="h-3 w-3" />
                    {t('network.wireguard.publicKey')}
                  </span>
                  <button
                    className="font-mono text-caption truncate min-w-0 max-w-[200px] hover:text-primary flex items-center gap-1 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                    onClick={() => copyToClipboard(iface.public_key, iface.name)}
                    title={iface.public_key}
                  >
                    {iface.public_key.substring(0, 20)}…
                    <span className="sr-only">{t('common.copy')}</span>
                    {copiedKey === iface.name ? <Check className="h-3 w-3 text-success" aria-hidden="true" /> : <Copy className="h-3 w-3" aria-hidden="true" />}
                  </button>
                </div>
              )}
              {iface.listen_port > 0 && (
                <div className="flex items-center justify-between">
                  <span className="text-muted-foreground">{t('network.wireguard.listenPort')}</span>
                  <span className="font-mono">{iface.listen_port}</span>
                </div>
              )}
            </div>

            {/* Peers */}
            <div className="mt-4 pt-4 border-t border-border">
              <h4 className="text-caption text-muted-foreground uppercase tracking-wider mb-3">
                {t('network.wireguard.peers.title')} ({iface.peers.length})
              </h4>
              {iface.peers.length === 0 ? (
                <p className="text-caption text-muted-foreground">{t('network.wireguard.peers.noPeers')}</p>
              ) : (
                <div className="space-y-3">
                  {iface.peers.map((peer, idx) => (
                    <div key={idx} className="bg-secondary/30 rounded-xl p-3 space-y-1.5 text-caption">
                      <div className="flex items-start justify-between gap-2">
                        <span className="text-muted-foreground flex items-center gap-1">
                          <Key className="h-3 w-3" />
                          {t('network.wireguard.publicKey')}
                        </span>
                        <div className="flex items-center gap-1">
                          {/* A peer has no name: its key is what tells it from
                              the others, so the whole key is a copy away. */}
                          <button
                            className="font-mono text-caption hover:text-primary flex items-center gap-1 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                            onClick={() => copyToClipboard(peer.public_key, `${iface.name}:${peer.public_key}`)}
                            title={peer.public_key}
                          >
                            {peer.public_key.substring(0, 16)}…
                            <span className="sr-only">{t('common.copy')}</span>
                            {copiedKey === `${iface.name}:${peer.public_key}` ? <Check className="h-3 w-3 text-success" aria-hidden="true" /> : <Copy className="h-3 w-3" aria-hidden="true" />}
                          </button>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="h-5 w-5 text-destructive hover:text-destructive"
                            onClick={() => handleRemovePeer(iface.name, peer.public_key)}
                            disabled={removingPeer === peer.public_key}
                            title={t('network.wireguard.peers.removePeer')}
                            aria-label={t('network.wireguard.peers.removePeer')}
                          >
                            {removingPeer === peer.public_key ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : (
                              <Trash2 className="h-3 w-3" />
                            )}
                          </Button>
                        </div>
                      </div>
                      {peer.endpoint && (
                        <div className="flex items-center justify-between gap-2 min-w-0">
                          <span className="text-muted-foreground shrink-0">{t('network.wireguard.endpoint')}</span>
                          <span className="font-mono truncate min-w-0 text-right" title={peer.endpoint}>{peer.endpoint}</span>
                        </div>
                      )}
                      {peer.allowed_ips && peer.allowed_ips.length > 0 && (
                        <div className="flex items-center justify-between gap-2 min-w-0">
                          <span className="text-muted-foreground shrink-0">{t('network.wireguard.allowedIPs')}</span>
                          <span className="font-mono text-caption truncate min-w-0 text-right" title={peer.allowed_ips.join(', ')}>{peer.allowed_ips.join(', ')}</span>
                        </div>
                      )}
                      <div className="flex items-center justify-between">
                        <span className="text-muted-foreground flex items-center gap-1">
                          <Clock className="h-3 w-3" />
                          {t('network.wireguard.lastHandshake')}
                        </span>
                        <span>{formatHandshake(peer.latest_handshake)}</span>
                      </div>
                      <div className="flex items-center justify-between">
                        <span className="text-muted-foreground flex items-center gap-1">
                          <ArrowUpDown className="h-3 w-3" aria-hidden="true" />
                          {t('network.wireguard.transfer')}
                        </span>
                        <span className="text-muted-foreground">
                          {t('network.tx')} <span className="text-foreground">{formatBytes(peer.transfer_tx)}</span>
                          {' · '}
                          {t('network.rx')} <span className="text-foreground">{formatBytes(peer.transfer_rx)}</span>
                        </span>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>

            {/* Autostart: a switch showing the current state; the two buttons
                only where the node could not tell (an older node, or systemd
                did not answer). */}
            {typeof iface.autostart === 'boolean' ? (
              <div className="mt-4 pt-4 border-t border-border">
                <button
                  role="switch"
                  aria-checked={iface.autostart}
                  className="w-full flex items-center justify-between gap-3 rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 disabled:opacity-60"
                  onClick={() => handleAutostart(iface.name, !iface.autostart)}
                  disabled={autostartBusy === iface.name}
                >
                  <span className="text-caption text-muted-foreground flex items-center gap-1">
                    <Power className="h-3 w-3" aria-hidden="true" />
                    {t('network.wireguard.peers.autostart')}
                  </span>
                  {autostartBusy === iface.name ? (
                    <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" aria-hidden="true" />
                  ) : (
                    <span aria-hidden="true" className={`w-10 h-6 shrink-0 rounded-full transition-colors relative ${
                      iface.autostart ? 'bg-primary' : 'bg-secondary'
                    }`}>
                      <span className={`absolute top-1 w-4 h-4 rounded-full bg-white shadow transition-transform ${
                        iface.autostart ? 'translate-x-5' : 'translate-x-1'
                      }`} />
                    </span>
                  )}
                </button>
              </div>
            ) : (
            <div className="mt-4 pt-4 border-t border-border flex items-center justify-between">
              <span className="text-caption text-muted-foreground flex items-center gap-1">
                <Power className="h-3 w-3" />
                {t('network.wireguard.peers.autostart')}
              </span>
              <div className="flex items-center gap-1.5">
                <Button
                  variant="outline"
                  size="sm"
                  className="h-7 text-caption"
                  onClick={() => handleAutostart(iface.name, true)}
                  disabled={autostartBusy === iface.name}
                >
                  {autostartBusy === iface.name && <Loader2 className="h-3 w-3 animate-spin" />}
                  {t('network.wireguard.peers.autostartEnable')}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  className="h-7 text-caption"
                  onClick={() => handleAutostart(iface.name, false)}
                  disabled={autostartBusy === iface.name}
                >
                  {t('network.wireguard.peers.autostartDisable')}
                </Button>
              </div>
            </div>
            )}
          </div>
        ))}
      </div>

      {/* Add Peer Dialog */}
      <AddPeerDialog
        iface={peerIface}
        onClose={(createdPeer) => {
          setPeerIface(null)
          if (createdPeer) fetchData()
        }}
      />

      {/* Create Config Dialog */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Plus className="h-5 w-5" />
              {t('network.wireguard.addConfig')}
            </DialogTitle>
            <DialogDescription>
              {t('network.wireguard.addConfigDesc')}
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="wg-create-name" className="text-body">{t('network.wireguard.configName')}</Label>
              <Input
                id="wg-create-name"
                value={createName}
                onChange={(e) => setCreateName(e.target.value)}
                placeholder="wg0"
                className="font-mono text-base md:text-body"
                aria-invalid={createNameMissing || undefined}
                aria-describedby="wg-create-name-note"
              />
              <p id="wg-create-name-note" className={`text-caption ${createNameMissing ? 'text-destructive' : 'text-muted-foreground'}`}>
                {createNameMissing ? t('network.required') : t('network.wireguard.configNameHint')}
              </p>
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <Label htmlFor="wg-create-content" className="text-body">{t('network.wireguard.configContent')}</Label>
                {/* sr-only, not hidden: a display:none input leaves the tab
                    order, and the label around it never takes focus. */}
                <label className="cursor-pointer rounded-sm focus-within:ring-2 focus-within:ring-ring">
                  <input
                    type="file"
                    accept=".conf"
                    className="sr-only"
                    onChange={handleFileUpload}
                  />
                  <span className="inline-flex items-center gap-1 text-caption text-primary hover:text-primary/80 font-medium">
                    <Upload className="h-3 w-3" />
                    {t('network.wireguard.uploadFile')}
                  </span>
                </label>
              </div>
              <textarea
                id="wg-create-content"
                aria-invalid={createContentMissing || undefined}
                aria-describedby={createContentMissing ? 'wg-create-content-note' : undefined}
                value={createContent}
                onChange={(e) => setCreateContent(e.target.value)}
                placeholder={`[Interface]\nPrivateKey = ...\nAddress = 10.0.0.2/24\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = ...\nEndpoint = vpn.example.com:51820\nAllowedIPs = 0.0.0.0/0`}
                className="flex w-full rounded-xl border-0 bg-secondary/50 px-3 py-2 text-base md:text-body font-mono transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring min-h-[200px] resize-none"
                rows={10}
              />
              {createContentMissing && <p id="wg-create-content-note" className="text-caption text-destructive">{t('network.required')}</p>}
            </div>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleCreate} disabled={creating}>
              {creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t('common.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Edit Config Dialog */}
      <Dialog open={!!editTarget} onOpenChange={(open) => !open && setEditTarget(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Settings2 className="h-5 w-5" />
              {t('network.wireguard.editConfig')} — {editTarget}
            </DialogTitle>
            <DialogDescription>
              {t('network.wireguard.editConfigDesc')}
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-4">
            <textarea
              aria-label={t('network.wireguard.configContent')}
              value={editContent}
              onChange={(e) => setEditContent(e.target.value)}
              className="flex w-full rounded-xl border-0 bg-secondary/50 px-3 py-2 text-base md:text-body font-mono transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring min-h-[250px] resize-none"
              rows={12}
            />
            <p className="text-caption text-muted-foreground">{t('network.wireguard.editConfigHint')}</p>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setEditTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleEditSave} disabled={editSaving || !editContent.trim()}>
              {editSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t('common.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
