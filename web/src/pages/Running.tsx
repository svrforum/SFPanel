import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { Link, Navigate, useLocation } from 'react-router-dom'
import { LayoutGrid, Workflow } from 'lucide-react'
import { ListLoadState, StaleListNote } from '@/components/ListLoadState'
import { PageActions } from '@/components/PageActions'
import { SearchField } from '@/components/SearchField'
import { Button } from '@/components/ui/button'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { PHONE, useMediaQuery } from '@/hooks/useMediaQuery'
import { useServerScope } from '@/hooks/useServerScope'
import { useVisibleInterval } from '@/hooks/useVisibleInterval'
import { filterContents, filterGuests } from '@/lib/running'
import { cn } from '@/lib/utils'
import { NodeBody, NodeSection } from './running/NodeSection'
import type { HeadingLevel } from './running/Heading'
import { nodeSectionId, type Scope } from './running/targets'
import { useClusterBoard, useFolded, useMovedView, useNodeBoard, useRunningView, type BoardModel, type BoardSection, type RunningView } from './running/useRunningBoard'

// The canvas and its library are fetched only once the canvas is chosen.
import { CANVAS_AREA } from './running/canvasArea'

const RunningCanvas = lazy(() => import('./running/canvas/RunningCanvas'))

const REFRESH_MS = 15_000

// The running board: what runs, on every server of the cluster
// (/cluster/running) or on the one there is (/running). What needs looking at
// is Home's to say. It reads and links; it starts and stops nothing.
export default function Running({ scope = 'node' }: { scope?: 'node' | 'cluster' }) {
  // A network or rack view kept from before is the map's now: sent there
  // before the board asks anything. The map, once open, makes it the board.
  const moved = useMovedView()
  if (moved) return <Navigate to={moved} replace />
  return scope === 'cluster' ? <ClusterRunning /> : <OneServer />
}

/** In a cluster a server's own board is its section of the whole one, opened there. */
function OneServer() {
  const { clusterEnabled, currentId } = useServerScope()
  if (clusterEnabled === null) return null
  if (!clusterEnabled) return <NodeRunning />
  return <Navigate to={{ pathname: '/cluster/running', hash: currentId && nodeSectionId(currentId) }} replace />
}

/** The search above the board and above the canvas. */
function BoardSearch({ query, onQuery }: { query: string; onQuery: (query: string) => void }) {
  const { t } = useTranslation()
  return (
    <SearchField
      className="sm:max-w-sm"
      label={t('running.search.label')}
      placeholder={t('running.search.placeholder')}
      value={query}
      onChange={onQuery}
    />
  )
}

function NoMatch({ query, onClear }: { query: string; onClear: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="rounded-2xl bg-card p-4 text-center">
      <p className="break-words text-body">{t('running.search.noMatch', { query: query.trim() })}</p>
      <Button variant="outline" size="sm" className="mt-2" onClick={onClear}>{t('common.clearSearch')}</Button>
    </div>
  )
}

/** Whether a node has anything a search can look through: stacks or guests it has listed. */
const searchable = (s: BoardSection) => !!s.node.contents || s.guests?.load.phase === 'ready'

/** The tiles a query leaves of what one node runs, its guests included. */
function tileCount(s: BoardSection, query: string): number {
  const shown = s.node.contents ? filterContents(s.node.contents, query) : { stacks: [], standalone: [] }
  const guests = s.guests?.load.phase === 'ready' ? filterGuests(s.guests.guests, query).length : 0
  return shown.stacks.length + shown.standalone.length + guests
}

/** The tiles a query leaves on every loaded node together. */
function matches(board: BoardModel, query: string): number {
  return board.sections.reduce((sum, s) => sum + tileCount(s, query), 0)
}

/**
 * The view, and how to change it: a phone has the board only. Six servers on
 * its canvas are letters 3px high. What was chosen at a desk is kept for it.
 */
function useView(phone: boolean): [RunningView, ((view: RunningView) => void) | null] {
  const [view, setView] = useRunningView()
  return phone ? ['board', null] : [view, setView]
}

/** The page's menu: the view it is not in now. */
function ViewAction({ view, onView }: { view: RunningView; onView: ((view: RunningView) => void) | null }) {
  const { t } = useTranslation()
  if (!onView) return null
  return (
    <PageActions
      menu={view === 'board' ? (
        <DropdownMenuItem onSelect={() => onView('canvas')}><Workflow />{t('running.view.showCanvas')}</DropdownMenuItem>
      ) : (
        <DropdownMenuItem onSelect={() => onView('board')}><LayoutGrid />{t('running.view.showBoard')}</DropdownMenuItem>
      )}
    />
  )
}

/** The canvas, once its chunk has arrived; until then, a line that says it is coming. */
function Canvas({ sections, scope, query, storageKey, level }: {
  sections: BoardSection[]
  scope: Scope
  query: string
  storageKey: string
  level: HeadingLevel
}) {
  const { t } = useTranslation()
  return (
    <Suspense fallback={(
      <div className={cn(CANVAS_AREA, 'flex items-center justify-center rounded-2xl bg-card')}>
        <p role="status" className="text-body text-muted-foreground">{t('running.canvas.loading')}</p>
      </div>
    )}
    >
      {/* A new key is a new place to read the moved boxes from. */}
      <RunningCanvas key={storageKey} sections={sections} scope={scope} query={query} storageKey={storageKey} level={level} />
    </Suspense>
  )
}

/**
 * The page's column. The board reads best at a column's width; the canvas is
 * fitted to its area, so it takes all the width there is — every pixel it is
 * given is a larger letter.
 */
function Frame({ wide, children }: { wide?: boolean; children: ReactNode }) {
  return <div className={cn('space-y-4', !wide && 'max-w-[1400px]')}>{children}</div>
}

function ClusterRunning() {
  const { t } = useTranslation()
  const { state, refresh } = useClusterBoard()
  const [query, setQuery] = useState('')
  const [folded, fold] = useFolded()
  // Folded or open for this visit only: a section a link led to, and one
  // folded while a search had it open.
  const [passing, setPassing] = useState<Record<string, boolean>>({})
  const phone = useMediaQuery(PHONE)
  const [view, setView] = useView(phone)
  useVisibleInterval(refresh, REFRESH_MS)
  const search = (next: string) => { setQuery(next); setPassing({}) }

  // A guest that is one of the nodes leads to that node's section; a search
  // that hides the section is cleared first, so the link always arrives.
  const reveal = useCallback((nodeId: string) => {
    flushSync(() => {
      if (!document.getElementById(nodeSectionId(nodeId))) setQuery('')
      setPassing((prev) => ({ ...prev, [nodeId]: false }))
    })
    const section = document.getElementById(nodeSectionId(nodeId))
    if (!section) return
    section.scrollIntoView({ block: 'start' })
    section.querySelector<HTMLElement>('[data-node-toggle]')?.focus({ preventScroll: true })
  }, [])
  // The section the address names, once it is there: a server's own board leads here.
  const { hash, key } = useLocation()
  const arrived = useRef('')
  const ready = state.phase === 'ready' && view === 'board'
  useEffect(() => {
    if (!ready || !hash || arrived.current === key) return
    arrived.current = key
    const id = decodeURIComponent(hash.slice(1 + nodeSectionId('').length))
    // Not inside the effect: reveal draws the page again before it scrolls.
    queueMicrotask(() => reveal(id))
  }, [ready, hash, key, reveal])

  if (state.phase === 'standalone') {
    return (
      <Frame>
        <div className="rounded-2xl bg-card p-4 text-body">
          <p>{t('running.notCluster.body')}</p>
          <Link to="/running" className="mt-1 inline-flex min-h-11 items-center font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
            {t('running.notCluster.link')}
          </Link>
        </div>
      </Frame>
    )
  }
  if (state.phase !== 'ready') {
    return (
      <Frame>
        <ListLoadState loading={state.phase === 'loading'} error={state.phase === 'error' ? state.error : null} errorTitle={t('running.overviewError')} onRetry={refresh} skeletonCount={3} />
      </Frame>
    )
  }

  const { board } = state
  const searching = query.trim() !== ''
  // "Nothing matches" only when there was something to search: nodes that
  // failed or were not asked say so in their own sections.
  const noMatch = searching && board.sections.some(searchable) && matches(board, query) === 0
  if (view === 'canvas') {
    return (
      <Frame wide>
        <ViewAction view={view} onView={setView} />
        <StaleListNote resource={board.header} />
        <BoardSearch query={query} onQuery={search} />
        {noMatch && <NoMatch query={query} onClear={() => search('')} />}
        <Canvas sections={board.sections} scope="cluster" query={query} storageKey="sfpanel-running-canvas:cluster" level={2} />
      </Frame>
    )
  }
  return (
    <Frame>
      <ViewAction view={view} onView={setView} />
      <StaleListNote resource={board.header} />
      <BoardSearch query={query} onQuery={search} />
      {noMatch && <NoMatch query={query} onClear={() => search('')} />}
      {board.sections
        // A search keeps only the loaded nodes it found something on; one that
        // could not be searched, or whose guests could not be, still shows why.
        .filter((s) => !searching || !s.node.contents || s.guests?.load.phase === 'error' || tileCount(s, query) > 0)
        .map((s) => {
          const id = s.node.id
          // A phone's first screen is the names of the servers; a search opens what it found.
          const shut = passing[id] ?? (searching ? false : folded[id] ?? phone)
          return (
            <NodeSection
              key={id}
              section={s}
              folded={shut}
              onToggle={() => {
                setPassing((prev) => ({ ...prev, [id]: !shut }))
                if (!searching) fold(id, !shut)
              }}
              query={query}
              onReveal={reveal}
            />
          )
        })}
    </Frame>
  )
}

function NodeRunning() {
  const { board, metrics, refresh } = useNodeBoard()
  const [query, setQuery] = useState('')
  const [view, setView] = useView(useMediaQuery(PHONE))
  useVisibleInterval(refresh, REFRESH_MS)
  const section = board.sections[0]
  const noMatch = query.trim() !== '' && searchable(section) && matches(board, query) === 0
  // The one box carries the node's numbers, which this scope has from the node itself.
  const boxed = useMemo(
    () => [metrics ? { ...section, metrics: { cpu: metrics.cpu, memory: metrics.mem_percent, disk: metrics.disk_percent } } : section],
    [section, metrics],
  )
  if (view === 'canvas') {
    return (
      <Frame wide>
        <ViewAction view={view} onView={setView} />
        <StaleListNote resource={board.header} />
        <BoardSearch query={query} onQuery={setQuery} />
        {noMatch && <NoMatch query={query} onClear={() => setQuery('')} />}
        <Canvas sections={boxed} scope="node" query={query} storageKey={`sfpanel-running-canvas:node:${section.node.id}`} level={2} />
      </Frame>
    )
  }
  return (
    <Frame>
      <ViewAction view={view} onView={setView} />
      <StaleListNote resource={board.header} />
      <BoardSearch query={query} onQuery={setQuery} />
      {noMatch ? <NoMatch query={query} onClear={() => setQuery('')} /> : (
        <div className="rounded-2xl bg-card pb-1">
          <NodeBody section={section} scope="node" query={query} groupLevel={2} />
        </div>
      )}
    </Frame>
  )
}
