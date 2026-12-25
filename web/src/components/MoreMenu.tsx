import { useEffect, useId, useState } from 'react'
import { Link, useNavigate, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Drawer } from 'vaul'
import { ChevronDown, LogOut } from 'lucide-react'
import { GoTo } from '@/components/GoTo'
import { NodeStatusMark } from '@/components/cluster/NodeStatusMark'
import { ServerList } from '@/components/server/ServerList'
import { serverRole } from '@/components/server/serverRole'
import { useServerScope } from '@/hooks/useServerScope'
import { BOTTOM_NAV_ITEMS, isTerminalRoute, moreMenu, navOwner, settingsEntry, type NavEntry } from '@/lib/navigation'
import { cn } from '@/lib/utils'
import { api } from '@/lib/api'

interface MoreMenuProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Opened from the terminal, which hides the bottom bar: its other tabs lead the drawer. */
  fromTerminal?: boolean
}

/**
 * The phone's menu beyond the bottom bar, all of it in sight at once: the
 * drawer is the fold. In a cluster: the server the pages act on, which opens
 * the list to pick another in place; the pages for that server, which its
 * button has just named; the pages about all servers under theirs. Then
 * settings, which belongs to neither, beside logging out. On a single server
 * there is no other to tell its pages from: they share one grid.
 */
export default function MoreMenu({ open, onOpenChange, fromTerminal }: MoreMenuProps) {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const { t } = useTranslation()
  const { clusterEnabled, current, currentName, switchTo, reloadNodes, href } = useServerScope()
  const cluster = clusterEnabled === true
  const [listOpen, setListOpen] = useState(false)
  const idBase = useId()
  const owner = navOwner(pathname)

  // The list shows who is in the cluster now: asked for again on every open.
  useEffect(() => {
    if (open) reloadNodes()
  }, [open, reloadNodes])

  const close = () => onOpenChange(false)

  // A pick on a page about all servers opens the server's dashboard: More
  // closes onto it. Elsewhere the page stays, and More with it.
  const pick = (id: string) => {
    if (switchTo(id)) close()
    setListOpen(false)
  }

  const handleLogout = () => {
    void api.logout()
    close()
    navigate('/login')
  }

  const tile = (entry: NavEntry) => {
    // The entry a page belongs to, tabs included: /processes lights System.
    // Marked by a bar and a heavier label as well as the tint (the colours
    // alone differ by 1.2:1 in lightness).
    const active = owner?.entry.to === entry.to
    return (
      <Link
        key={entry.to}
        to={href(entry.to)}
        onClick={close}
        aria-current={active ? 'page' : undefined}
        className={cn(
          'flex flex-col items-center gap-1.5 rounded-xl py-3 px-1 transition-[scale,background-color,color] duration-150 ease-out motion-safe:active:scale-[0.96] outline-none focus-visible:ring-2 focus-visible:ring-ring',
          active ? 'bg-primary/10 text-primary' : 'text-muted-foreground active:bg-secondary',
        )}
      >
        <entry.icon aria-hidden="true" strokeWidth={active ? 2.3 : 2} className="h-5 w-5" />
        <span className={cn('text-caption leading-tight text-center', active ? 'font-bold' : 'font-medium')}>
          {/* A bottom-bar tab by the bar's own name. */}
          {t(entry.mobileLabelKey ?? entry.labelKey)}
        </span>
        {active && <span aria-hidden="true" className="h-0.5 w-5 rounded-full bg-primary" />}
      </Link>
    )
  }
  const grid = (entries: NavEntry[]) => <div className="grid grid-cols-4 gap-2 py-2">{entries.map(tile)}</div>

  const pages = moreMenu(cluster)
  const inSettings = owner?.entry.to === settingsEntry.to
  const lastRow = 'flex min-h-12 flex-1 items-center justify-center gap-2 rounded-xl px-3 text-sm outline-none transition-colors active:bg-secondary focus-visible:ring-2 focus-visible:ring-ring'

  const role = serverRole(current, t)
  const state = current ? t(`cluster.status.${current.status}`, { defaultValue: current.status }) : ''
  const listId = `${idBase}-servers`

  return (
    <Drawer.Root open={open} onOpenChange={onOpenChange}>
      <Drawer.Portal>
        <Drawer.Overlay className="fixed inset-0 bg-black/40 z-50" />
        <Drawer.Content aria-describedby={undefined} className="fixed bottom-0 left-0 right-0 z-50 bg-card rounded-t-3xl outline-none">
          <div className="mx-auto mt-2.5 mb-2 h-1 w-10 rounded-full bg-muted-foreground/30" />
          <Drawer.Title className="sr-only">{t('layout.mobileNav.more')}</Drawer.Title>

          {/* What is typed replaces the tiles: one sheet, whose field stays where it was. */}
          <div className="flex flex-col px-4 pb-safe has-[[role=listbox]]:h-[calc(var(--app-h,100dvh)*0.85)]" style={{ maxHeight: 'calc(var(--app-h, 100dvh) * 0.85)' }}>
            <GoTo onGo={close} className="flex-1">
            <div className="mt-2 min-h-0 overflow-y-auto overscroll-contain">
            {cluster && (
              <div className="pb-2 mb-2 border-b border-border">
                <button
                  type="button"
                  onClick={() => setListOpen((o) => !o)}
                  aria-expanded={listOpen}
                  aria-controls={listOpen ? listId : undefined}
                  className="flex items-center gap-2 w-full px-3 py-3 rounded-xl bg-muted text-left transition-colors active:bg-secondary outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <NodeStatusMark status={current?.status ?? ''} />
                  <span className="truncate text-sm font-bold">{currentName}</span>
                  {/* Online is the usual case: said to a screen reader only. */}
                  {state && (
                    <span className={current?.status === 'online' ? 'sr-only' : 'shrink-0 text-caption text-muted-foreground'}>{state}</span>
                  )}
                  {role && <span className="shrink-0 text-caption text-muted-foreground">· {role}</span>}
                  <ChevronDown aria-hidden="true" className={cn('h-3.5 w-3.5 text-muted-foreground ml-auto shrink-0 transition-transform', listOpen && 'rotate-180')} />
                </button>
                {listOpen && (
                  <div id={listId} className="mt-1 flex flex-col rounded-xl bg-secondary/30">
                    <ServerList onPick={pick} />
                  </div>
                )}
              </div>
            )}

            {/* The bottom bar's other tabs, which the terminal hides. */}
            {fromTerminal && (
              <div className="border-b border-border">
                {grid(BOTTOM_NAV_ITEMS.filter((e) => !isTerminalRoute(e.to)))}
              </div>
            )}

            <section aria-label={currentName || undefined}>{grid(pages.server)}</section>
            {pages.fleet.length > 0 && (
              <section aria-labelledby={`${idBase}-fleet`} className="pt-1">
                <h3 id={`${idBase}-fleet`} className="truncate px-1 text-caption font-semibold text-muted-foreground">{t('layout.groups.fleet')}</h3>
                {grid(pages.fleet)}
              </section>
            )}

            <div className="mt-1 flex gap-2 border-t border-border py-2">
              <Link to={href(settingsEntry.to)} onClick={close} aria-current={inSettings ? 'page' : undefined}
                className={cn(lastRow, inSettings ? 'bg-primary/10 font-bold text-primary' : 'font-medium')}>
                <settingsEntry.icon aria-hidden="true" className="h-5 w-5" />
                {t(settingsEntry.labelKey)}
              </Link>
              <button type="button" onClick={handleLogout} className={cn(lastRow, 'font-medium text-destructive')}>
                <LogOut aria-hidden="true" className="h-5 w-5" />
                {t('layout.logout')}
              </button>
            </div>
            </div>
            </GoTo>
          </div>
        </Drawer.Content>
      </Drawer.Portal>
    </Drawer.Root>
  )
}
