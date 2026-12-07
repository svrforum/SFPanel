import { useTranslation } from 'react-i18next'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

/**
 * What a screen shows while its first answer is on the way: grey blocks in the
 * shape of what is coming, so the page does not jump when it arrives. A spinner
 * belongs inside the button that started something, not in place of a page.
 *
 * - rows:  a list or a table in one card
 * - cards: a grid of tiles
 * - form:  a settings card of labelled fields
 * - lines: a few lines of text inside something that already has its own frame
 *
 * The block is one status region that says "loading" to a screen reader; the
 * grey shapes themselves are hidden from it.
 */
export type LoadingShape = 'rows' | 'cards' | 'form' | 'lines'

export function LoadingBlock({
  shape = 'rows',
  count,
  className,
}: {
  shape?: LoadingShape
  count?: number
  className?: string
}) {
  const { t } = useTranslation()
  const n = count ?? DEFAULT_COUNT[shape]
  const items = Array.from({ length: n })
  return (
    <div role="status" data-loading={shape} className={cn(FRAME[shape], className)}>
      <span className="sr-only">{t('common.loading')}</span>
      {shape === 'rows' && items.map((_, i) => (
        <Skeleton key={i} aria-hidden="true" className="h-10 w-full rounded-xl" />
      ))}
      {shape === 'cards' && items.map((_, i) => (
        <div key={i} aria-hidden="true" className="bg-card rounded-2xl p-4 space-y-3">
          <div className="flex items-center gap-3">
            <Skeleton className="h-10 w-10 rounded-xl shrink-0" />
            <div className="min-w-0 flex-1 space-y-2">
              <Skeleton className="h-4 w-2/3" />
              <Skeleton className="h-3 w-1/3" />
            </div>
          </div>
          <Skeleton className="h-3 w-full" />
          <Skeleton className="h-3 w-4/5" />
        </div>
      ))}
      {shape === 'form' && items.map((_, i) => (
        <div key={i} aria-hidden="true" className="space-y-2">
          <Skeleton className="h-3 w-24" />
          <Skeleton className="h-10 w-full rounded-xl" />
        </div>
      ))}
      {shape === 'lines' && items.map((_, i) => (
        <Skeleton key={i} aria-hidden="true" className={cn('h-4', LINE_WIDTH[i % LINE_WIDTH.length])} />
      ))}
    </div>
  )
}

const DEFAULT_COUNT: Record<LoadingShape, number> = { rows: 6, cards: 6, form: 4, lines: 3 }

const FRAME: Record<LoadingShape, string> = {
  rows: 'bg-card rounded-2xl p-3 space-y-2',
  cards: 'grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3',
  form: 'bg-card rounded-2xl p-4 space-y-4',
  lines: 'space-y-2 py-2',
}

const LINE_WIDTH = ['w-full', 'w-4/5', 'w-2/3']
