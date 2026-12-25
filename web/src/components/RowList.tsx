import type { ReactNode, Ref } from 'react'
import { Link } from 'react-router-dom'
import { cn } from '@/lib/utils'

/**
 * A list that reads as rows at every width, in place of a table that runs past
 * a phone's edge and a second list of cards beside it. A row is two lines, and
 * one where the list has the room: its own room, not the window's, so half a
 * desktop reads as a phone does.
 */
export function RowList({ children, label, ref }: { children: ReactNode; label?: string; ref?: Ref<HTMLUListElement> }) {
  return (
    <ul ref={ref} aria-label={label} className="@container divide-y divide-border overflow-hidden rounded-2xl bg-card">
      {children}
    </ul>
  )
}

interface RowProps {
  /** What useListMotion follows the row by. */
  id?: string | number
  title: ReactNode
  /** What the row says of it: the second line. */
  meta?: ReactNode
  /** Its number or its state, at the end of the first line. */
  value?: ReactNode
  lead?: ReactNode
  /** What can be done with it. They stand beside the link or button the row is, never inside it. */
  actions?: ReactNode
  /** The address the row leads to, as Link takes it: a server's page has been through href(). */
  to?: string
  onClick?: () => void
  /** `danger`: what the row says is wrong is in red, its name stays readable. `muted`: it does not count now. */
  tone?: 'danger' | 'muted'
}

export function Row({ id, title, meta, value, lead, actions, to, onClick, tone }: RowProps) {
  const area = cn(
    'flex min-h-14 min-w-0 flex-1 items-center gap-3 py-2.5 pl-4 text-left',
    actions ? 'pr-2' : 'pr-4',
    (to || onClick) && 'outline-none transition-colors hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
  )
  const words = (
    <>
      {lead && <span className="shrink-0">{lead}</span>}
      <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 @2xl:flex">
        {/* A share of the list, not of the row: a row with buttons beside it is narrower, and its second column began elsewhere. */}
        <span className={cn('line-clamp-2 min-w-0 text-body font-medium wrap-anywhere @2xl:w-[38cqw] @2xl:shrink-0', tone === 'muted' && 'text-muted-foreground')}>
          {title}
        </span>
        {value && (
          <span className={cn('shrink-0 text-body tabular-nums @2xl:order-last', tone === 'danger' && 'text-destructive', tone === 'muted' && 'text-muted-foreground')}>
            {value}
          </span>
        )}
        {meta && (
          <span className={cn('col-span-2 line-clamp-2 min-w-0 text-caption wrap-anywhere @2xl:flex-1', tone === 'danger' ? 'text-destructive' : 'text-muted-foreground')}>
            {meta}
          </span>
        )}
      </span>
    </>
  )
  return (
    <li data-row={id} className="flex">
      {to ? <Link to={to} className={area}>{words}</Link>
        : onClick ? <button type="button" onClick={onClick} className={area}>{words}</button>
          : <div className={area}>{words}</div>}
      {actions && <div className="flex shrink-0 items-center gap-1 pr-2">{actions}</div>}
    </li>
  )
}
