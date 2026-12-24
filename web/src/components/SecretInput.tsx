import { useState, type ComponentProps } from 'react'
import { Eye, EyeOff } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Input } from '@/components/ui/input'

/**
 * A secret typed in: masked unless the operator asks to see it. It is another
 * system's, so it is marked new-password: browsers ignore off on a password
 * field, and would fill in, or offer to save, the panel's own login here.
 */
export function SecretInput({ showLabel, hideLabel, className, ...props }: Omit<ComponentProps<typeof Input>, 'type'> & {
  showLabel: string
  hideLabel: string
}) {
  const [visible, setVisible] = useState(false)
  return (
    <div className="relative">
      <Input
        autoComplete="new-password"
        autoCapitalize="none"
        spellCheck={false}
        {...props}
        type={visible ? 'text' : 'password'}
        className={cn('pr-10', className)}
      />
      <button
        type="button"
        onClick={() => setVisible((v) => !v)}
        className="absolute right-1 top-1/2 -translate-y-1/2 inline-flex size-7 items-center justify-center text-muted-foreground rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
        aria-label={visible ? hideLabel : showLabel}
      >
        {visible ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
      </button>
    </div>
  )
}
