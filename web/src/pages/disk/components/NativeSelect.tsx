import type { SelectHTMLAttributes } from 'react'
import { cn } from '@/lib/utils'

/**
 * Native <select> styled to match the panel inputs — single source for the
 * style string previously copy-pasted across the disk dialogs and toolbars.
 */
export function NativeSelect({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={cn(
        'flex h-9 rounded-lg border border-input bg-card dark:bg-input/30 px-3 py-1 text-base md:text-body transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
        className,
      )}
      {...props}
    />
  )
}
