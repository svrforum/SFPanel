import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { formatWhen } from '@/lib/relativeTime'
import { cn } from '@/lib/utils'
import type { ClusterEvent } from '@/types/api'
import { listedEvents } from '../clusterList'

/** What happened to the cluster lately, folded under the servers: read when something looks odd, and not before. */
export function RecentEvents({ events }: { events: ClusterEvent[] }) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)
  const listId = useId()
  const listed = listedEvents(events)
  if (listed.length === 0) return null
  const what = (type: string) => ({
    node_joined: t('cluster.events.node_joined'),
    node_left: t('cluster.events.node_left'),
    node_online: t('cluster.events.node_online'),
    node_suspect: t('cluster.events.node_offline'),
    node_offline: t('cluster.events.node_offline'),
    leader_changed: t('cluster.events.leader_changed'),
    node_labels_updated: t('cluster.events.node_labels_updated'),
    node_address_updated: t('cluster.events.node_address_updated'),
  })[type] ?? type

  return (
    <section>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => setOpen((o) => !o)}
        className="-ml-2 flex min-h-11 items-center gap-1 rounded-lg px-2 text-body font-medium text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring md:min-h-8"
      >
        <ChevronRight aria-hidden="true" className={cn('h-4 w-4 transition-transform duration-150 ease-out', open && 'rotate-90')} />
        {t('cluster.events.title', { count: listed.length })}
      </button>
      {open && (
        <ul id={listId} className="mt-1 divide-y divide-border rounded-2xl bg-card">
          {listed.map((e) => (
            <li key={e.id} className="flex flex-wrap items-baseline justify-between gap-x-3 px-4 py-2.5 text-body">
              <span className="min-w-0 break-words">
                <span className="font-medium">{e.node_name || e.node_id.slice(0, 8)}</span>{' '}
                <span className="text-muted-foreground">{what(e.type)}</span>
              </span>
              <time dateTime={e.timestamp} title={new Date(e.timestamp).toLocaleString(i18n.language)} className="shrink-0 text-caption tabular-nums text-muted-foreground">
                {formatWhen(e.timestamp, i18n.language)}
              </time>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
