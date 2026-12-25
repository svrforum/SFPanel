import type { TFunction } from 'i18next'
import type { NodeRoleKind } from '@/lib/clusterNodes'

/** What a server is in the cluster, in words. */
export function kindLabel(kind: NodeRoleKind, t: TFunction): string {
  switch (kind) {
    case 'leader':
      return t('cluster.kind.leader')
    case 'manager':
      return t('cluster.kind.manager')
    case 'nonvoter':
      return t('cluster.kind.nonvoter')
    case 'agent':
      return t('cluster.kind.agent')
  }
}
