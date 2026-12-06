import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

interface PageHeaderProps {
  /** The page's name: the one level-1 heading on the page. */
  title: ReactNode
  /** One line under the name: what the page is for, or what it covers now. */
  subtitle?: ReactNode
  /** What the page can do, beside the name; under it when there is no room beside. */
  children?: ReactNode
  className?: string
}

/**
 * The head of a page, the same on every page: the name at the top step of
 * the type scale, a quieter line under it, and the page's own actions on the
 * right. A page that writes its heading by hand drifts from the others one
 * size and one margin at a time.
 */
export function PageHeader({ title, subtitle, children, className }: PageHeaderProps) {
  return (
    <header className={cn('flex flex-wrap items-start justify-between gap-x-3 gap-y-2', className)}>
      <div className="min-w-0">
        <h1 className="text-display font-bold tracking-tight text-balance">{title}</h1>
        {subtitle && <div className="mt-1 break-words text-body text-muted-foreground">{subtitle}</div>}
      </div>
      {children && <div className="flex shrink-0 flex-wrap items-center gap-2">{children}</div>}
    </header>
  )
}
