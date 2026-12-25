import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import type { ClusterNode } from '@/types/api'
import { clearClusterUpdateRun } from '../updateRun'
import { stopReason } from '../updateWords'
import { Notice } from './Notice'
import type { UpdateRunState } from './updateProgress'

/**
 * Above the servers: that some are behind, with the button that updates them;
 * how far an update is; or how it ended, until that is closed. A stream that
 * broke off is no end: then the leader's list has the word.
 */
export function ClusterUpdateLine({ target, progress, behind, reference, hasLeader, onUpdate }: {
  /** The release an update under way is to; '' while the leader is looking it up, null without one (updatingTo). */
  target: string | null
  progress: UpdateRunState
  /** The servers there are to update, and to what. */
  behind: ClusterNode[]
  reference?: string
  hasLeader: boolean
  onUpdate: () => void
}) {
  const { t } = useTranslation()
  if (target === '') return <Notice tone="running" data-testid="cluster-update">{t('cluster.update.starting')}</Notice>
  if (target !== null) {
    return (
      <Notice tone="running" data-testid="cluster-update">
        {behind.length > 0
          ? t('cluster.update.running', { version: target, count: behind.length })
          : t('cluster.update.finishing', { version: target })}
      </Notice>
    )
  }

  const { verdict, stop, done, leaderRestarting } = progress
  const version = progress.target ?? reference
  const todo = behind.length > 0 && (
    <Notice
      tone="todo"
      data-testid="cluster-behind"
      action={hasLeader && <Button size="sm" onClick={onUpdate}>{t('cluster.update.action')}</Button>}
    >
      {t('cluster.update.behind', { count: behind.length, version: reference })}
    </Notice>
  )
  if (!verdict) return todo || null
  return (
    <>
      {stop ? (
        <Notice tone="failed" detail={stopReason(stop, t)} onClose={clearClusterUpdateRun} data-testid="cluster-update">
          {t('cluster.update.stopped')}
        </Notice>
      ) : (
        <Notice tone="success" detail={leaderRestarting && t('cluster.update.leaderRestarting')} onClose={clearClusterUpdateRun} data-testid="cluster-update">
          {done > 0 ? t('cluster.update.done', { count: done, version }) : t('cluster.update.current', { version })}
        </Notice>
      )}
      {todo}
    </>
  )
}
