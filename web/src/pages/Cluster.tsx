import { useMemo, useState } from 'react'
import { Navigate, Outlet, useLocation, useOutletContext } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { LayoutOutletContext } from '@/components/Layout'
import { waitForServerBack } from '@/lib/restart'
import type { ApiWarning } from '@/lib/warnings'
import { RestartingCard } from './cluster/components/ClusterInitForm'
import { ExitWarnings } from './cluster/components/ExitWarnings'
import type { ClusterOutletContext } from './cluster/outlet'

// The node restarts after a leave or a disband: wait for it, then reload (and
// reload anyway once the wait gives up).
const reloadWhenBack = () => waitForServerBack({ onTimeout: () => window.location.reload() })

export default function Cluster() {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const shell = useOutletContext<LayoutOutletContext | undefined>()
  // Set by a leave or a disband the server took: it restarts on its own, and
  // the cluster these pages show, buttons and all, is gone. Kept here, above
  // the redirect below: once the server answers as a single one the shell goes
  // elsewhere, and what the operator has yet to read must not go with it. The
  // warnings outlive `open`, so that the closing dialog is not an empty one.
  const [exit, setExit] = useState<{ how: 'left' | 'disbanded'; warnings: ApiWarning[]; open: boolean } | null>(null)

  const context = useMemo<ClusterOutletContext>(() => ({
    exited: (how, warnings = []) => {
      toast.success(how === 'left' ? t('cluster.leave.success') : t('cluster.disband.done'))
      setExit({ how, warnings, open: warnings.length > 0 })
      // A toast would go with the reload, so what is left to do stays on
      // screen, and the wait for the restart starts once it has been read.
      if (warnings.length === 0) reloadWhenBack()
    },
  }), [t])

  if (exit) {
    return (
      <div className="space-y-6">
        <RestartingCard description={t('cluster.leave.restartingDesc')} />
        <ExitWarnings
          title={exit.how === 'left' ? t('cluster.leave.warningsTitle') : t('cluster.disband.warningsTitle')}
          warnings={exit.warnings}
          open={exit.open}
          onClose={() => {
            setExit((e) => e && { ...e, open: false })
            reloadWhenBack()
          }}
        />
      </div>
    )
  }

  // A standalone panel has a cluster to create or join and nothing else: the
  // other tabs each said only "Cluster not enabled". Only a definite answer
  // sends it there — a cluster node whose status read is late or fails keeps
  // the page it asked for. The fleet board has one server's counterpart.
  // `enabled: false` also comes from a member whose cluster failed to start
  // (`configured: true`); that page is right for it too, since it says the
  // cluster is not running instead of offering create and join.
  const standalone = shell?.clusterStatus?.enabled === false
  if (standalone && pathname !== '/cluster/overview') {
    return <Navigate to={pathname === '/cluster/running' ? '/running' : '/cluster/overview'} replace />
  }
  // And a panel in a cluster has nothing to start.
  if (shell?.clusterEnabled === true && pathname === '/cluster/overview') return <Navigate to="/cluster/nodes" replace />

  return <Outlet context={context} />
}
