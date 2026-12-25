import { useCallback, useEffect, useMemo, useState } from 'react'
import { createPortal } from 'react-dom'
import { useOutletContext, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Loader2, Plus } from 'lucide-react'
import { toast } from 'sonner'
import { useConfirm } from '@/components/ConfirmDialog'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { api, type ApiError } from '@/lib/api'
import {
  ALL_NODES,
  ROLE_CHANGE_TIMEOUT_MS,
  filterFromQuery,
  filterNodes,
  isAgent,
  isOutdated,
  nodeGroups,
  nodeRoleKind,
  nodesBehind,
  referenceVersion,
  sortNodes,
  type NodeFilter,
  type RoleChange,
} from '@/lib/clusterNodes'
import type { ClusterNode } from '@/types/api'
import { AddAgentDialog } from './components/AddAgentDialog'
import { ClusterMenu } from './components/ClusterMenu'
import { ClusterUpdateDialog } from './components/ClusterUpdateDialog'
import { ClusterUpdateLine } from './components/ClusterUpdateLine'
import { ConvertNodeDialog } from './components/ConvertNodeDialog'
import { EditNodeAddressDialog } from './components/EditNodeAddressDialog'
import type { NodeLine } from './components/NodeCard'
import { NodeFilterBar } from './components/NodeFilterBar'
import { NodeLabelsDialog } from './components/NodeLabelsDialog'
import { NodeList } from './components/NodeList'
import { NodeRowMenu } from './components/NodeRowMenu'
import { Notice } from './components/Notice'
import { PromoteNodeDialog } from './components/PromoteNodeDialog'
import { RecentEvents } from './components/RecentEvents'
import { RoleChangeProgress, RotateLink } from './components/RoleChangeProgress'
import { reduceUpdateEvents, rowStep } from './components/updateProgress'
import { votersNeeded } from './clusterList'
import type { ClusterOutletContext } from './outlet'
import { startClusterUpdate } from './startClusterUpdate'
import { markClusterUpdateSeen, settleClusterUpdateRun, updatingTo, useClusterUpdateRun } from './updateRun'
import { useClusterList } from './useClusterList'

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** With fewer servers than this they are all in sight, and a search in front of them is in the way. */
const SEARCH_FROM = 11

/** The dialog of one server that is open, and the server: kept while it closes. */
interface Opened { dialog: 'labels' | 'address' | 'convert' | 'promote'; node: ClusterNode; open: boolean }

export default function ClusterNodes() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const { headSlot, exited } = useOutletContext<ClusterOutletContext>()
  const { localId } = useServerScope()
  const [searchParams, setSearchParams] = useSearchParams()
  const { list, complete, error, asking, read, retry } = useClusterList()

  // Read once: a link opens the list already filtered, and from then on the
  // filter is the page's own and the address is left alone.
  const [filter, setFilter] = useState<NodeFilter>(() => filterFromQuery(searchParams))
  const [linked] = useState(() => ['kind', 'status', 'group', 'q'].some((key) => searchParams.has(key)))
  // The old token page's address lands here with ?add=agent (App.tsx).
  const [addOpen, setAddOpen] = useState(() => searchParams.get('add') === 'agent')
  const [opened, setOpened] = useState<Opened | null>(null)
  const [updateOpen, setUpdateOpen] = useState(false)
  // The conversions and promotions the page follows, and the managers removed
  // here, whose secrets are to be rotated. Kept in this page only: a reload
  // forgets them, and the list still shows where each server ended up.
  const [changes, setChanges] = useState<(RoleChange & { done?: boolean })[]>([])
  const [removed, setRemoved] = useState<{ id: string; name: string }[]>([])

  const run = useClusterUpdateRun()
  const progress = useMemo(() => reduceUpdateEvents(run.events), [run.events])
  useEffect(() => { if (!run.running) markClusterUpdateSeen() }, [run])
  useEffect(() => { if (list?.leader === 'heard' && !list.updating) settleClusterUpdateRun() }, [list, run])

  // Every 3s while a conversion or promotion is under way. A conversion takes
  // a voter out of Raft and a promotion adds one, so the managers may be
  // electing a leader: a 503 or any other miss is not shown, the next read
  // asks again. Past the timeout the ordinary pace is enough.
  useVisibleInterval(() => {
    const now = Date.now()
    if (changes.some((c) => !c.done && now - c.startedAt <= ROLE_CHANGE_TIMEOUT_MS)) void read({ quiet: true })
  }, 3000)

  // After a change the list is read again and the shell is told, so the server
  // picker shows the same servers, groups and leader as this list.
  const changed = useCallback(() => {
    void read()
    window.dispatchEvent(new Event('sfpanel:cluster-changed'))
  }, [read])

  const changeDone = useCallback((nodeId: string) => {
    setChanges((prev) => prev.map((c) => (c.nodeId === nodeId ? { ...c, done: true } : c)))
    changed()
  }, [changed])

  const dismissChange = useCallback((nodeId: string) => {
    setChanges((prev) => prev.filter((c) => c.nodeId !== nodeId))
  }, [])

  const reference = useMemo(() => referenceVersion(list?.latest, list?.metrics.map((m) => m.version) ?? []), [list])
  const target = list ? updatingTo(run, progress, list) : null

  const startChange = (node: ClusterNode, to: RoleChange['target']) => {
    setChanges((prev) => [
      ...prev.filter((c) => c.nodeId !== node.id),
      { nodeId: node.id, name: node.name, target: to, startedAt: Date.now() },
    ])
  }

  const remove = async (node: ClusterNode) => {
    // A removed agent stays an agent until it is reset on its own server: the
    // operator needs the command that makes it a standalone panel again.
    const ok = await confirm({
      title: t('cluster.nodes.confirmRemove', { name: node.name }),
      description: isAgent(node) ? t('cluster.nodes.removeAgentDesc') : t('cluster.nodes.removeManagerDesc'),
      confirmLabel: t('cluster.nodes.remove'),
      danger: true,
    })
    if (!ok) return
    try {
      await api.removeClusterNode(node.id)
    } catch (err) {
      if ((err as ApiError).code !== 'CLUSTER_QUORUM') {
        toast.error(message(err))
        return
      }
      const anyway = await confirm({
        title: t('cluster.nodes.lastManager'),
        description: t('cluster.nodes.lastManagerDesc', { name: node.name }),
        confirmLabel: t('cluster.nodes.removeAnyway'),
        danger: true,
      })
      if (!anyway) return
      try {
        await api.removeClusterNode(node.id, true)
      } catch (again) {
        toast.error(message(again))
        return
      }
    }
    if (isAgent(node)) toast.success(t('cluster.nodes.removed', { name: node.name }))
    // It still holds the cluster's secrets. The question said so, and was gone with the answer.
    else setRemoved((prev) => [...prev, { id: node.id, name: node.name }])
    changed()
  }

  const transfer = async (node: ClusterNode) => {
    const ok = await confirm({
      title: t('cluster.nodes.confirmTransfer', { name: node.name }),
      description: t('cluster.nodes.transferDesc'),
      confirmLabel: t('cluster.nodes.transferAction'),
    })
    if (!ok) return
    try {
      await api.transferClusterLeadership(node.id)
      toast.success(t('cluster.nodes.leaderTransferred', { name: node.name }))
      // The election takes a moment: asked at once, the old leader still leads.
      setTimeout(changed, 2000)
    } catch (err) {
      toast.error(message(err))
    }
  }

  const leave = async () => {
    const ok = await confirm({
      title: t('cluster.leave.confirm'),
      description: t('cluster.leave.confirmDesc'),
      confirmLabel: t('cluster.leave.action'),
      danger: true,
    })
    if (!ok) return
    try {
      exited('left', (await api.leaveCluster()).warnings)
    } catch (err) {
      const { status, code, serverMessage } = err as ApiError
      // Only a quorum refusal is one that forcing gets past. The reason (how
      // many voters would be left) is in the server's sentence.
      if (status !== 409 || code !== 'CLUSTER_QUORUM') {
        toast.error(message(err))
        return
      }
      const force = await confirm({
        title: t('cluster.leave.forceConfirm'),
        description: serverMessage,
        confirmLabel: t('cluster.leave.forceAction'),
        danger: true,
      })
      if (!force) return
      try {
        exited('left', (await api.leaveCluster(true)).warnings)
      } catch (again) {
        toast.error(message(again))
      }
    }
  }

  // Closed, the dialog is not asked for again by a reload of the same address.
  const setAdding = (open: boolean) => {
    setAddOpen(open)
    if (!open && searchParams.has('add')) {
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev)
        next.delete('add')
        return next
      }, { replace: true })
    }
  }

  // An answer without a server in it is one of a server that is in no cluster
  // any more: the status is about to say so.
  if (!list || list.nodes.length === 0) {
    return (
      <ListLoadState loading={asking} error={asking ? null : error ?? ''} errorTitle={t('cluster.nodes.loadError')} onRetry={retry} />
    )
  }

  const { nodes, metrics, leaderId, leader } = list
  const hasLeader = leader !== 'none'
  const versions = new Map(metrics.map((m) => [m.node_id, m.version]))
  // Where the update this browser started has each server, against the release it brings.
  const steps = new Map(nodes.map((n) => [n.id, rowStep(progress, run.running, n.id, isOutdated(versions.get(n.id), progress.target))]))
  // What it has done, or has left the leader to end with, is not left to do.
  const behind = nodesBehind(nodes, metrics, target || reference).filter((n) => {
    const step = steps.get(n.id)?.step
    return step !== 'done' && !(progress.verdict === 'complete' && step === 'waiting')
  })
  const groups = nodeGroups(nodes)
  const searching = nodes.length >= SEARCH_FROM || linked
  const shown = sortNodes(filterNodes(nodes, filter), '')

  const openFor = (dialog: Opened['dialog']) => (node: ClusterNode) => setOpened({ dialog, node, open: true })
  const dialog = (which: Opened['dialog']) => ({
    open: opened?.dialog === which && opened.open,
    onOpenChange: (next: boolean) => { if (!next) setOpened((o) => o && { ...o, open: false }) },
    node: opened?.dialog === which ? opened.node : null,
  })

  const menuOf = (node: ClusterNode) => (
    <NodeRowMenu
      node={node}
      localId={localId}
      leaderId={leaderId}
      hasLeader={hasLeader}
      onLabels={openFor('labels')}
      onAddress={openFor('address')}
      onTransfer={transfer}
      onRemove={remove}
      onConvert={openFor('convert')}
      onPromote={openFor('promote')}
      onLeave={leave}
    />
  )
  const lines: NodeLine[] = shown.map((node) => {
    const attached = node.id === localId
    const step = steps.get(node.id)
    // Back on the release, though its next heartbeat has yet to say so.
    const updated = step?.step === 'done'
    return {
      node,
      attached,
      reference,
      kind: nodeRoleKind(node, leaderId),
      // This server answers: the page is open on it.
      status: list.statesKnown ? node.status : attached ? 'online' : 'unknown',
      version: updated ? progress.target : versions.get(node.id),
      step: updated ? undefined : step,
      // While an update runs the line above says how many it has to go.
      behind: target === null && behind.includes(node),
      menu: menuOf(node),
    }
  })
  // A converting node leaves Raft before it registers as an agent, and for
  // that moment the list does not have it: its row stays, saying so.
  const absent = changes
    .filter((c) => !c.done && !nodes.some((n) => n.id === c.nodeId))
    .map((c) => ({ id: c.nodeId, name: c.name, text: c.target === 'agent' ? t('cluster.convert.started', { name: c.name }) : t('cluster.promote.started', { name: c.name }) }))

  return (
    <div className="space-y-4">
      {headSlot && createPortal(
        <>
          {/* The page's one thing to do only while there is nothing else on it. */}
          <Button size="sm" variant={nodes.length === 1 ? 'default' : 'outline'} onClick={() => setAdding(true)}>
            <Plus />
            {t('cluster.addAgent.button')}
          </Button>
          <ClusterMenu
            name={list.name}
            hasLeader={hasLeader}
            updating={target !== null}
            onUpdate={() => setUpdateOpen(true)}
            onRenamed={changed}
            onDisbanded={(warnings) => exited('disbanded', warnings)}
          />
        </>,
        headSlot,
      )}

      {leader === 'none' && <Notice tone="failed">{t('cluster.nodes.noLeader', votersNeeded(nodes))}</Notice>}
      {leader === 'unreachable' && <Notice tone="warning">{t('cluster.nodes.leaderUnreachable')}</Notice>}
      {error && leader !== 'none' && (
        <Notice
          tone="warning"
          detail={error}
          action={<Button size="sm" variant="outline" onClick={retry} disabled={asking}>{asking && <Loader2 className="animate-spin" />}{t('common.retry')}</Button>}
        >
          {t('cluster.nodes.loadFailed')}
        </Notice>
      )}
      <ClusterUpdateLine
        target={target}
        progress={progress}
        behind={behind}
        reference={reference}
        hasLeader={hasLeader}
        onUpdate={() => setUpdateOpen(true)}
      />
      {changes.map((c) => (
        <RoleChangeProgress
          key={c.nodeId}
          nodeId={c.nodeId}
          name={c.name}
          target={c.target}
          startedAt={c.startedAt}
          nodes={nodes}
          onDone={changeDone}
          onDismiss={dismissChange}
        />
      ))}
      {removed.map(({ id, name }) => (
        <Notice key={id} tone="success" action={<RotateLink />} onClose={() => setRemoved((prev) => prev.filter((r) => r.id !== id))}>
          {t('cluster.nodes.removedManager', { name })}
        </Notice>
      ))}

      {searching && <NodeFilterBar filter={filter} onChange={setFilter} groups={groups} total={nodes.length} shown={shown.length} />}

      {shown.length === 0 && absent.length === 0 ? (
        <div className="bg-card rounded-2xl p-8 text-center text-body text-muted-foreground space-y-3">
          <p>{t('cluster.nodes.noMatch')}</p>
          <Button variant="outline" size="sm" onClick={() => setFilter(ALL_NODES)}>
            {t('cluster.nodes.clearFilters')}
          </Button>
        </div>
      ) : (
        <NodeList lines={lines} absent={absent} versionsKnown={complete} />
      )}

      <RecentEvents events={list.events} />

      <AddAgentDialog open={addOpen} onOpenChange={setAdding} onJoined={changed} />
      <NodeLabelsDialog {...dialog('labels')} onSaved={changed} />
      <EditNodeAddressDialog {...dialog('address')} onSaved={changed} />
      <ConvertNodeDialog {...dialog('convert')} localId={localId} nodes={nodes} onStarted={(node) => startChange(node, 'agent')} />
      <PromoteNodeDialog {...dialog('promote')} onStarted={(node) => startChange(node, 'manager')} />
      <ClusterUpdateDialog
        open={updateOpen}
        onOpenChange={setUpdateOpen}
        nodes={nodes}
        behind={behind}
        version={reference}
        onStart={(agentsAtATime) => void startClusterUpdate({ leaderId, onLeader: leaderId === localId, agentsAtATime, t })}
      />
    </div>
  )
}
