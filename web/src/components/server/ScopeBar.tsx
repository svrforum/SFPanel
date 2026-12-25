import type { ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, ChevronDown } from 'lucide-react'
import { ServerSwitcher } from '@/components/server/ServerSwitcher'
import { useServerScope } from '@/hooks/useServerScope'
import { serversOff } from '@/lib/clusterNodes'
import { HOME } from '@/lib/landing'
import { isTerminalRoute } from '@/lib/navigation'
import { scopeKind } from '@/lib/serverScope'
import { cn } from '@/lib/utils'

/**
 * One line above a page in a cluster, where the menu does not say it: what the
 * page acts on. The server it names, as the button that picks another; all
 * servers, with how many do not answer when some do not; or where a setting
 * is saved. With the menu open beside the page (menuOpen, from md up) its head
 * names the server and its open group says the rest, and only settings keep
 * their line. A server the address or the store named that the cluster does
 * not have is said to be unknown at every width, so the server shown in its
 * place never changes without a word. Drawn in the Android app too. Not on
 * the terminal, whose rows it would take, nor on the first screen, whose own
 * first line says how the servers are, nor on a single server, which has
 * nothing to tell apart. Sticky only where a window has the room.
 */
export function ScopeBar({ menuOpen }: { menuOpen: boolean }) {
  const { t } = useTranslation()
  const { pathname, search } = useLocation()
  const { clusterEnabled, nodes, currentName, missing } = useServerScope()
  const kind = scopeKind(pathname, search)
  if (clusterEnabled !== true || isTerminalRoute(pathname) || pathname === HOME || kind === null) return null
  const saidByMenu = menuOpen && (kind === 'server' || kind === 'fleet')

  let scope: ReactNode
  if (kind === 'server') {
    scope = (
      <ServerSwitcher>
        <button
          type="button"
          className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-full bg-card px-3 py-1 font-semibold text-foreground transition-[scale,background-color] duration-150 ease-out outline-none hover:bg-card/70 focus-visible:ring-2 focus-visible:ring-ring motion-safe:active:scale-[0.96]"
        >
          <span className="truncate">{t('layout.scope.server', { name: currentName })}</span>
          <ChevronDown aria-hidden="true" className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        </button>
      </ServerSwitcher>
    )
  } else if (kind === 'fleet') {
    const off = serversOff(nodes)
    scope = off > 0
      ? <Link to="/cluster/nodes?status=offline" className="rounded-md outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{t('layout.groups.fleet')} · <span className="font-medium text-destructive">{t('layout.server.offline', { count: off })}</span></Link>
      : <p>{t('layout.groups.fleet')}</p>
  } else {
    scope = (
      <p>
        {kind === 'savedFleet'
          ? t('layout.scope.savedFleet')
          : kind === 'savedBrowser'
            ? t('layout.scope.savedBrowser')
            : kind === 'savedMixed'
              ? t('layout.scope.savedMixed', { name: currentName })
              : t('layout.scope.savedServer', { name: currentName })}
      </p>
    )
  }

  // Edge to edge across the view's padding (Layout's <main>: px-5 py-4, md:p-8).
  // A sticky box sticks inside its scroller's padding, so top is that padding
  // taken back: top-0 would hold it 2rem down, over the page's first line.
  // Above whatever a page lifts over its own neighbours (z-10, z-20), below
  // dialogs, menus and what floats in the corner (z-40 and up).
  return (
    <div
      data-scope-bar
      // Kept for the notice, which a screen reader hears only from a region that was there before it.
      className={cn('z-30 -mx-5 -mt-4 mb-2 flex min-h-12 flex-wrap items-center gap-x-3 gap-y-1 bg-background px-5 py-1.5 text-caption text-muted-foreground', saidByMenu && !missing ? 'md:sr-only' : 'md:sticky md:-top-8 md:-mx-8 md:-mt-8 md:mb-4 md:px-8')}
    >
      <div className={cn('flex min-w-0 max-w-full', saidByMenu && 'md:hidden')}>{scope}</div>
      {/* Always in place, empty until needed: a screen reader hears a notice
          only from a region that was there before it. */}
      <p role="status" className="flex min-w-0 items-center gap-1.5 font-medium text-warning">
        {missing && (
          <>
            <AlertTriangle aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{`${t('layout.scope.notFound')} · ${missing.name}`}</span>
          </>
        )}
      </p>
    </div>
  )
}
