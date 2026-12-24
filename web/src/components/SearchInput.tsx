import type { ComponentProps, ReactNode } from 'react'
import { Search } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

/**
 * The box that filters a list: filled, with the glass in it, where a form's
 * field is outlined. `className` lays out the box; `children` go over its end
 * (a clear button, a spinner).
 */
export function SearchInput({ className, children, ...input }: ComponentProps<typeof Input> & { children?: ReactNode }) {
  return (
    <div className={cn('relative', className)}>
      <Search aria-hidden="true" className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
      <Input {...input} className={cn('rounded-xl border-0 bg-secondary/50 pl-9 text-base md:text-body', children && 'pr-9')} />
      {children}
    </div>
  )
}
