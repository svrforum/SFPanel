import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Menu } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useServerScope } from '@/hooks/useServerScope'
import { BOTTOM_NAV_ITEMS, isTerminalRoute, navOwner } from '@/lib/navigation'

interface BottomNavProps {
  onMorePress: () => void
}

// A tab gives under the finger: its icon dips and comes back. The row itself
// does not move, so the labels stay where the thumb expects them.
const tab = 'group relative flex h-full flex-1 flex-col items-center justify-center gap-0.5 text-micro outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring'
const icon = 'h-[22px] w-[22px] transition-[scale] duration-200 ease-standard motion-safe:group-active:scale-[0.84] motion-safe:group-active:duration-100'

export default function BottomNav({ onMorePress }: BottomNavProps) {
  const { t } = useTranslation()
  const location = useLocation()
  const { href } = useServerScope()

  // The terminal pages have their own mobile key bar — hide the bottom nav
  // there rather than stacking the two.
  if (isTerminalRoute(location.pathname)) return null

  // The entry a page belongs to, tabs at their own addresses included:
  // /appstore lights Docker — as in the sidebar and More.
  const owner = navOwner(location.pathname)
  const slots = BOTTOM_NAV_ITEMS.length + 1
  const tabOpen = BOTTOM_NAV_ITEMS.findIndex((entry) => owner?.entry === entry)
  // A page of the drawer's is under More; an address no entry claims under none.
  const inMore = owner !== null && tabOpen < 0
  const open = inMore ? BOTTOM_NAV_ITEMS.length : tabOpen

  // The home-indicator inset pads the bar, under its 56px row: inside the row
  // it left an iPhone 22px for each icon and its label, and the icons shrank.
  return (
    <nav className="fixed bottom-0 left-0 right-0 z-50 border-t border-border bg-card pb-safe md:hidden">
      <div className="relative flex items-center justify-around h-14">
        {/* The open tab has a bar over its icon and a heavier label, not only
            a colour: blue and grey differ by 1.2:1 in lightness. One bar, which
            slides to the tab opened, More for a page of the drawer's. */}
        <span
          aria-hidden="true"
          data-tab-bar
          className={cn(
            'pointer-events-none absolute left-0 top-0 flex justify-center ease-standard motion-safe:transition-[translate,opacity] motion-safe:duration-[240ms]',
            open < 0 && 'opacity-0',
          )}
          style={{ width: `${100 / slots}%`, translate: `${Math.max(open, 0) * 100}% 0` }}
        >
          <span className="h-0.5 w-8 rounded-full bg-primary" />
        </span>
        {BOTTOM_NAV_ITEMS.map((entry) => {
          const current = owner?.entry === entry
          return (
            <Link
              key={entry.to}
              to={href(entry.to)}
              aria-current={current ? 'page' : undefined}
              className={cn(tab, current ? 'font-bold text-primary' : 'font-medium text-muted-foreground')}
            >
              <entry.icon strokeWidth={current ? 2.3 : 2} className={icon} />
              <span>{t(entry.mobileLabelKey ?? entry.labelKey)}</span>
            </Link>
          )
        })}
        <button
          onClick={onMorePress}
          aria-label={t('layout.mobileNav.more')}
          aria-current={inMore || undefined}
          className={cn(tab, inMore ? 'font-bold text-primary' : 'font-medium text-muted-foreground')}
        >
          <Menu strokeWidth={inMore ? 2.3 : 2} className={icon} />
          <span>{t('layout.mobileNav.more')}</span>
        </button>
      </div>
    </nav>
  )
}
