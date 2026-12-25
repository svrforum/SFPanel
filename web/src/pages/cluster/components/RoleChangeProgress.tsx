import { useEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import type { ClusterNode } from '@/types/api'
import { roleChangePhase, type RoleChange, type RoleChangeFailure } from '@/lib/clusterNodes'
import { useNow } from '@/hooks/useNow'
import { Button } from '@/components/ui/button'
import { Notice, type NoticeTone } from './Notice'

// One line per conversion or promotion the node list is following. The server
// said 202 and nothing more, so where the change stands is read from the list
// the page keeps fetching; the line stays after the end until it is closed, so
// the operator sees what to do next.
export function RoleChangeProgress({ nodeId, name, target, nodes, startedAt, onDone, onDismiss }: RoleChange & {
  nodes: ClusterNode[]
  /** Once, when the node is what it was asked to become. */
  onDone: (nodeId: string) => void
  onDismiss: (nodeId: string) => void
}) {
  const { t } = useTranslation()
  const now = useNow(1000)
  const phase = roleChangePhase({ nodeId, target, startedAt }, nodes, now)

  const told = useRef(false)
  useEffect(() => {
    if (phase !== 'done' || told.current) return
    told.current = true
    onDone(nodeId)
  }, [phase, nodeId, onDone])

  const toAgent = target === 'agent'
  let tone: NoticeTone = 'running'
  let text = toAgent ? t('cluster.convert.started', { name }) : t('cluster.promote.started', { name })
  let action: ReactNode = null
  if (phase === 'done') {
    tone = 'success'
    text = toAgent ? t('cluster.convert.doneCard', { name }) : t('cluster.promote.done', { name })
    // The node held the JWT key and the proxy secret until a moment ago.
    if (toAgent) action = <RotateLink />
  } else if (phase === 'raftPort') {
    tone = 'warning'
    text = t('cluster.promote.raftPort', { name })
  } else if (phase === 'timeout') {
    tone = 'warning'
    text = toAgent ? t('cluster.convert.timeout') : t('cluster.promote.timeout')
  }

  return (
    // A change still under way has nothing to close: it ends by itself.
    <Notice tone={tone} action={action} onClose={phase === 'running' ? undefined : () => onDismiss(nodeId)} data-testid="role-change">
      {text}
    </Notice>
  )
}

/** Where the secrets are rotated that a server took with it. */
export function RotateLink() {
  const { t } = useTranslation()
  return (
    <Button asChild size="sm" variant="outline">
      <Link to="/cluster/security">{t('cluster.convert.toSecurity')}</Link>
    </Button>
  )
}

/** A refused or unanswered conversion or promotion, inside its dialog. */
export function RoleChangeFailureNote({ failure, refusedTitle, noAnswer }: {
  failure: RoleChangeFailure
  refusedTitle: string
  noAnswer: string
}) {
  return (
    <div role="alert" className="rounded-xl bg-destructive/10 p-3 text-destructive space-y-1">
      {failure.kind === 'refused' && <p className="text-body font-medium">{refusedTitle}</p>}
      {/* Without an answer the change may be under way: what to check, not the transport error. */}
      <p className="text-body break-words">{failure.kind === 'noAnswer' ? noAnswer : failure.message}</p>
    </div>
  )
}
