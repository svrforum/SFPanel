import { useTranslation } from 'react-i18next'
import { Navigate } from 'react-router-dom'
import { Server } from 'lucide-react'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import { api } from '@/lib/api'
import { ClusterInitForm } from './components/ClusterInitForm'

const readStatus = () => api.getClusterStatus()

/**
 * The cluster page of a server that is in none: create one or join one. Only
 * for a server that says so itself. When its status could not be read, this
 * used to offer a server that is in a cluster to start another.
 */
export default function ClusterStart() {
  const { t } = useTranslation()
  // The shell has asked already. This page asks only while that gave nothing:
  // the shell keeps the first answer of a single server for good, and one of
  // the page's own, once it has joined, would send it back and forth.
  const { status: known } = useServerScope()
  const { data, loading, error, message, retry } = usePolledResource(readStatus, 15_000, known === null)
  const status = known ?? data

  if (!status) {
    if (error) return <ListLoadState loading={loading} error={message} errorTitle={t('cluster.start.loadError')} onRetry={retry} />
    return <LoadingBlock shape="form" />
  }
  if (status.enabled) return <Navigate to="/cluster/nodes" replace />
  if (status.configured) {
    // A member whose cluster did not start: offering Init or Join here would
    // replace the membership it still has, so say what happened instead.
    return (
      <div role="alert" className="bg-card rounded-2xl p-8 max-w-lg mx-auto text-center space-y-3">
        <Server className="h-12 w-12 text-muted-foreground mx-auto" />
        <h2 className="text-heading font-semibold">{t('cluster.notRunning.title')}</h2>
        <p className="text-body text-muted-foreground">{t('cluster.notRunning.description')}</p>
        <code className="inline-block rounded-lg bg-secondary/60 px-3 py-1.5 text-caption">sudo systemctl restart sfpanel</code>
      </div>
    )
  }
  return <ClusterInitForm />
}
