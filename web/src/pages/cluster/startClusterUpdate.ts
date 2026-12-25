import type { TFunction } from 'i18next'
import { toast } from 'sonner'
import { api, type ApiError } from '@/lib/api'
import { waitForServerBack } from '@/lib/restart'
import { beginClusterUpdateRun, clearClusterUpdateRun, endClusterUpdateRun, pushClusterUpdateEvent } from './updateRun'

/**
 * Has the leader update the cluster, and keeps what it says in updateRun,
 * whichever page is open. The stream can end before the run does: a manager
 * that is not the leader passes it on, and restarts for its own update. The
 * run goes on at the leader all the same, which says so in its overview.
 */
export async function startClusterUpdate({ leaderId, onLeader, agentsAtATime, t }: {
  leaderId: string
  /** This browser is on the leader. */
  onLeader: boolean
  agentsAtATime: number
  t: TFunction
}): Promise<void> {
  beginClusterUpdateRun()
  let heard = false
  try {
    await api.clusterUpdateStream((event) => {
      heard = true
      pushClusterUpdateEvent(event)
      // The leader updates itself last and restarts: its own page waits for
      // it, and comes back as the new release's.
      if (event.overall === 'complete' && event.leader_restarting && onLeader) {
        waitForServerBack({ onTimeout: () => window.location.reload() })
      }
    }, agentsAtATime, onLeader ? undefined : leaderId)
    endClusterUpdateRun()
  } catch (err) {
    if (heard) {
      endClusterUpdateRun()
      return
    }
    // Refused before it began: there is no run, only the reason.
    clearClusterUpdateRun()
    const { status, code, message } = err as ApiError
    toast.error(status === 409 && code === 'UPDATE_IN_PROGRESS' ? t('cluster.update.alreadyRunning') : message)
  }
}
