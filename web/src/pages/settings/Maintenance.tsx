import { useEffect, useState } from 'react'
import { api } from '@/lib/api'
import { isAgent } from '@/lib/clusterNodes'
import { BackupCard } from './BackupCard'
import { UpdateCard } from './UpdateCard'

/** The panel's own upkeep on one server: its version, and its backups. */
export default function Maintenance({ clusterEnabled }: { clusterEnabled: boolean }) {
  // The server shown, by name and kind. An agent holds no Raft state and
  // refuses a manager's backup; while the list is not read it is asked as a manager is.
  const [node, setNode] = useState<{ name: string; agent: boolean } | null>(null)
  const [offered, setOffered] = useState(false)
  useEffect(() => {
    if (!clusterEnabled) return
    api.getClusterNodes()
      .then((data) => {
        const id = api.currentNode ?? data.local_id
        const found = data.nodes.find((n) => n.id === id)
        setNode(found ? { name: found.name, agent: isAgent(found) } : null)
      })
      .catch(() => { /* the plain title will do */ })
  }, [clusterEnabled])
  const agent = clusterEnabled && !!node?.agent
  return (
    <div className="mt-2 space-y-4">
      <UpdateCard node={clusterEnabled ? node?.name ?? '' : ''} onOffer={setOffered} />
      <BackupCard agent={agent} manager={clusterEnabled && !agent} quiet={offered} />
    </div>
  )
}
