import { lazy, startTransition, Suspense, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserRouter, Routes, Route, Navigate, Link, useNavigate, useLocation, useParams } from 'react-router-dom'
import { Toaster } from '@/components/ui/sonner'
import { api } from '@/lib/api'
import { HOME } from '@/lib/landing'
import { hrefWithNode } from '@/lib/serverScope'
import Layout from '@/components/Layout'
import { ErrorBoundary } from './components/ErrorBoundary'
import { ConfirmProvider } from '@/components/ConfirmDialog'
import { PromptProvider } from '@/components/PromptDialog'

// Lazy-loaded pages for code splitting
const Login = lazy(() => import('@/pages/Login'))
const Setup = lazy(() => import('@/pages/Setup'))
const Home = lazy(() => import('@/pages/Home'))
const DashboardTabs = lazy(() => import('@/pages/DashboardTabs'))
const Dashboard = lazy(() => import('@/pages/Dashboard'))
const Running = lazy(() => import('@/pages/Running'))
const Docker = lazy(() => import('@/pages/Docker'))
const DockerStacks = lazy(() => import('@/pages/docker/DockerStacks'))
const DockerContainers = lazy(() => import('@/pages/docker/DockerContainers'))
const DockerImages = lazy(() => import('@/pages/docker/DockerImages'))
const DockerVolumes = lazy(() => import('@/pages/docker/DockerVolumes'))
const DockerNetworks = lazy(() => import('@/pages/docker/DockerNetworks'))
const Files = lazy(() => import('@/pages/Files'))
const CronJobs = lazy(() => import('@/pages/CronJobs'))
const Logs = lazy(() => import('@/pages/Logs'))
const Processes = lazy(() => import('@/pages/Processes'))
const Services = lazy(() => import('@/pages/Services'))
const System = lazy(() => import('@/pages/System'))
const Network = lazy(() => import('@/pages/Network'))
const NetworkInterfaces = lazy(() => import('@/pages/network/NetworkInterfaces'))
const NetworkWireGuard = lazy(() => import('@/pages/network/NetworkWireGuard'))
const NetworkTailscale = lazy(() => import('@/pages/network/NetworkTailscale'))
const Disk = lazy(() => import('@/pages/Disk'))
const DiskOverview = lazy(() => import('@/pages/disk/DiskOverview'))
const DiskUsage = lazy(() => import('@/pages/disk/DiskUsage'))
const DiskPartitions = lazy(() => import('@/pages/disk/DiskPartitions'))
const DiskFilesystems = lazy(() => import('@/pages/disk/DiskFilesystems'))
const DiskLVM = lazy(() => import('@/pages/disk/DiskLVM'))
const DiskRAID = lazy(() => import('@/pages/disk/DiskRAID'))
const DiskSwap = lazy(() => import('@/pages/disk/DiskSwap'))
const DiskNetworkShares = lazy(() => import('@/pages/disk/DiskNetworkShares'))
const Firewall = lazy(() => import('@/pages/Firewall'))
const FirewallRules = lazy(() => import('@/pages/firewall/FirewallRules'))
const FirewallPorts = lazy(() => import('@/pages/firewall/FirewallPorts'))
const FirewallFail2ban = lazy(() => import('@/pages/firewall/FirewallFail2ban'))
const FirewallDocker = lazy(() => import('@/pages/firewall/FirewallDocker'))
const Cluster = lazy(() => import('@/pages/Cluster'))
const ClusterStart = lazy(() => import('@/pages/cluster/ClusterStart'))
const ClusterNodes = lazy(() => import('@/pages/cluster/ClusterNodes'))
const ClusterSecurity = lazy(() => import('@/pages/cluster/ClusterSecurity'))
const ClusterTasks = lazy(() => import('@/pages/cluster/ClusterTasks'))
const Agents = lazy(() => import('@/pages/Agents'))
const MapPage = lazy(() => import('@/pages/Map'))
const MapDevices = lazy(() => import('@/pages/map/MapDevices'))
const MapRack = lazy(() => import('@/pages/map/MapRack'))
const AppStore = lazy(() => import('@/pages/AppStore'))
const Packages = lazy(() => import('@/pages/Packages'))
const Tuning = lazy(() => import('@/pages/Tuning'))
const Settings = lazy(() => import('@/pages/Settings'))
const Terminal = lazy(() => import('@/pages/Terminal'))
const Connect = lazy(() => import('@/pages/Connect'))

function PageLoader() {
  const { t } = useTranslation()
  // Fills the content area and centres so a cold navigation shows a calm,
  // centered loader instead of a tiny spinner floating on an otherwise blank
  // page near the top.
  //
  // It is also what a cold load shows while the session is being restored, so
  // it is announced: a screen reader on an otherwise empty page would
  // otherwise be told nothing at all. motion-reduce keeps the spin out of the
  // way of a reader who asked the system for less motion.
  return (
    <div role="status" aria-label={t('common.loading')} className="flex items-center justify-center min-h-[60vh] w-full">
      <div className="h-6 w-6 border-2 border-primary border-t-transparent rounded-full animate-spin motion-reduce:animate-none" />
    </div>
  )
}

// An address no route claims. Without it the shell drew nothing at all — no
// sidebar, no message — so a stale bookmark or a typo was a blank page with
// no way back. Inside the layout, so the menu stays where it always is.
function NotFound() {
  const { t } = useTranslation()
  return (
    <div className="mx-auto max-w-md py-16 text-center space-y-3">
      <h1 className="text-display font-bold tracking-tight text-balance">{t('layout.notFound.title')}</h1>
      <p className="text-body text-muted-foreground">{t('layout.notFound.body')}</p>
      <Link
        to={HOME}
        className="inline-flex min-h-11 items-center rounded-xl px-4 text-body font-medium text-primary hover:underline focus-visible:outline-2 focus-visible:outline-ring"
      >
        {t('layout.notFound.action')}
      </Link>
    </div>
  )
}

// The old cluster-wide stack address: the stack screen, on the server the
// address named.
function LegacyClusterStack() {
  const { node = '', name = '' } = useParams()
  return <Navigate replace to={hrefWithNode(`/docker/stacks/${encodeURIComponent(name)}`, node)} />
}

function ProtectedRoute({ children }: { children: React.ReactNode }) {
  const location = useLocation()
  // The refresh cookie is httpOnly, so whether a returning browser still has a
  // session is a question only the server can answer. Give it the one silent
  // attempt before deciding — redirecting first is what made a browser restart
  // look like a logout (issue #54).
  //
  // ready: true = a session in hand, false = the attempt is still out (show the
  // loader), null = it came back empty, so the operator logs in.
  const [ready, setReady] = useState<boolean | null>(() => api.isAuthenticated())

  useEffect(() => {
    if (ready !== false) return
    let cancelled = false
    api.bootstrapSession().then((ok) => {
      if (!cancelled) setReady(ok || null)
    })
    return () => {
      cancelled = true
    }
  }, [ready])

  if (ready === null) {
    // A link from a message opens in a browser that may not be signed in: the
    // form goes on to it afterwards (lib/landing).
    return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />
  }
  if (!ready) {
    return <PageLoader />
  }
  return <>{children}</>
}

let setupChecked = false

function SetupGuard({ children }: { children: React.ReactNode }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const location = useLocation()
  // Compute the initial 'checking' state from the path so the effect below
  // doesn't have to setState(false) synchronously for special routes —
  // react-hooks/set-state-in-effect flags that pattern as a cascading-render risk.
  const [checking, setChecking] = useState(() => {
    if (setupChecked) return false
    if (location.pathname === '/setup' || location.pathname === '/connect') return false
    return true
  })

  useEffect(() => {
    if (setupChecked || location.pathname === '/setup' || location.pathname === '/connect') {
      return
    }

    api.getSetupStatus()
      .then((data) => {
        if (data.setup_required) {
          navigate('/setup', { replace: true })
          // With the move, which the router makes a transition. By itself it
          // is drawn first, at the address being left: that page's guard finds
          // no session and draws the sign-in form of a panel without accounts.
          startTransition(() => setChecking(false))
        } else {
          setupChecked = true
          setChecking(false)
        }
      })
      .catch(() => {
        setupChecked = true
        setChecking(false)
      })
  }, [navigate, location.pathname])

  if (checking) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background">
        <p className="text-muted-foreground">{t('common.loading')}</p>
      </div>
    )
  }

  return <>{children}</>
}

function TauriGuard({ children }: { children: React.ReactNode }) {
  const location = useLocation()
  if (api.isTauri && !api.isConnected() && location.pathname !== '/connect') {
    return <Navigate to="/connect" replace />
  }
  return <>{children}</>
}

export default function App() {
  return (
    <ErrorBoundary>
    <BrowserRouter>
      <ConfirmProvider>
      <PromptProvider>
      <TauriGuard>
        <SetupGuard>
          <Suspense fallback={<PageLoader />}>
            <Routes>
              <Route path="/connect" element={<Connect />} />
              <Route path="/login" element={<Login />} />
              <Route path="/setup" element={<Setup />} />
              <Route path="/" element={
                <ProtectedRoute>
                  <Layout />
                </ProtectedRoute>
              }>
                <Route index element={<Navigate to={HOME} replace />} />
                <Route path="home" element={<Home />} />
                {/* Tab layouts without a path of their own: each page keeps its address. */}
                <Route element={<DashboardTabs />}>
                  <Route path="dashboard" element={<Dashboard />} />
                  <Route path="running" element={<Running />} />
                </Route>
                <Route element={<Docker />}>
                  <Route path="docker">
                    <Route index element={<Navigate to="stacks" replace />} />
                    <Route path="stacks" element={<DockerStacks />} />
                    <Route path="stacks/:name" element={<DockerStacks />} />
                    <Route path="containers" element={<DockerContainers />} />
                    <Route path="images" element={<DockerImages />} />
                    <Route path="volumes" element={<DockerVolumes />} />
                    <Route path="networks" element={<DockerNetworks />} />
                  </Route>
                  <Route path="appstore" element={<AppStore />} />
                  <Route path="appstore/:appId" element={<AppStore />} />
                </Route>
                {/* The cluster-wide Docker screen is gone: the fleet board shows every
                    server's stacks. Outside the cluster page, so these redirect before
                    its single-server redirect can answer the old address instead. */}
                <Route path="cluster/stacks" element={<Navigate to="/cluster/running" replace />} />
                <Route path="cluster/stacks/:node/:name" element={<LegacyClusterStack />} />
                <Route path="cluster" element={<Cluster />}>
                  <Route index element={<Navigate to="nodes" replace />} />
                  {/* Where a cluster is created or joined; in one, its old address leads to the servers. */}
                  <Route path="overview" element={<ClusterStart />} />
                  <Route path="running" element={<Running scope="cluster" />} />
                  <Route path="nodes" element={<ClusterNodes />} />
                  <Route path="security" element={<ClusterSecurity />} />
                  <Route path="tasks" element={<ClusterTasks />} />
                  <Route path="tasks/new" element={<ClusterTasks />} />
                  <Route path="tasks/runs" element={<ClusterTasks />} />
                  <Route path="tasks/runs/:runId" element={<ClusterTasks />} />
                  <Route path="tasks/:taskId" element={<ClusterTasks />} />
                  <Route path="tasks/:taskId/edit" element={<ClusterTasks />} />
                  {/* The token page became the add-agent dialog; old bookmarks open it. */}
                  <Route path="tokens" element={<Navigate to="/cluster/nodes?add=agent" replace />} />
                </Route>
                <Route path="agents" element={<Agents />} />
                <Route path="map" element={<MapPage />}>
                  <Route index element={<MapDevices />} />
                  <Route path="rack" element={<MapRack />} />
                </Route>
                <Route path="files" element={<Files />} />
                <Route path="logs" element={<Logs />} />
                <Route element={<System />}>
                  <Route path="services" element={<Services />} />
                  <Route path="processes" element={<Processes />} />
                  <Route path="cron" element={<CronJobs />} />
                  <Route path="packages" element={<Packages />} />
                  <Route path="tuning" element={<Tuning />} />
                </Route>
                <Route path="network" element={<Network />}>
                  <Route index element={<Navigate to="interfaces" replace />} />
                  <Route path="interfaces" element={<NetworkInterfaces />} />
                  <Route path="wireguard" element={<NetworkWireGuard />} />
                  <Route path="tailscale" element={<NetworkTailscale />} />
                </Route>
                <Route path="disk" element={<Disk />}>
                  <Route index element={<Navigate to="overview" replace />} />
                  <Route path="overview" element={<DiskOverview />} />
                  <Route path="usage" element={<DiskUsage />} />
                  <Route path="partitions" element={<DiskPartitions />} />
                  <Route path="filesystems" element={<DiskFilesystems />} />
                  <Route path="lvm" element={<DiskLVM />} />
                  <Route path="raid" element={<DiskRAID />} />
                  <Route path="swap" element={<DiskSwap />} />
                  <Route path="network-shares" element={<DiskNetworkShares />} />
                </Route>
                <Route path="firewall" element={<Firewall />}>
                  <Route index element={<Navigate to="rules" replace />} />
                  <Route path="rules" element={<FirewallRules />} />
                  <Route path="ports" element={<FirewallPorts />} />
                  <Route path="portmap" element={<Navigate to="/firewall/ports" replace />} />
                  <Route path="fail2ban" element={<FirewallFail2ban />} />
                  <Route path="docker" element={<FirewallDocker />} />
                  <Route path="logs" element={<Navigate to="/logs?source=firewall" replace />} />
                </Route>
                <Route path="terminal" element={<Terminal />} />
                <Route path="ai" element={<Navigate to="/terminal" replace />} />
                <Route path="settings" element={<Settings />} />
                <Route path="*" element={<NotFound />} />
              </Route>
            </Routes>
          </Suspense>
        </SetupGuard>
      </TauriGuard>
      </PromptProvider>
      </ConfirmProvider>
      <Toaster />
    </BrowserRouter>
    </ErrorBoundary>
  )
}
