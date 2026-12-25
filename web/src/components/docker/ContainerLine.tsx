import type { ReactNode } from 'react'
import { PortChips } from '@/components/docker/PortChips'
import { cn } from '@/lib/utils'
import type { PortChip } from '@/lib/running'

/**
 * A container or a stack's service: its name and state, what there is to say
 * of it, its ports, and what can be done with it. One line in columns where
 * the list has the room, by its own width and not the window's, and one that
 * wraps where it has not: the same list on a phone and on a desktop.
 */
export function ContainerLine({ name, onOpen, badge, reason, detail, ports, stats, lead, actions }: {
  name: string
  /** Pressing the name. Without it the name is words. */
  onOpen?: () => void
  badge: ReactNode
  /** Why it needs looking at; stands in place of the detail. */
  reason?: string | null
  detail?: string
  ports: PortChip[]
  /** What it uses. A list that passes it gives it a column, empty or not. */
  stats?: ReactNode
  lead?: ReactNode
  actions: ReactNode
}) {
  return (
    <li className={cn(
      'flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 @min-[760px]:grid',
      stats === undefined ? '@min-[760px]:grid-cols-[minmax(0,1fr)_minmax(0,13rem)_auto]' : '@min-[760px]:grid-cols-[minmax(0,1fr)_9.5rem_minmax(0,13rem)_auto]',
    )}>
      <div className="flex min-w-0 flex-1 basis-64 items-center gap-3">
        {lead}
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            {onOpen ? (
              <button type="button" onClick={onOpen} className="min-w-0 rounded-sm text-left text-body font-semibold wrap-anywhere outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{name}</button>
            ) : <span className="min-w-0 text-body font-semibold wrap-anywhere">{name}</span>}
            <span className="shrink-0">{badge}</span>
          </div>
          {(reason || detail) && (
            <p title={reason ? undefined : detail} className={cn('mt-0.5 text-caption', reason ? 'text-destructive' : 'truncate text-muted-foreground')}>{reason || detail}</p>
          )}
        </div>
      </div>
      {stats !== undefined && <div className="@max-[760px]:empty:hidden">{stats}</div>}
      <div className="min-w-0 basis-full @max-[760px]:empty:hidden @min-[760px]:basis-auto"><PortChips ports={ports} /></div>
      <div className="flex flex-wrap items-center gap-1 @min-[760px]:justify-end">{actions}</div>
    </li>
  )
}

export function ContainerLines({ children, label }: { children: ReactNode; label?: string }) {
  return <ul aria-label={label} className="@container divide-y divide-border overflow-hidden rounded-2xl bg-card">{children}</ul>
}
