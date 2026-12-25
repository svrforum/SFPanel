import type { TFunction } from 'i18next'
import type { UpdateRunState, UpdateStep } from './components/updateProgress'

// The words for an update's codes (internal/feature/cluster/update_run.go).
// An older leader sends none: its own sentence, in English, is what there is.

/** Why a server was not updated. */
export function failureReason({ code, detail, message }: Pick<UpdateStep, 'code' | 'detail' | 'message'>, t: TFunction): string {
  switch (code) {
    case 'unreachable':
      return t('cluster.update.reason.unreachable')
    case 'refused':
      return t('cluster.update.reason.refused', { status: detail })
    case 'too_old':
      return t('cluster.update.reason.tooOld')
    case 'install':
      return t('cluster.update.reason.install', { detail })
    case 'unread':
      return t('cluster.update.reason.unread')
    case 'not_back':
      return t('cluster.update.reason.notBack')
    case 'rolled_back':
      return t('cluster.update.reason.rolledBack', { version: detail })
    default:
      return message
  }
}

/** Why the run ended before every server was done. */
export function stopReason({ code, nodes, message }: NonNullable<UpdateRunState['stop']>, t: TFunction): string {
  const names = nodes.join(', ')
  switch (code) {
    case 'lookup':
      return t('cluster.update.stop.lookup')
    case 'wave':
      return t('cluster.update.stop.wave', { names })
    case 'manager':
      return t('cluster.update.stop.manager', { names })
    case 'handover':
      return t('cluster.update.stop.handover')
    case 'leader':
      return t('cluster.update.stop.leader', { names })
    case 'leader_moved':
      return t('cluster.update.stop.leaderMoved')
    default:
      return message
  }
}
