import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { StatusPill } from '@/components/StatusPill'
import { cn } from '@/lib/utils'

/** One file system: where it is mounted and how full it is, a bar, and the rest in small. The same line at every width. */
export function FilesystemLine({ name, to, percent, percentClass, fill, state, meta, action, menu }: {
  name: string
  to?: string
  percent?: number
  percentClass?: string
  fill?: string
  /** What is wrong with it, in place of a number nobody has. */
  state?: string
  meta: (string | false | undefined)[]
  action?: ReactNode
  menu?: ReactNode
}) {
  const words = (
    <>
      <span className="flex items-center justify-between gap-3">
        <span className="min-w-0 text-body font-semibold wrap-anywhere">{name}</span>
        {state ? <StatusPill tone="destructive" className="shrink-0">{state}</StatusPill>
          : percent !== undefined && <span className={cn('shrink-0 text-body font-semibold tabular-nums', percentClass)}>{percent.toFixed(0)}%</span>}
      </span>
      {percent !== undefined && (
        <span className="mt-1.5 block h-1.5 overflow-hidden rounded-full bg-secondary" aria-hidden="true">
          <span className="block h-full rounded-full" style={{ width: `${Math.min(percent, 100)}%`, backgroundColor: fill }} />
        </span>
      )}
      <span className="mt-1.5 block text-caption text-muted-foreground wrap-anywhere">{meta.filter(Boolean).join(' · ')}</span>
    </>
  )
  return (
    <li className="flex flex-wrap items-center gap-x-2">
      {to
        ? <Link to={to} className="block min-w-0 flex-1 px-4 py-3 outline-none transition-colors hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">{words}</Link>
        : <div className="min-w-0 flex-1 px-4 py-3">{words}</div>}
      {(action || menu) && <div className="flex shrink-0 items-center gap-1 pr-2">{action}{menu}</div>}
    </li>
  )
}
