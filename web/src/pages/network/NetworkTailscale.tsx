import { useState, useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Globe,
  Download,
  Loader2,
  Power,
  PowerOff,
  LogOut,
  ExternalLink,
  Shield,
  Route,
} from 'lucide-react'
import { type LucideIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useCopyFeedback } from '@/hooks/useCopyFeedback'
import { useConfirm } from '@/components/ConfirmDialog'
import { OutputDialog, streamErrorMessage, StreamReportedError, useSSEOutput } from '@/components/OutputDialog'
import type { TailscaleStatus, TailscalePeer } from '@/types/api'
import { panelHost, reachedOver } from './reachedOver'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { LoadingBlock } from '@/components/LoadingBlock'
import { CopyIcon } from '@/components/CopyIcon'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { Row, RowList } from '@/components/RowList'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { cn } from '@/lib/utils'

// Literal class variants so Tailwind's scanner sees them.
const TOGGLE_ACCENTS = {
  success: {
    on: 'bg-success/10 ring-1 ring-success/20',
    box: 'bg-success/20',
    icon: 'text-success',
    track: 'bg-success',
  },
  primary: {
    on: 'bg-primary/10 ring-1 ring-primary/20',
    box: 'bg-primary/20',
    icon: 'text-primary',
    track: 'bg-primary',
  },
} as const

/** Hand-rolled switch row (accept-routes / advertise-exit-node) with proper
 * switch semantics for screen readers. */
function ToggleSettingRow({
  icon: Icon,
  title,
  description,
  checked,
  busy,
  accent,
  onToggle,
}: {
  icon: LucideIcon
  title: string
  description: string
  checked: boolean
  busy: boolean
  accent: keyof typeof TOGGLE_ACCENTS
  onToggle: () => void
}) {
  const a = TOGGLE_ACCENTS[accent]
  return (
    <button
      role="switch"
      aria-checked={checked}
      className={`w-full flex items-center justify-between rounded-xl p-3 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0 ${
        checked ? a.on : 'bg-secondary/50 hover:bg-secondary/80'
      }`}
      onClick={onToggle}
      disabled={busy}
    >
      <div className="flex items-center gap-3 text-left">
        <div className={`flex items-center justify-center w-8 h-8 rounded-lg ${
          checked ? a.box : 'bg-secondary'
        }`}>
          <Icon className={`h-4 w-4 ${checked ? a.icon : 'text-muted-foreground'}`} />
        </div>
        <div>
          <div className="text-body font-medium">{title}</div>
          <p className="text-caption text-muted-foreground">{description}</p>
        </div>
      </div>
      <div className="ml-3 shrink-0">
        {busy ? (
          <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        ) : (
          <div className={`w-10 h-6 rounded-full transition-colors relative ${
            checked ? a.track : 'bg-secondary'
          }`}>
            <div className={`absolute top-1 w-4 h-4 rounded-full bg-white shadow transition-transform ${
              checked ? 'translate-x-5' : 'translate-x-1'
            }`} />
          </div>
        )}
      </div>
    </button>
  )
}

export default function NetworkTailscale() {
  const { t } = useTranslation()
  const confirm = useConfirm()

  const [status, setStatus] = useState<TailscaleStatus | null>(null)
  const [peers, setPeers] = useState<TailscalePeer[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [installing, setInstalling] = useState(false)

  // Install output dialog (shared streaming-output machinery, same as Packages)
  const output = useSSEOutput()

  // Connect state
  const [authKey, setAuthKey] = useState('')
  const [connecting, setConnecting] = useState(false)
  const [authURL, setAuthURL] = useState('')

  // Disconnect / logout
  const [disconnecting, setDisconnecting] = useState(false)
  const [loggingOut, setLoggingOut] = useState(false)

  // Exit node / settings
  const [settingExitNode, setSettingExitNode] = useState<string | null>(null) // IP being set, or null
  const [togglingAcceptRoutes, setTogglingAcceptRoutes] = useState(false)
  const [togglingAdvertise, setTogglingAdvertise] = useState(false)

  // Copy flash
  const { copy, copiedKey: copiedField } = useCopyFeedback()

  const fetchData = useCallback(async () => {
    try {
      const statusData = await api.getTailscaleStatus()
      setStatus(statusData)

      if (statusData.auth_url) {
        setAuthURL(statusData.auth_url)
      }

      if (statusData.installed && statusData.backend_state === 'Running') {
        const peerData = await api.getTailscalePeers()
        setPeers(peerData || [])
      }
      setLoadError(null)
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useVisibleInterval(() => void fetchData(), 60_000)

  const handleInstall = async () => {
    setInstalling(true)
    output.openOutput(t('network.tailscale.installingTitle'))

    try {
      // runStream goes through api.postTextStream, which applies the cluster
      // ?node= scope (the proxy's streaming relay allowlist covers this path),
      // so installing while browsing a remote node runs on that node instead of
      // silently on the local one. The endpoint's `data: `/`[DONE]` framing is
      // what runStream parses, and [DONE] finishes the dialog by default.
      await output.runStream('/network/tailscale/install')

      toast.success(t('network.tailscale.installSuccess'))
      output.finishOutput()
      // The refresh happens when the dialog is dismissed, not here: reloading
      // now flips status.installed, which swaps this component to its
      // installed branch and unmounts the dialog before the operator can read
      // the tail of the install log.
    } catch (err: unknown) {
      const msg = streamErrorMessage(err, t('network.tailscale.installFailed'))
      if (!(err instanceof StreamReportedError)) output.appendOutput('\nERROR: ' + msg)
      output.finishOutput()
      toast.error(msg)
    } finally {
      setInstalling(false)
    }
  }

  const handleConnect = async () => {
    setConnecting(true)
    setAuthURL('')
    try {
      const result = await api.tailscaleUp(authKey || undefined)
      if (result && 'needs_auth' in result && result.needs_auth) {
        const url = 'auth_url' in result ? result.auth_url : ''
        if (url) {
          setAuthURL(url)
          // Automatically open auth URL in new tab
          window.open(url, '_blank', 'noopener,noreferrer')
          toast.info(t('network.tailscale.authRequired'))
        } else {
          // No URL yet, refetch status to get it
          toast.info(t('network.tailscale.authRequired'))
          await fetchData()
        }
      } else {
        toast.success(t('network.tailscale.connected'))
        setAuthKey('')
        await fetchData()
      }
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.connectFailed')
      toast.error(msg)
    } finally {
      setConnecting(false)
    }
  }

  // Both cut a panel reached over Tailscale off at once, and Tailscale is often
  // the only way in to a home server: the warning leads when it is this page.
  const cutWarning = () => {
    const self = status?.self
    const here = !!self && reachedOver(
      panelHost(api.serverUrl, api.currentNode),
      [self.tailscale_ip, self.tailscale_ipv6],
      status?.magic_dns_suffix,
    )
    return here ? t('network.tailscale.cutWarningHere') : t('network.tailscale.cutWarning')
  }

  const handleDisconnect = async () => {
    if (!(await confirm({
      title: t('network.tailscale.disconnectTitle'),
      description: `${t('network.tailscale.disconnectConfirm')} ${cutWarning()}`,
      confirmLabel: t('network.tailscale.disconnect'),
      danger: true,
    }))) return
    setDisconnecting(true)
    try {
      await api.tailscaleDown()
      toast.success(t('network.tailscale.disconnected'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.disconnectFailed')
      toast.error(msg)
    } finally {
      setDisconnecting(false)
    }
  }

  const handleLogout = async () => {
    if (!(await confirm({
      title: t('network.tailscale.logoutTitle'),
      description: `${t('network.tailscale.logoutConfirm')} ${cutWarning()}`,
      confirmLabel: t('network.tailscale.logout'),
      danger: true,
    }))) return
    setLoggingOut(true)
    try {
      await api.tailscaleLogout()
      toast.success(t('network.tailscale.loggedOut'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.logoutFailed')
      toast.error(msg)
    } finally {
      setLoggingOut(false)
    }
  }

  const handleSetExitNode = async (ip: string) => {
    setSettingExitNode(ip || 'clear')
    try {
      // When using another node as exit node, must disable advertising as exit node
      const options: { exit_node: string; advertise_exit_node?: boolean } = { exit_node: ip }
      if (ip && status?.advertise_exit_node) {
        options.advertise_exit_node = false
      }
      await api.setTailscalePreferences(options)
      toast.success(ip ? t('network.tailscale.exitNodeSet') : t('network.tailscale.exitNodeCleared'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.exitNodeFailed')
      toast.error(msg)
    } finally {
      setSettingExitNode(null)
    }
  }

  const handleToggleAcceptRoutes = async (enabled: boolean) => {
    setTogglingAcceptRoutes(true)
    try {
      try {
        await api.setTailscalePreferences({ accept_routes: enabled })
      } catch (err: unknown) {
        // A peer routes a network this host is on: accepting it sends this
        // host's replies there into the tunnel. The server's message, worded
        // here with the peer and the prefix, is the question.
        const e = err as Error & { code?: string }
        if (e?.code !== 'TAILSCALE_ROUTE_OVERLAP') throw err
        if (!(await confirm({
          title: t('network.tailscale.routeOverlapTitle'),
          description: e.message,
          confirmLabel: t('network.tailscale.acceptAnyway'),
          danger: true,
        }))) return
        await api.setTailscalePreferences({ accept_routes: enabled }, true)
      }
      toast.success(enabled
        ? t('network.tailscale.acceptRoutesEnabled')
        : t('network.tailscale.acceptRoutesDisabled'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.settingsFailed')
      toast.error(msg)
    } finally {
      setTogglingAcceptRoutes(false)
    }
  }

  const handleToggleAdvertiseExitNode = async (enabled: boolean) => {
    setTogglingAdvertise(true)
    try {
      // When advertising as exit node, must clear any active exit node usage
      const options: { advertise_exit_node: boolean; exit_node?: string } = { advertise_exit_node: enabled }
      if (enabled && status?.current_exit_node) {
        options.exit_node = ''
      }
      await api.setTailscalePreferences(options)
      toast.success(enabled
        ? t('network.tailscale.advertiseExitNodeEnabled')
        : t('network.tailscale.advertiseExitNodeDisabled'))
      await fetchData()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('network.tailscale.settingsFailed')
      toast.error(msg)
    } finally {
      setTogglingAdvertise(false)
    }
  }

  const copyToClipboard = async (text: string, field: string) => {
    if (!(await copy(text, field))) {
      toast.error(t('network.copyFailed'))
    }
  }

  // Loading
  if (loading && !status) {
    return (
      <LoadingBlock shape="form" />
    )
  }

  if (loadError) return <ListLoadState loading={false} error={loadError} errorTitle={t('network.tailscale.fetchFailed')} onRetry={() => void fetchData()} />

  // Not installed
  if (status && !status.installed) {
    return (
      <>
        <div className="bg-card rounded-2xl p-8 text-center max-w-lg mx-auto">
          <Globe className="h-12 w-12 text-muted-foreground mx-auto mb-4" />
          <h2 className="text-heading font-semibold mb-2">{t('network.tailscale.notInstalled')}</h2>
          <p className="text-body text-muted-foreground mb-6">{t('network.tailscale.notInstalledDesc')}</p>
          {/* `loading` matters here as much as `installing`: after a successful
              install the refresh runs when the output dialog is dismissed, and
              until it lands this branch still renders "not installed". Leaving
              the button live in that window invites a second install whose
              dialog would be unmounted mid-stream by the arriving status. */}
          <Button onClick={handleInstall} disabled={installing || loading}>
            {installing || loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
            {installing ? t('network.tailscale.installing') : t('network.tailscale.install')}
          </Button>
        </div>

        {/* Install output dialog */}
        <OutputDialog
          state={output.state}
          onClose={() => {
            output.closeOutput()
            void fetchData()
          }}
        />
      </>
    )
  }

  // Needs login / stopped
  const isConnected = status?.backend_state === 'Running'

  if (!isConnected) {
    return (
      <div className="space-y-6">
        <div className="bg-card rounded-2xl p-6 max-w-lg mx-auto">
          <div className="text-center mb-6">
            <Globe className="h-10 w-10 text-primary mx-auto mb-3" />
            <h2 className="text-heading font-semibold mb-1">{t('network.tailscale.notConnected')}</h2>
            <p className="text-body text-muted-foreground">
              {status?.backend_state === 'NeedsLogin'
                ? t('network.tailscale.needsLogin')
                : t('network.tailscale.notConnectedDesc')}
            </p>
          </div>

          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="ts-auth-key" className="text-body">{t('network.tailscale.authKey')}</Label>
              <Input
                id="ts-auth-key"
                value={authKey}
                onChange={(e) => setAuthKey(e.target.value)}
                placeholder={t('network.tailscale.authKeyPlaceholder')}
                className="font-mono text-base md:text-body"
                type="password"
              />
              <p className="text-caption text-muted-foreground">{t('network.tailscale.authKeyHint')}</p>
            </div>

            <Button className="w-full" onClick={handleConnect} disabled={connecting}>
              {connecting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Power className="h-4 w-4" />}
              {connecting ? t('network.tailscale.connecting') : t('network.tailscale.connect')}
            </Button>

            {authURL && (
              <div className="bg-primary/10 rounded-xl p-3">
                <p className="text-body text-primary font-medium mb-2">{t('network.tailscale.authRequired')}</p>
                <a
                  href={authURL}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-body text-primary hover:underline font-mono break-all rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                >
                  {authURL}
                  <ExternalLink className="h-3 w-3 shrink-0" />
                </a>
              </div>
            )}
          </div>
        </div>
      </div>
    )
  }

  // Connected — full UI
  return (
    <div className="space-y-6">
      {/* Self Info + Network Settings */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {/* Self Info Card */}
        {status?.self && (
          <div className="bg-card rounded-2xl p-5">
            <h2 className="text-caption text-muted-foreground uppercase tracking-wider mb-3">
              {t('network.tailscale.thisDevice')}
            </h2>
            <div className="space-y-2 text-body">
              <div className="flex items-center justify-between gap-2 min-w-0">
                <span className="text-muted-foreground shrink-0">{t('network.tailscale.hostname')}</span>
                <span className="font-semibold truncate min-w-0 text-right" title={status.self.hostname}>{status.self.hostname}</span>
              </div>
              <div className="flex items-center justify-between gap-2 min-w-0">
                <span className="text-muted-foreground shrink-0">{t('network.tailscale.tailscaleIP')}</span>
                <button
                  className="font-mono flex items-center gap-1 hover:text-primary min-w-0 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                  onClick={() => copyToClipboard(status.self!.tailscale_ip, 'ip4')}
                >
                  {/* Named by the address it shows, then the action: "Copy"
                      alone left a voice command nothing to say, and a screen
                      reader nothing to tell one from another. */}
                  <span className="truncate min-w-0">{status.self.tailscale_ip}</span>
                  <span className="sr-only">{t('common.copy')}</span>
                  <CopyIcon copied={copiedField === 'ip4'} className="h-3 w-3" />
                </button>
              </div>
              {status.self.tailscale_ipv6 && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground shrink-0">IPv6</span>
                  <button
                    className="font-mono text-caption flex items-center gap-1 hover:text-primary truncate min-w-0 max-w-[200px] rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                    onClick={() => copyToClipboard(status.self!.tailscale_ipv6, 'ip6')}
                    title={status.self.tailscale_ipv6}
                  >
                    {status.self.tailscale_ipv6}
                    <span className="sr-only">{t('common.copy')}</span>
                    <CopyIcon copied={copiedField === 'ip6'} className="h-3 w-3" />
                  </button>
                </div>
              )}
              <div className="flex items-center justify-between">
                <span className="text-muted-foreground">OS</span>
                <span>{status.self.os}</span>
              </div>
              {status.tailnet_name && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground shrink-0">{t('network.tailscale.tailnet')}</span>
                  <span className="font-medium truncate min-w-0 text-right" title={status.tailnet_name}>{status.tailnet_name}</span>
                </div>
              )}
              {status.magic_dns_suffix && (
                <div className="flex items-center justify-between gap-2 min-w-0">
                  <span className="text-muted-foreground shrink-0">MagicDNS</span>
                  <span className="font-mono text-caption truncate min-w-0 text-right" title={status.magic_dns_suffix}>{status.magic_dns_suffix}</span>
                </div>
              )}
            </div>
          </div>
        )}

        {/* Network Settings Card */}
        <div className="bg-card rounded-2xl p-5">
          <h2 className="text-caption text-muted-foreground uppercase tracking-wider mb-3">
            {t('network.tailscale.networkSettings')}
          </h2>
          <div className="space-y-3">
            {/* Accept Routes */}
            <ToggleSettingRow
              icon={Route}
              title={t('network.tailscale.acceptRoutes')}
              description={t('network.tailscale.acceptRoutesDesc')}
              checked={!!status?.accept_routes}
              busy={togglingAcceptRoutes}
              accent="success"
              onToggle={() => handleToggleAcceptRoutes(!status?.accept_routes)}
            />

            {/* Advertise as Exit Node */}
            <ToggleSettingRow
              icon={Shield}
              title={t('network.tailscale.advertiseExitNode')}
              description={t('network.tailscale.advertiseExitNodeDesc')}
              checked={!!status?.advertise_exit_node}
              busy={togglingAdvertise}
              accent="primary"
              onToggle={() => handleToggleAdvertiseExitNode(!status?.advertise_exit_node)}
            />

            {/* Admin Console Hint */}
            {(status?.accept_routes || status?.advertise_exit_node) && (
              <p className="text-caption text-muted-foreground px-1 flex items-center gap-1">
                <ExternalLink className="h-3 w-3 shrink-0" />
                {status?.advertise_exit_node
                  ? t('network.tailscale.advertiseExitNodeHint')
                  : t('network.tailscale.acceptRoutesHint')}
              </p>
            )}

            {/* Exit Node Select */}
            {(() => {
              const exitNodePeers = peers.filter(p => p.exit_node_option || p.exit_node)
              if (exitNodePeers.length === 0) return null
              return (
                <div className="rounded-xl p-3 bg-secondary/30">
                  <div className="flex items-center gap-3 mb-2">
                    <div className="flex items-center justify-center w-8 h-8 rounded-lg bg-secondary">
                      <Globe className="h-4 w-4 text-muted-foreground" />
                    </div>
                    <div>
                      <div className="text-body font-medium">{t('network.tailscale.selectExitNode')}</div>
                      <p className="text-caption text-muted-foreground">{t('network.tailscale.selectExitNodeDesc')}</p>
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    {/* Radix Select rejects empty item values — 'none' stands in for "no exit node". */}
                    <Select
                      value={status?.current_exit_node || 'none'}
                      onValueChange={(v) => handleSetExitNode(v === 'none' ? '' : v)}
                      disabled={settingExitNode !== null}
                    >
                      <SelectTrigger
                        className="flex-1 min-w-0 h-9 rounded-xl text-body"
                        aria-label={t('network.tailscale.selectExitNode')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="none">{t('network.tailscale.noExitNode')}</SelectItem>
                        {exitNodePeers.map((p) => (
                          <SelectItem key={p.tailscale_ip} value={p.tailscale_ip}>
                            {p.hostname} ({p.tailscale_ip}) {p.online ? '' : `— ${t('network.tailscale.offline')}`}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {settingExitNode !== null && (
                      <Loader2 className="h-4 w-4 animate-spin text-muted-foreground shrink-0" />
                    )}
                  </div>
                </div>
              )
            })()}
          </div>
        </div>
      </div>

      {/* Peers Table */}
      <div>
        <h2 className="text-heading font-semibold mb-3">{t('network.tailscale.peers')}</h2>
        {peers.length === 0 ? <EmptyState>{t('network.tailscale.noPeers')}</EmptyState> : (
          <RowList label={t('network.tailscale.peers')}>
            {peers.map((peer) => (
              <Row
                key={peer.tailscale_ip || peer.hostname}
                lead={<span className={cn('block size-2 rounded-full', peer.online ? 'bg-success' : 'bg-muted-foreground/40')} aria-hidden="true" />}
                title={peer.hostname}
                value={<span className="text-caption text-muted-foreground">{peer.online ? t('network.tailscale.online') : t('network.tailscale.offline')}</span>}
                meta={[peer.tailscale_ip, peer.os, peer.exit_node ? 'Exit' : peer.exit_node_option && t('network.tailscale.exitNodeAvailable')].filter(Boolean).join(' · ')}
                actions={
                  <Button variant="ghost" size="icon-sm" aria-label={t('network.tailscale.copyAddress', { name: peer.hostname })} title={t('common.copy')} onClick={() => void copyToClipboard(peer.tailscale_ip, peer.tailscale_ip)}>
                    <CopyIcon copied={copiedField === peer.tailscale_ip} className="size-4" />
                  </Button>
                }
              />
            ))}
          </RowList>
        )}
      </div>

      {/* Last: the page may have been opened over this very network. */}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" loading={disconnecting} onClick={handleDisconnect}><PowerOff />{t('network.tailscale.disconnect')}</Button>
        <Button variant="outline" size="sm" className="text-destructive hover:text-destructive" loading={loggingOut} onClick={handleLogout}><LogOut />{t('network.tailscale.logout')}</Button>
      </div>
    </div>
  )
}
