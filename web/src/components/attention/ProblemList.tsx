import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CircleAlert, TriangleAlert, X } from 'lucide-react'
import { MetaLine } from '@/components/MetaLine'
import { Button } from '@/components/ui/button'
import { buttonVariants } from '@/components/ui/button-variants'
import { useIsMobile } from '@/hooks/useIsMobile'
import { useListMotion } from '@/hooks/useListMotion'
import { useRowFocus } from '@/hooks/useRowFocus'
import { linePath, problemText, SHOWN_NARROW, SHOWN_WIDE, whereText, type ItemLine } from '@/lib/attention'
import { agoText } from '@/lib/relativeTime'
import { cn } from '@/lib/utils'

/** The stylesheet's `sm`, in px. */
const SM = 640

/** How bad it is, by shape as well as colour. Decorative: the words say what is wrong. */
function LevelMark({ level }: { level: ItemLine['item']['level'] }) {
  return level === 'notice'
    ? <TriangleAlert aria-hidden="true" className="size-5 shrink-0 text-warning" />
    : <CircleAlert aria-hidden="true" className="size-5 shrink-0 text-destructive" />
}

/**
 * What needs the operator, worst first: each line is the link to where it is
 * looked at, with the button beside it that puts it aside. A stack with ten
 * broken containers must not push the sessions off a phone's first screen, so
 * the lines past the first few are folded. The page's own first line says how
 * many there are, so the list is named for a screen reader only.
 */
export function ProblemList({ lines, now, showServer, onDismiss }: {
  lines: ItemLine[]
  now: number
  /** Name the server of each: on a page about several. */
  showServer: boolean
  onDismiss: (line: ItemLine) => void
}) {
  const { t, i18n } = useTranslation()
  const [all, setAll] = useState(false)
  const limit = useIsMobile(SM) ? SHOWN_NARROW : SHOWN_WIDE
  const shown = all ? lines : lines.slice(0, limit)
  const list = useListMotion<HTMLUListElement>(shown.map((l) => l.key).join(' '))
  const keepFocus = useRowFocus()
  if (lines.length === 0) return null

  return (
    <section aria-label={t('home.list.title')} className="overflow-hidden rounded-2xl bg-card">
      <ul ref={list} className="divide-y divide-border">
        {shown.map((line) => {
          const { title, detail } = problemText(line.item, line.now, t)
          const where = whereText(line, showServer)
          return (
            <li key={line.key} data-row={line.key} className="flex items-center">
              <Link
                to={linePath(line)}
                className="flex min-h-16 min-w-0 flex-1 items-center gap-3 py-2.5 pl-4 transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
              >
                <LevelMark level={line.item.level} />
                <span className="min-w-0 flex-1">
                  <span className="block text-body font-semibold">{title}</span>
                  <span className="block break-words text-caption text-muted-foreground"><MetaLine facts={[...where, agoText(line.began, i18n.language, now), detail]} /></span>
                </span>
                {/* Looks like the button beside it and is a part of the link: a phone has no room for it, and needs none. */}
                <span aria-hidden="true" className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'max-sm:hidden')}>{t('home.list.view')}</span>
              </Link>
              <Button
                variant="ghost"
                size="sm"
                data-act="dismiss"
                aria-label={`${t('home.list.dismiss')}: ${[title, ...where].join(' · ')}`}
                className="mx-1 text-muted-foreground max-sm:size-11 max-sm:p-0 sm:mr-3"
                onClick={(e) => {
                  keepFocus(e.currentTarget)
                  onDismiss(line)
                }}
              >
                <X aria-hidden="true" className="sm:hidden" />
                <span className="max-sm:hidden">{t('home.list.dismiss')}</span>
              </Button>
            </li>
          )
        })}
      </ul>
      {lines.length > limit && (
        <button
          type="button"
          aria-expanded={all}
          onClick={() => setAll(!all)}
          className="min-h-11 w-full border-t border-border px-4 text-body font-medium text-primary transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        >
          {all ? t('home.list.fewer') : t('home.list.more', { count: lines.length - limit })}
        </button>
      )}
    </section>
  )
}
