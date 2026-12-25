import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowDownToLine, ArrowRightLeft, ArrowUpToLine, LogOut, MoreHorizontal, Pencil, Tag, Trash2 } from 'lucide-react'
import type { ClusterNode } from '@/types/api'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { isAgent, isManager, nodeRoleKind } from '@/lib/clusterNodes'

export interface NodeActions {
  onLabels: (node: ClusterNode) => void
  onAddress: (node: ClusterNode) => void
  onTransfer: (node: ClusterNode) => void
  onRemove: (node: ClusterNode) => void
  onConvert: (node: ClusterNode) => void
  onPromote: (node: ClusterNode) => void
  /** Only ever of the server this browser is on. */
  onLeave: () => void
}

// One menu per server, shared by the table and the phone's list, that offers
// only what a server of that kind can do. Labels, addresses, the leadership
// and removal are leader operations, and every manager can ask for them: the
// server forwards a follower's request to the leader. Without a leader none of
// them can land, and what is left is for this server to leave.
export function NodeRowMenu({ node, localId, leaderId, hasLeader, onLabels, onAddress, onTransfer, onRemove, onConvert, onPromote, onLeave }: NodeActions & {
  node: ClusterNode
  localId: string
  leaderId: string
  hasLeader: boolean
}) {
  const { t } = useTranslation()
  const hintId = useId()
  const here = node.id === localId
  if (!hasLeader && !here) return null
  // An agent's certificate names the address it registered with, so editing
  // it would only break the link; and the server has no agent to hand the
  // leadership to (404).
  const canAddress = hasLeader && isManager(node)
  // A voting manager, or an older record with no role: a non-voter cannot lead.
  const canTransfer = hasLeader && node.status === 'online' && node.id !== leaderId && nodeRoleKind(node, leaderId) === 'manager'
  // This server leaves; the leader hands the leadership away first.
  const canRemove = hasLeader && !here && node.id !== leaderId
  // The leader runs the conversion and refuses to convert itself: the item is
  // there but held back, with the way out next to it. A node that does not
  // answer cannot take part in either change.
  const canConvert = hasLeader && isManager(node) && node.status === 'online'
  const convertHeld = node.id === leaderId
  const canPromote = hasLeader && isAgent(node) && node.status === 'online'
  // An item that asks for more before anything happens says so.
  const asks = (label: string) => t('common.asks', { label })

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={t('cluster.nodes.actionsFor', { name: node.name })}>
          <MoreHorizontal className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {hasLeader && (
          <DropdownMenuItem onClick={() => onLabels(node)}>
            <Tag />
            {asks(t('cluster.nodes.editLabels'))}
          </DropdownMenuItem>
        )}
        {canAddress && (
          <DropdownMenuItem onClick={() => onAddress(node)}>
            <Pencil />
            {asks(t('cluster.nodes.editAddress'))}
          </DropdownMenuItem>
        )}
        {canTransfer && (
          <DropdownMenuItem onClick={() => onTransfer(node)}>
            <ArrowRightLeft />
            {t('cluster.nodes.makeLeader')}
          </DropdownMenuItem>
        )}
        {canConvert && (
          <>
            <DropdownMenuItem
              disabled={convertHeld}
              aria-describedby={convertHeld ? hintId : undefined}
              onClick={() => onConvert(node)}
            >
              <ArrowDownToLine />
              {asks(t('cluster.convert.menu'))}
            </DropdownMenuItem>
            {/* Outside the item: a disabled item takes no pointer, so a title would never show. */}
            {convertHeld && (
              <p id={hintId} className="px-2 pb-1.5 max-w-56 text-caption text-muted-foreground">
                {t('cluster.convert.leaderHint')}
              </p>
            )}
          </>
        )}
        {canPromote && (
          <DropdownMenuItem onClick={() => onPromote(node)}>
            <ArrowUpToLine />
            {asks(t('cluster.promote.menu'))}
          </DropdownMenuItem>
        )}
        {(canRemove || here) && (
          <>
            {hasLeader && <DropdownMenuSeparator />}
            {here ? (
              <DropdownMenuItem variant="destructive" onClick={onLeave}>
                <LogOut />
                {asks(t('cluster.leave.action'))}
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem variant="destructive" onClick={() => onRemove(node)}>
                <Trash2 />
                {asks(t('cluster.nodes.remove'))}
              </DropdownMenuItem>
            )}
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
