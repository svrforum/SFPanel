import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CircleArrowUp } from 'lucide-react'
import { NodeStatusMark } from '@/components/cluster/NodeStatusMark'
import { StatusPill, type StatusPillTone } from '@/components/StatusPill'
import { GROUP_LABEL, lastSeenAgo, nodeGroup, type NodeRoleKind } from '@/lib/clusterNodes'
import { hrefWithNode } from '@/lib/serverScope'
import type { ClusterNode } from '@/types/api'
import { kindLabel } from '../kindLabel'
import { failureReason } from '../updateWords'
import type { RowStep } from './updateProgress'

/** A server's state, or 'unknown' while nobody leads: only a leader hears the others. */
export type ShownStatus = ClusterNode['status'] | 'unknown'

const STATUS_TONE: Record<ShownStatus, StatusPillTone> = {
  online: 'success',
  offline: 'destructive',
  joining: 'muted',
  unknown: 'muted',
}

export function NodeStatus({ status }: { status: ShownStatus }) {
  const { t } = useTranslation()
  const label = {
    online: t('cluster.status.online'),
    offline: t('cluster.status.offline'),
    joining: t('cluster.status.joining'),
    unknown: t('cluster.status.unknown'),
  }[status]
  return <StatusPill tone={STATUS_TONE[status]}>{label}</StatusPill>
}

/** How long a server has not answered: "last seen 12 minutes ago", or that it never did. */
export function LastAnswer({ node }: { node: ClusterNode }) {
  const { t, i18n } = useTranslation()
  const ago = lastSeenAgo(node.last_seen, i18n.language)
  return <>{ago ? t('cluster.nodes.lastAnswer', { ago }) : t('cluster.nodes.neverAnswered')}</>
}

/**
 * The version a server runs, flagged when there is an update to do for it;
 * while one runs, what is being done to it instead. On a phone the flag is the
 * mark of the line above, which counts these servers.
 */
export function NodeVersion({ version, reference, behind, step, compact }: {
  version?: string
  reference?: string
  /** There is an update for it that nothing is doing yet. */
  behind: boolean
  step?: RowStep
  compact?: boolean
}) {
  const { t } = useTranslation()
  if (step?.step === 'failed') {
    return <span className="break-words text-destructive">{t('cluster.update.step.failed', { reason: failureReason(step, t) })}</span>
  }
  if (step) {
    return <span>{{
      turn: t('cluster.update.step.turn'),
      updating: t('cluster.update.step.updating'),
      waiting: t('cluster.update.step.waiting'),
      transfer: t('cluster.update.step.transfer'),
      current: t('cluster.update.step.current'),
      skipped: t('cluster.update.step.skipped'),
      done: version,
    }[step.step]}</span>
  }
  if (!version) return null
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
      <span className="tabular-nums">{version}</span>
      {behind && (compact
        ? <><CircleArrowUp aria-hidden="true" className="h-3.5 w-3.5 text-primary" /><span className="sr-only">{t('cluster.nodes.outdated')}</span></>
        : <StatusPill tone="warning"><span title={t('cluster.nodes.outdatedTitle', { version: reference })}>{t('cluster.nodes.outdated')}</span></StatusPill>
      )}
    </span>
  )
}

/** Its group and labels, for a server that has any. */
export function NodeLabels({ node }: { node: ClusterNode }) {
  const group = nodeGroup(node)
  const labels = Object.entries(node.labels ?? {}).filter(([key]) => key !== GROUP_LABEL)
  if (!group && labels.length === 0) return null
  return (
    <span className="mt-1 flex flex-wrap items-center gap-1">
      {group && <StatusPill tone="primary">{group}</StatusPill>}
      {labels.map(([key, value]) => (
        <span key={key} className="inline-flex items-center rounded bg-secondary px-1.5 text-caption font-medium text-muted-foreground">{key}={value}</span>
      ))}
    </span>
  )
}

/** One server's line, as the phone's list and the table draw it. */
export interface NodeLine {
  node: ClusterNode
  kind: NodeRoleKind
  status: ShownStatus
  /** The server this browser is on. */
  attached: boolean
  version?: string
  reference?: string
  behind: boolean
  step?: RowStep
  menu: ReactNode
}

/**
 * One server on a phone: its name, and one quiet line of what it is. The whole
 * of it opens the server; its menu stands beside the link, not in it.
 */
export function NodeRow({ node, kind, status, attached, version, reference, behind, step, menu }: NodeLine) {
  const { t } = useTranslation()
  const silent = status === 'offline'
  // Of a silent server only why its update failed: the last version it had is not news.
  const hasVersion = silent ? step?.step === 'failed' : !!(version || step)
  return (
    <div data-testid="node-card" className="flex items-center gap-1 pr-2">
      <Link
        to={hrefWithNode('/dashboard', node.id)}
        className="min-w-0 flex-1 rounded-xl px-4 py-3 outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring active:bg-accent"
      >
        <span className="flex gap-2">
          {/* The name's first line, so that the mark stays by it when a long one wraps. */}
          <span className="flex h-[1lh] shrink-0 items-center text-body"><NodeStatusMark status={status} /></span>
          <span data-node-name className="min-w-0 wrap-anywhere text-body font-semibold">{node.name}</span>
          {attached && <span className="shrink-0 self-center text-caption text-muted-foreground">({t('layout.cluster.localNode')})</span>}
          {status === 'online' && <span className="sr-only">{t('cluster.status.online')}</span>}
        </span>
        {/* Each part but the first of a line has a dot before it. The dot of one
            that begins a line falls into the margin, which is cut off. */}
        <span className="mt-0.5 block overflow-hidden text-caption text-muted-foreground">
          <span className="-ml-3 flex flex-wrap items-center gap-y-0.5 *:relative *:pl-3 *:before:absolute *:before:left-1 *:before:text-muted-foreground *:before:content-['·']">
            {silent && <span className="font-medium text-destructive">{t('cluster.status.offline')}</span>}
            {silent && <span className="font-medium text-destructive"><LastAnswer node={node} /></span>}
            {(status === 'joining' || status === 'unknown') && <span>{t(`cluster.status.${status}`)}</span>}
            <span>{kindLabel(kind, t)}</span>
            {hasVersion && <span><NodeVersion version={version} reference={reference} behind={behind} step={step} compact /></span>}
            {node.api_address && <span className="tabular-nums">{node.api_address.replace(/:\d+$/, '')}</span>}
          </span>
        </span>
        <NodeLabels node={node} />
      </Link>
      {menu}
    </div>
  )
}
