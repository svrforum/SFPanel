import { useState, useCallback, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Network as NetworkIcon,
  Settings2,
  Cable,
  Link2,
  Shield,
  Globe,
  Router,
  Plus,
  Trash2,
  ChevronDown,
  ChevronRight,
  AlertTriangle,
  Container,
  Waypoints,
  Layers,
  Monitor,
  Info,
  ExternalLink,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { ApplyConfirmBar } from './ApplyConfirmBar'
 import { gatewayField } from './gatewayField'
import { initialConfig } from './staticConfig'
import { useConfirm } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { Row, RowList } from '@/components/RowList'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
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
import { InterfaceCard } from './components/InterfaceCard'
import { BondCreateDialog } from './components/BondCreateDialog'
import { classifyInterfaces } from './classifyInterfaces'

import type { NetworkInterfaceInfo, InterfaceConfig, NetworkRoute } from '@/types/api'
import { LoadingBlock } from '@/components/LoadingBlock'

interface DNSConfig {
  servers: string[]
}

interface Capabilities {
  stack: string
  platform: string
  writable: boolean
  reason?: string
}

// The Proxmox web UI of the host this page shows. A remote cluster node's
// address is not known here, so it is only offered for the node the browser
// reached.
function proxmoxUiUrl(): string | null {
  if (api.currentNode) return null
  try {
    const host = api.serverUrl ? new URL(api.serverUrl).hostname : window.location.hostname
    return `https://${host}:8006`
  } catch {
    return null
  }
}

export default function NetworkInterfaces() {
  const { t } = useTranslation()
  const confirm = useConfirm()

  // Data state
  const [interfaces, setInterfaces] = useState<NetworkInterfaceInfo[]>([])
  const [routes, setRoutes] = useState<NetworkRoute[]>([])
  const [dnsConfig, setDnsConfig] = useState<DNSConfig>({ servers: [] })
  const [loading, setLoading] = useState(true)
  // A failed read is said where the list would be, not as "no interfaces".
  const [loadError, setLoadError] = useState<string | null>(null)
  // Saved and not applied. The server knows too: without asking it, a reload
  // lost the Apply button while /etc/netplan held the change for the next boot.
  const [hasChanges, setHasChanges] = useState(false)

  // Interface config dialog
  const [configTarget, setConfigTarget] = useState<NetworkInterfaceInfo | null>(null)
  const [configMode, setConfigMode] = useState<'dhcp' | 'static'>('dhcp')
  const [configAddresses, setConfigAddresses] = useState('')
  // Whether the dialog managed to read the interface's saved gateway. False
  // means "we do not know", which is different from "there is none".
  // Unix ms deadline of an unconfirmed apply, or null.
  const [confirmDeadline, setConfirmDeadline] = useState<number | null>(null)
  const [applyError, setApplyError] = useState<string>()
  const [gatewayKnown, setGatewayKnown] = useState(false)
  const [configGateway4, setConfigGateway4] = useState('')
  const [configGateway6, setConfigGateway6] = useState('')
  const [configDns, setConfigDns] = useState('')
  const [configMtu, setConfigMtu] = useState('')
  const [configSaving, setConfigSaving] = useState(false)

  // DNS edit state
  const [dnsEditing, setDnsEditing] = useState(false)
  const [dnsInput, setDnsInput] = useState('')
  const [dnsSaving, setDnsSaving] = useState(false)

  // Bond create dialog
  const [bondCreateOpen, setBondCreateOpen] = useState(false)

  // Apply config dialog
  const [applyDialogOpen, setApplyDialogOpen] = useState(false)
  const [applying, setApplying] = useState(false)
  // "Keep it" of the bar that replaces the Apply button once applied.
  const keepRef = useRef<HTMLButtonElement>(null)

  const [routesOpen, setRoutesOpen] = useState(false)
  // Docker section collapsed
  const [dockerCollapsed, setDockerCollapsed] = useState(true)
  // VM & CT section collapsed: a Proxmox node has three or four links per guest NIC.
  const [guestsCollapsed, setGuestsCollapsed] = useState(true)

  // Whether the panel may change this host's network. Null until known, and
  // from an older node that does not say — which could.
  const [caps, setCaps] = useState<Capabilities | null>(null)
  const writable = caps?.writable !== false

  // Fetch all data
  const fetchData = useCallback(async () => {
    try {
      const [status, capabilities, applied] = await Promise.all([
        api.getNetworkStatus(),
        api.getNetworkCapabilities().catch(() => null),
        api.getNetworkApplyStatus().catch(() => null),
      ])
      // An apply that waits to be kept is picked up again: after a change of
      // the server's address its answer never arrives, and the page opened at
      // the new one is where it can be kept.
      if (applied?.rollback_pending && applied.deadline) setConfirmDeadline(applied.deadline)
      else if (applied?.rollback_pending === false) setConfirmDeadline(null)
      if (applied?.unapplied !== undefined) setHasChanges(applied.unapplied)
      setCaps(capabilities)
      setInterfaces(status.interfaces || [])
      setRoutes(status.routes || [])
      setDnsConfig(status.dns || { servers: [] })
      setLoadError(null)
    } catch (err: unknown) {
      setLoadError(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useVisibleInterval(() => void fetchData(), 60_000)

  // Open config dialog for an interface
  const openConfigDialog = (iface: NetworkInterfaceInfo) => {
    setConfigTarget(iface)
    const provisional = initialConfig(iface)
    setConfigMode(provisional.mode)
    setConfigAddresses(provisional.addresses.join('\n'))
    setConfigGateway4('')
    setConfigGateway6('')
    // Blank until the interface's own saved servers arrive. The host's whole
    // resolver list used to go here — every link's, a VPN's included — and a
    // static save wrote all of them onto this card.
    setConfigDns('')
    setConfigMtu(iface.mtu > 0 ? String(iface.mtu) : '')

    // Fill the gateway in from what is actually saved. The dialog opened blank
    // and sent that blank on save, so changing an MTU deleted the host's
    // default route — on a remote machine, that is the last request it ever
    // serves. The list endpoint does not carry the gateway, so ask for the
    // interface's own config.
    setGatewayKnown(false)
    api
      .getInterfaceDetail(iface.name)
      .then((detail) => {
        if (!detail?.config) return
        const saved = initialConfig(iface, detail.config)
        setConfigMode(saved.mode)
        setConfigAddresses(saved.addresses.join('\n'))
        setConfigGateway4(detail.config.gateway4 ?? '')
        setConfigGateway6(detail.config.gateway6 ?? '')
        setConfigDns((detail.config.dns ?? []).join(', '))
        setGatewayKnown(true)
      })
      .catch(() => {
        // Stays unknown, and an unknown gateway is not sent at all.
      })
  }

  // Save interface configuration
  const handleSaveConfig = async () => {
    if (!configTarget) return
    setConfigSaving(true)
    try {
      const config: InterfaceConfig = {
        dhcp4: configMode === 'dhcp',
        addresses: configMode === 'static' ? configAddresses.split('\n').map((a) => a.trim()).filter(Boolean) : [],
        // Omitted when we never learned the saved value and the operator has
        // not typed one: the server leaves a missing gateway alone, and a
        // blank box the dialog could not fill is not a request to delete the
        // default route. On hosts whose netplan the panel cannot read — a
        // NetworkManager-rendered file, for instance — that blank box is the
        // normal case.
        gateway4: gatewayField(configMode, configGateway4, gatewayKnown),
        gateway6: gatewayField(configMode, configGateway6, gatewayKnown),
        dns: configMode === 'static' ? configDns.split(',').map((d) => d.trim()).filter(Boolean) : [],
        mtu: configMtu ? parseInt(configMtu, 10) : undefined,
      }
      await api.configureInterface(configTarget.name, config)
      toast.success(t('network.saveSuccess'))
      setConfigTarget(null)
      setHasChanges(true)
      await fetchData()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('network.saveFailed')
      toast.error(message)
    } finally {
      setConfigSaving(false)
    }
  }

  // The servers saved for the card the default route leaves by, where they are
  // written. The list on the page is the host's, a VPN's own among them, and
  // saving it put all of them on that card.
  const defaultIface = interfaces.find((i) => i.is_default)
  const editDns = () => {
    setDnsInput('')
    setDnsEditing(true)
    if (defaultIface) api.getInterfaceDetail(defaultIface.name).then((d) => setDnsInput((d?.config?.dns ?? []).join(', ')), () => {})
  }

  // Save DNS config
  const handleSaveDns = async () => {
    setDnsSaving(true)
    try {
      const servers = dnsInput.split(',').map((d) => d.trim()).filter(Boolean)
      await api.configureDNS({ servers })
      toast.success(t('network.dnsSaved'))
      setDnsEditing(false)
      setHasChanges(true)
      await fetchData()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('network.dnsSaveFailed')
      toast.error(message)
    } finally {
      setDnsSaving(false)
    }
  }

  // Delete bond
  const handleDeleteBond = async (bond: NetworkInterfaceInfo) => {
    if (!(await confirm({
      title: t('network.deleteBondTitle'),
      description: t('network.deleteBondConfirm', { name: bond.name }),
      confirmLabel: t('network.deleteBondTitle'),
      danger: true,
    }))) return
    try {
      await api.deleteBond(bond.name)
      toast.success(t('network.bondDeleted', { name: bond.name }))
      setHasChanges(true)
      await fetchData()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('network.bondDeleteFailed')
      toast.error(message)
    }
  }

  // Apply network config
  //
  // The server arms a sixty-second rollback and waits to be told the panel is
  // still reachable. If this page can show the countdown and send the
  // confirmation, the network survived the change; if it cannot, nothing
  // arrives and the previous configuration comes back on its own. That is the
  // whole mechanism — the silence is the signal.
  const handleApplyConfig = async () => {
    setApplying(true)
    try {
      const res = await api.applyNetworkConfig()
      setApplyDialogOpen(false)
      setHasChanges(false)
      setApplyError(res?.apply_error)
      if (res?.rollback_pending && res.deadline) {
        setConfirmDeadline(res.deadline)
      } else {
        toast.success(t('network.applySuccess'))
      }
      await fetchData()
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('network.applyFailed')
      toast.error(message)
    } finally {
      setApplying(false)
    }
  }

  // The window closed without a confirmation. The server has already put the
  // previous configuration back, so the page just has to stop counting and
  // show what is actually in effect now.
  const handleApplyExpired = useCallback(() => {
    setConfirmDeadline(null)
    toast.error(t('network.applyRolledBack'))
    void fetchData()
  }, [t, fetchData])

  const handleConfirmApply = async () => {
    try {
      await api.confirmNetworkConfig()
      setConfirmDeadline(null)
      toast.success(t('network.applyConfirmed'))
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : t('network.applyFailed')
      toast.error(message)
    }
  }

  // Classify interfaces
  const classified = classifyInterfaces(interfaces)
  const bondInterfaces = interfaces.filter((i) => i.bond_info)
  // A cable, and nothing on it: what a bond can be made of.
  const availableSlaves = classified.physical.filter((i) => !i.master && !i.is_default && i.type !== 'wireless' && !i.name.startsWith('wl'))
  const inner = new Set([...classified.docker, ...classified.guests].map((i) => i.name))
  const ownRoutes = routes.filter((r) => !inner.has(r.interface))
  const gateway = routes.find((r) => r.destination === 'default' && r.gateway)?.gateway

  // Protocol label
  const protocolLabel = (proto: string) => {
    switch (proto) {
      case 'kernel': return 'Kernel'
      case 'boot': return 'Boot'
      case 'static': return 'Static'
      case 'dhcp': return 'DHCP'
      case 'redirect': return 'Redirect'
      default: return proto || '-'
    }
  }

  // Cards and bonds are what the server writes; a port is configured through
  // its bridge or bond, never by itself.
  const configurable = new Set([...classified.physical, ...classified.bonds].filter((i) => !i.master).map((i) => i.name))
  const renderCards = (list: NetworkInterfaceInfo[]) =>
    list.map((iface) => (
      <InterfaceCard key={iface.name} iface={iface} gateway={iface.is_default ? gateway : undefined} onConfigure={writable && configurable.has(iface.name) ? openConfigDialog : undefined} />
    ))

  const renderGroup = (title: string, icon: ReactNode, list: NetworkInterfaceInfo[]) =>
    list.length > 0 && (
      <div>
        <h2 className="text-heading font-semibold mb-3 flex items-center gap-2">
          {icon}
          {title}
        </h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
          {renderCards(list)}
        </div>
      </div>
    )

  const renderCollapsible = (
    id: string,
    title: string,
    icon: ReactNode,
    list: NetworkInterfaceInfo[],
    collapsed: boolean,
    toggle: () => void,
  ) =>
    list.length > 0 && (
      <div>
        <button
          className="flex min-h-11 items-center gap-2 mb-1 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
          onClick={toggle}
          aria-expanded={!collapsed}
          aria-controls={id}
        >
          {icon}
          <h2 className="text-heading font-semibold">{title} {list.length}</h2>
          {collapsed ? <ChevronRight className="size-4 text-muted-foreground" /> : <ChevronDown className="size-4 text-muted-foreground" />}
        </button>
        {!collapsed && (
          <div id={id} className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
            {renderCards(list)}
          </div>
        )}
      </div>
    )

  const pveUrl = caps?.platform === 'pve' ? proxmoxUiUrl() : null

  // Nothing was ever read: the DNS, route and bond sections would each say
  // "none" about a host the page knows nothing about.
  if (loadError && interfaces.length === 0 && !loading) {
    return <ListLoadState loading={false} error={loadError} errorTitle={t('network.fetchFailed')} onRetry={fetchData} />
  }

  return (
    <div className="space-y-6">
      {/* The network is someone else's to change here: Proxmox's, or a
          manager the panel does not write. */}
      {!writable && caps && (
        <div role="note" className="flex items-start gap-2 rounded-xl border border-border bg-secondary/50 p-3 text-body">
          <Info className="h-4 w-4 mt-0.5 shrink-0 text-primary" />
          <div className="min-w-0 space-y-2">
            <p>
              {caps.platform === 'pve'
                ? t('network.readOnly')
                : caps.stack === 'unknown'
                  ? t('network.readOnlyUnknown')
                  : t('network.readOnlyStack', { stack: caps.stack })}
            </p>
            {pveUrl && (
              <a href={pveUrl} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-primary hover:underline">
                <ExternalLink className="h-3.5 w-3.5" />
                {t('network.openProxmoxUi')}
              </a>
            )}
          </div>
        </div>
      )}

      {/* A refresh that failed over a list already shown. */}
      {loadError && (
        <ListLoadState loading={false} error={loadError} errorTitle={t('network.fetchFailed')} onRetry={fetchData} />
      )}

      {/* Loading state */}
      {loading && interfaces.length === 0 && (
        <LoadingBlock shape="rows" count={4} />
      )}

      {/* Empty state */}
      {!loading && !loadError && interfaces.length === 0 && (
        <EmptyState>{t('network.noInterfaces')}</EmptyState>
      )}

      {interfaces.length > 0 && (
        <>
          {/* Physical / Main Interfaces */}
          {renderGroup(t('network.interfaces'), <Cable className="h-4 w-4" />, classified.physical)}
          {renderGroup(t('network.groups.bridges'), <Waypoints className="h-4 w-4" />, classified.bridges)}
          {renderGroup(t('network.groups.bonds'), <Link2 className="h-4 w-4" />, classified.bonds)}
          {renderGroup(t('network.groups.vlans'), <Layers className="h-4 w-4" />, classified.vlans)}

          {/* Virtual (non-Docker) */}
          {renderGroup(t('network.virtual'), <NetworkIcon className="h-4 w-4" />, classified.virtual)}

          {/* Proxmox guests' taps, firewall bridges and veths — collapsible */}
          {renderCollapsible('guest-interfaces', t('network.groups.guests'), <Monitor className="h-4 w-4 text-primary" />,
            classified.guests, guestsCollapsed, () => setGuestsCollapsed(!guestsCollapsed))}

          {/* Docker Interfaces — collapsible */}
          {renderCollapsible('docker-interfaces', 'Docker', <Container className="h-4 w-4 text-primary" />,
            classified.docker, dockerCollapsed, () => setDockerCollapsed(!dockerCollapsed))}
        </>
      )}

      {/* DNS Section */}
      <div>
        <h2 className="text-heading font-semibold mb-3 flex items-center gap-2">
          <Globe className="h-4 w-4" />
          {t('network.dnsServers')}
        </h2>
        <div className="bg-card rounded-2xl p-5">
          {!dnsEditing ? (
            <div className="flex items-center justify-between">
              <div className="flex-1">
                {dnsConfig.servers.length > 0 ? (
                  <div className="flex flex-wrap gap-2">
                    {dnsConfig.servers.map((server, idx) => (
                      <span
                        key={idx}
                        className="inline-flex items-center px-3 py-1 rounded-full text-body font-mono bg-secondary"
                      >
                        {server}
                      </span>
                    ))}
                  </div>
                ) : (
                  <p className="text-body text-muted-foreground">{t('network.noDns')}</p>
                )}
              </div>
              {writable && (
                <Button
                  variant="outline"
                  size="sm"
                 
                  onClick={editDns}
                >
                  <Settings2 className="h-3.5 w-3.5" />
                  {t('common.edit')}
                </Button>
              )}
            </div>
          ) : (
            <div className="space-y-3">
              <div className="space-y-2">
                <Label htmlFor="dns-servers" className="text-body">{t('network.dnsServersLabel')}</Label>
                <Input
                  id="dns-servers"
                  value={dnsInput}
                  onChange={(e) => setDnsInput(e.target.value)}
                  placeholder="8.8.8.8, 8.8.4.4, 1.1.1.1"
                  className="font-mono"
                />
                <p className="text-caption text-muted-foreground">{defaultIface ? t('network.dnsHintFor', { name: defaultIface.name }) : t('network.dnsHint')}</p>
              </div>
              <div className="flex items-center gap-2 justify-end">
                <Button variant="outline" size="sm" onClick={() => setDnsEditing(false)}>
                  {t('common.cancel')}
                </Button>
                <Button loading={dnsSaving} size="sm" onClick={handleSaveDns} disabled={dnsSaving}>
                  {t('common.save')}
                </Button>
              </div>
            </div>
          )}
        </div>
      </div>

      {ownRoutes.length > 0 && (
        <div>
          <button type="button" aria-expanded={routesOpen} onClick={() => setRoutesOpen(!routesOpen)} className="mb-1 flex min-h-11 items-center gap-2 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
            <Router className="h-4 w-4" aria-hidden="true" />
            <h2 className="text-heading font-semibold">{t('network.routesCount', { count: ownRoutes.length })}</h2>
            {routesOpen ? <ChevronDown className="size-4 text-muted-foreground" /> : <ChevronRight className="size-4 text-muted-foreground" />}
          </button>
          {routesOpen && (
            <RowList label={t('network.routes')}>
              {ownRoutes.map((route, idx) => (
                <Row key={idx} title={<span className="font-mono">{route.destination}</span>} value={route.interface}
                  meta={[route.gateway && t('network.viaGateway', { gateway: route.gateway }), protocolLabel(route.protocol), route.metric > 0 && `${t('network.metric')} ${route.metric}`].filter(Boolean).join(' · ')} />
              ))}
            </RowList>
          )}
        </div>
      )}

      {/* Bonding, where there is one or two cards are free to make one of. */}
      {(bondInterfaces.length > 0 || (writable && availableSlaves.length >= 2)) && (
        <div>
          <div className="mb-3 flex items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 text-heading font-semibold"><Link2 className="h-4 w-4" aria-hidden="true" />{t('network.bonding')}</h2>
            {writable && availableSlaves.length >= 2 && <Button size="sm" variant="outline" onClick={() => setBondCreateOpen(true)}><Plus />{t('network.createBond')}</Button>}
          </div>
          {bondInterfaces.length > 0 && (
            <RowList label={t('network.bonding')}>
              {bondInterfaces.map((bond) => (
                <Row key={bond.name} title={bond.name} value={bond.state === 'up' ? t('network.up') : t('network.down')}
                  meta={[bond.bond_info?.mode, bond.bond_info?.slaves.join(', ')].filter(Boolean).join(' · ')}
                  actions={writable && <Button variant="ghost" size="icon-sm" className="text-destructive" onClick={() => void handleDeleteBond(bond)} aria-label={t('common.delete')} title={t('common.delete')}><Trash2 /></Button>} />
              ))}
            </RowList>
          )}
        </div>
      )}

      {/* Floating Apply button, and after an apply the bar that keeps it, in
          the same place: where the operator just was, not at the top of a
          page they may have scrolled away from. On a phone it stands on the
          bottom tab bar, which is drawn over anything of the same z-index
          before it, where the toaster is. The bar is the only thing on
          the page that matters while it shows, and it goes away on its own
          either way. */}
      {(confirmDeadline || hasChanges) && (
        <div className="fixed bottom-[calc(var(--foot)+0.75rem)] md:bottom-6 left-1/2 -translate-x-1/2 z-50 w-max max-w-[calc(100vw_-_2.5rem)] md:max-w-xl">
          {confirmDeadline ? (
            <ApplyConfirmBar
              deadline={confirmDeadline}
              error={applyError}
              onConfirm={handleConfirmApply}
              onExpired={handleApplyExpired}
              actionRef={keepRef}
            />
          ) : (
            <Button
              size="lg"
              className="rounded-2xl px-6 shadow-lg"
              onClick={() => setApplyDialogOpen(true)}
            >
              <Shield className="h-4 w-4" />
              {t('network.applyConfig')}
            </Button>
          )}
        </div>
      )}

      {/* Interface Config Dialog */}
      <Dialog open={!!configTarget} onOpenChange={(open) => !open && setConfigTarget(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 min-w-0">
              <Settings2 className="h-5 w-5 shrink-0" />
              <span className="truncate min-w-0">{t('network.configureInterface')} — {configTarget?.name}</span>
            </DialogTitle>
            <DialogDescription>
              {t('network.configureDesc', { name: configTarget?.name })}
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-4">
            {/* DHCP / Static toggle */}
            <div className="space-y-2">
              <Label className="text-body font-medium">{t('network.addressMode')}</Label>
              <div className="flex gap-2" role="radiogroup" aria-label={t('network.addressMode')}>
                <button
                  role="radio"
                  aria-checked={configMode === 'dhcp'}
                  className={`flex-1 py-2 rounded-xl text-body font-medium transition outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${
                    configMode === 'dhcp'
                      ? 'bg-primary text-primary-foreground'
                      : 'bg-secondary text-muted-foreground hover:text-foreground'
                  }`}
                  onClick={() => setConfigMode('dhcp')}
                >
                  DHCP
                </button>
                <button
                  role="radio"
                  aria-checked={configMode === 'static'}
                  className={`flex-1 py-2 rounded-xl text-body font-medium transition outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${
                    configMode === 'static'
                      ? 'bg-primary text-primary-foreground'
                      : 'bg-secondary text-muted-foreground hover:text-foreground'
                  }`}
                  onClick={() => setConfigMode('static')}
                >
                  Static
                </button>
              </div>
            </div>

            {/* Static config fields */}
            {configMode === 'static' && (
              <>
                <div className="space-y-2">
                  <Label htmlFor="cfg-addresses" className="text-body">{t('network.ipAddresses')}</Label>
                  <textarea
                    id="cfg-addresses"
                    value={configAddresses}
                    onChange={(e) => setConfigAddresses(e.target.value)}
                    placeholder="192.168.1.100/24&#10;10.0.0.1/8"
                    className="flex w-full rounded-lg border border-input bg-card dark:bg-input/30 px-3 py-2 text-base md:text-body font-mono transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring min-h-[72px] resize-none"
                    rows={3}
                  />
                  <p className="text-caption text-muted-foreground">{t('network.ipAddressesHint')}</p>
                </div>

                <div className="grid grid-cols-2 gap-3">
                  <div className="space-y-2">
                    <Label htmlFor="cfg-gw4" className="text-body">{t('network.gateway4')}</Label>
                    <Input
                      id="cfg-gw4"
                      value={configGateway4}
                      onChange={(e) => setConfigGateway4(e.target.value)}
                      placeholder="192.168.1.1"
                      className="font-mono"
                    />
                  </div>
                  <div className="space-y-2">
                    <Label htmlFor="cfg-gw6" className="text-body">{t('network.gateway6')}</Label>
                    <Input
                      id="cfg-gw6"
                      value={configGateway6}
                      onChange={(e) => setConfigGateway6(e.target.value)}
                      placeholder="fe80::1"
                      className="font-mono"
                    />
                  </div>
                </div>

                <div className="space-y-2">
                  <Label htmlFor="cfg-dns" className="text-body">{t('network.dnsServersLabel')}</Label>
                  <Input
                    id="cfg-dns"
                    value={configDns}
                    onChange={(e) => setConfigDns(e.target.value)}
                    placeholder="8.8.8.8, 1.1.1.1"
                    className="font-mono"
                  />
                </div>
              </>
            )}

            {/* MTU */}
            <div className="space-y-2">
              <Label htmlFor="cfg-mtu" className="text-body">MTU</Label>
              <Input
                id="cfg-mtu"
                value={configMtu}
                onChange={(e) => setConfigMtu(e.target.value)}
                placeholder="1500"
                type="number"
                className="font-mono"
              />
              <p className="text-caption text-muted-foreground">{t('network.mtuHint')}</p>
            </div>
          </div>

          <DialogFooter>
            <Button variant="outline" onClick={() => setConfigTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button loading={configSaving} onClick={handleSaveConfig} disabled={configSaving}>
              {t('common.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Bond Create Dialog */}
      <BondCreateDialog
        open={bondCreateOpen}
        onOpenChange={setBondCreateOpen}
        availableSlaves={availableSlaves}
        onCreated={() => {
          setHasChanges(true)
          fetchData()
        }}
      />

      {/* Apply Config Warning Dialog */}
      <Dialog open={applyDialogOpen} onOpenChange={setApplyDialogOpen}>
        {/* The button that opened this is gone once the change is applied, and
            focus would fall to the page. It goes to the bar's "Keep it"
            instead: the one control that stops the rollback. */}
        <DialogContent
          onCloseAutoFocus={(e) => {
            if (!keepRef.current) return
            e.preventDefault()
            keepRef.current.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <AlertTriangle className="h-5 w-5 text-warning" />
              {t('network.applyWarning')}
            </DialogTitle>
            <DialogDescription>
              {t('network.applyWarningDesc')} {t('network.applyNewAddress')}
            </DialogDescription>
          </DialogHeader>
          <div className="bg-warning/10 rounded-xl p-3">
            <p className="text-body text-warning font-medium flex items-center gap-2">
              <AlertTriangle className="h-4 w-4 shrink-0" />
              {t('network.applyConfigCaution')}
            </p>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setApplyDialogOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button loading={applying} onClick={handleApplyConfig} disabled={applying}>
              {t('network.applyConfig')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
