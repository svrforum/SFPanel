import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'
import { PortChips } from '@/components/docker/PortChips'
import { StatusPill } from '@/components/StatusPill'
import { cn } from '@/lib/utils'
import { containerProblem, stackInPart, type RunningContainer, type RunningGuest, type RunningStack } from '@/lib/running'
import { NodeLink } from './NodeLink'
import { containerTarget, nodeSectionId, stackTarget, type Scope } from './targets'
import type { GuestServer } from './useRunningBoard'
import { containerWord, exitText, guestMeta, guestWord, serviceNote, stackWord } from './words'

// The whole tile answers a click through its name's link, stretched over the
// tile; the port chips sit above that layer as links of their own.
const tileClass = 'relative flex min-w-0 flex-col gap-1.5 rounded-xl border border-border bg-card p-3'
const tileAttention = 'border-destructive/40 bg-destructive/5'
const nameLink = 'min-w-0 break-words text-body font-semibold outline-none after:absolute after:inset-0 after:rounded-xl hover:underline focus-visible:after:ring-2 focus-visible:after:ring-ring'

export function StackTile({ stack, scope, nodeId, newImages = 0, note }: {
  stack: RunningStack
  scope: Scope
  nodeId: string
  /** How many of its images have a newer one: the tile then opens the stack on its update. */
  newImages?: number
  /** A line of its own under the name. */
  note?: string
}) {
  const { t, i18n } = useTranslation()
  const problems = stack.containers.filter((c) => containerProblem(c) !== null)
  const attention = stackInPart(stack) || problems.length > 0
  const word = stackWord(stack, attention, t)
  const opens = stackTarget(scope, stack)
  return (
    <li className={cn(tileClass, attention && tileAttention)}>
      <div className="flex items-start justify-between gap-2">
        <NodeLink target={newImages > 0 ? { ...opens, to: `${opens.to}?update=1` } : opens} nodeId={nodeId} className={nameLink}>{stack.name}</NodeLink>
        <div className="flex shrink-0 flex-col items-end gap-1">
          <StatusPill tone={word.tone}>{word.text}</StatusPill>
          {newImages > 0 && <StatusPill tone="primary">{t('docker.stacks.newImages', { count: newImages })}</StatusPill>}
        </div>
      </div>
      {note && <p className="text-caption text-muted-foreground">{note}</p>}
      <p className="break-words text-caption text-muted-foreground">
        {stack.services.length === 0 ? t('running.stack.noContainers') : stack.services.map((s, i) => {
          // A stack that is down says so in its pill: its services do not each
          // repeat "stopped", only what ended otherwise.
          const note = stack.state === 'stopped' && s.container.health === 'stopped' ? null : serviceNote(s.container, t, i18n.language)
          const problem = containerProblem(s.container) !== null
          return (
            <Fragment key={s.name}>
              {i > 0 && ' · '}
              <span className={cn(problem && 'font-semibold text-destructive')}>{note ? `${s.name} ${note}` : s.name}</span>
            </Fragment>
          )
        })}
      </p>
      <PortChips ports={stack.ports} className="relative z-10" />
    </li>
  )
}

export function ContainerTile({ container, scope, nodeId }: { container: RunningContainer; scope: Scope; nodeId: string }) {
  const { t, i18n } = useTranslation()
  const attention = containerProblem(container) !== null
  const word = containerWord(container, t)
  const exited = container.state.toLowerCase() === 'exited' && !container.startFailed
  return (
    <li className={cn(tileClass, attention && tileAttention)}>
      <div className="flex items-start justify-between gap-2">
        <NodeLink target={containerTarget(scope, container.id)} nodeId={nodeId} className={nameLink}>{container.name}</NodeLink>
        <StatusPill tone={word.tone} className="shrink-0">{word.text}</StatusPill>
      </div>
      <p className="break-all text-caption text-muted-foreground">
        {exited ? exitText(container, t, i18n.language) : t('running.image', { image: container.image })}
      </p>
      <PortChips ports={container.ports} className="relative z-10" />
    </li>
  )
}

const serverLink = 'inline-flex min-h-8 items-center break-words rounded-sm font-semibold text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'

/**
 * A virtual machine or LXC container of a Proxmox node. The panel has no
 * screen of its own for a guest, so the tile is no link; a guest that is one
 * of the cluster's nodes links to that node — its section on the datacenter
 * board, its own board otherwise.
 */
export function GuestTile({ guest, server, scope, onReveal }: {
  guest: RunningGuest
  server?: GuestServer
  scope: Scope
  /** Brings a node's section on this page into view and focus. */
  onReveal?: (nodeId: string) => void
}) {
  const { t } = useTranslation()
  const word = guestWord(guest, t)
  return (
    <li className={tileClass}>
      <div className="flex items-start justify-between gap-2">
        <p className="min-w-0 break-words text-body font-semibold">{guest.title}</p>
        <StatusPill tone={word.tone} className="shrink-0">{word.text}</StatusPill>
      </div>
      <p className="break-words text-caption text-muted-foreground">{guestMeta(guest, t)}</p>
      {guest.tags.length > 0 && (
        <ul aria-label={t('running.guest.tags')} className="flex flex-wrap gap-1.5">
          {guest.tags.map((tag) => <li key={tag} className="break-all rounded-lg bg-secondary px-2 py-0.5 text-caption text-muted-foreground">{tag}</li>)}
        </ul>
      )}
      {server && (
        <p className="flex flex-wrap items-center gap-x-1.5 text-caption">
          <span className="text-muted-foreground">{t('running.guest.isNode')}</span>{' '}
          {scope === 'cluster' ? (
            <a
              href={`#${nodeSectionId(server.id)}`}
              className={serverLink}
              onClick={(e) => {
                if (!onReveal) return
                e.preventDefault()
                onReveal(server.id)
              }}
            >
              {server.name}
            </a>
          ) : (
            <NodeLink target={{ to: '/running', onNode: true }} nodeId={server.id} className={serverLink}>{server.name}</NodeLink>
          )}
        </p>
      )}
    </li>
  )
}
