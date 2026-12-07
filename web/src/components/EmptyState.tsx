import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

/**
 * What a list shows when it has nothing in it: one sentence and, where the
 * screen has an obvious next step, the one button that takes it.
 */
export function EmptyState({ children, action, className }: { children: ReactNode; action?: ReactNode; className?: string }) {
  return (
    <div data-empty className={cn('flex flex-col items-center gap-3 px-5 py-10 text-center', className)}>
      <p className="text-body text-muted-foreground">{children}</p>
      {action}
    </div>
  )
}
