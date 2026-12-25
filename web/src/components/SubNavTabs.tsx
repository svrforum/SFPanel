import { useEffect, type ReactNode } from 'react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { NavLink, matchPath, useLocation } from 'react-router-dom'
import { Check, ChevronDown } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { tabItem, tabItemOpen, tabStrip, tabThumb } from '@/components/ui/tab-strip'
import { useActiveThumb } from '@/hooks/useActiveThumb'
import { useScrollHint } from '@/hooks/useScrollHint'
import { useServerScope } from '@/hooks/useServerScope'
import type { NavFold, NavStripItem } from '@/lib/navigation'
import { cn } from '@/lib/utils'

/** What the registry gives a strip (lib/navigation); the label is an i18n key, translated here. */
export type SubNavItem = NavStripItem

const tabClass = (active: boolean) => cn(tabItem, active && tabItemOpen)

function foldName(fold: NavFold, t: TFunction): string {
  switch (fold) {
    case 'setup':
      return t('layout.tabs.setup')
    case 'vpn':
      return t('layout.tabs.vpn')
    case 'resources':
      return t('layout.tabs.resources')
  }
}

/**
 * The tab strip of a section whose tabs are addresses (Docker, Network,
 * Firewall, …): the strip every row of tabs shares (ui/tab-strip), with one
 * thumb that slides behind the open tab. It is one row, as wide as its tabs,
 * and scrolls sideways when a phone is narrower. `children` renders after the
 * tabs, for shells that append trailing actions to the strip. With a `label`
 * the strip is a navigation landmark of that name. A tab whose address begins
 * another tab's (the map's /map, before /map/rack) is lit at its own address
 * only. Items with a `fold` are pages used rarely enough to sit behind a menu
 * button; while one of them is open the button names it and is lit.
 */
export function SubNavTabs({ items, label, children }: { items: SubNavItem[]; label?: string; children?: ReactNode }) {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const { href } = useServerScope()
  const { list: row, thumb } = useActiveThumb<HTMLDivElement>('[aria-current="page"]')

  useScrollHint(row)

  // The strip hides its scrollbar, so a tab opened from a link or a bookmark
  // could sit cut off past the edge on a phone. Same as the cluster tabs.
  // Again when a slice of the typeface lands and widens the tabs before it,
  // until a finger is put on the strip: from then on it stays where it was left.
  useEffect(() => {
    const strip = row.current
    if (!strip) return
    const show = () => strip.querySelector<HTMLElement>('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    show()
    const letGo = () => document.fonts?.removeEventListener('loadingdone', show)
    document.fonts?.addEventListener('loadingdone', show)
    strip.addEventListener('pointerdown', letGo, { once: true })
    return () => {
      letGo()
      strip.removeEventListener('pointerdown', letGo)
    }
  }, [pathname, row])

  const end = (to: string) => items.some((other) => other.to.startsWith(to + '/'))

  const Row = label ? 'nav' : 'div'
  return (
    <Row ref={row} aria-label={label} className={cn(tabStrip, 'w-fit max-w-full overflow-x-auto no-scrollbar')}>
      <span ref={thumb} aria-hidden="true" data-tab-thumb className={tabThumb} />
      {items.map(({ to, icon: Icon, label: key, fold }) => {
        if (fold) {
          const folded = items.filter((item) => item.fold === fold)
          if (to !== folded[0].to) return null
          // NavLink's own rule, so the menu button is lit exactly when a link would be.
          const open = folded.find((item) => matchPath({ path: item.to, end: end(item.to) }, pathname))
          const name = foldName(fold, t)
          return (
            <DropdownMenu key={fold}>
              <DropdownMenuTrigger asChild>
                <button type="button" aria-current={open ? 'page' : undefined} className={tabClass(!!open)}>
                  {open ? t('layout.tabs.foldCurrent', { fold: name, tab: t(open.label) }) : name}
                  <ChevronDown aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
                </button>
              </DropdownMenuTrigger>
              {/* The open page's item says so by sight too (aria-current is NavLink's). */}
              <DropdownMenuContent align="start">
                {folded.map(({ to: itemTo, icon: ItemIcon, label: itemKey }) => (
                  <DropdownMenuItem key={itemTo} asChild className={itemTo === open?.to ? 'font-semibold text-foreground' : undefined}>
                    <NavLink to={href(itemTo)} end={end(itemTo)}>
                      <ItemIcon />
                      {t(itemKey)}
                      {itemTo === open?.to && <Check aria-hidden="true" className="ml-auto" />}
                    </NavLink>
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          )
        }
        return (
          <NavLink key={to} to={href(to)} end={end(to)} className={({ isActive }) => tabClass(isActive)}>
            {/* A desk's: on a phone the icons pushed one tab in five past the edge. */}
            <Icon className="hidden h-3.5 w-3.5 shrink-0 md:block" />
            {t(key)}
          </NavLink>
        )
      })}
      {children}
    </Row>
  )
}
