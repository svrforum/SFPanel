import { Check, Copy } from 'lucide-react'
import { cn } from '@/lib/utils'

/**
 * The copy icon that turns into a tick and back. Both glyphs stay in the DOM
 * and trade places — the one leaving shrinks and blurs out as the other comes
 * in — so the change reads as one icon changing, not two swapping. The global
 * reduced-motion rule makes it an instant swap.
 */
export function CopyIcon({ copied, className }: { copied: boolean; className?: string }) {
  return (
    <span aria-hidden="true" data-copied={copied || undefined} className={cn('relative inline-grid h-4 w-4 shrink-0 place-items-center', className)}>
      <Copy className={cn(GLYPH, copied ? GONE : HERE)} />
      <Check className={cn(GLYPH, 'text-success', copied ? HERE : GONE)} />
    </span>
  )
}

const GLYPH = 'col-start-1 row-start-1 h-full w-full transition-[opacity,scale,filter] duration-300 ease-standard'
const HERE = 'opacity-100 scale-100 blur-none'
const GONE = 'opacity-0 scale-25 blur-xs'
