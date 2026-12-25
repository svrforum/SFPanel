import { useId, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown, RefreshCw } from 'lucide-react'
import { ListLoadState } from '@/components/ListLoadState'
import { Skeleton } from '@/components/ui/skeleton'
import { lastSeenAgo } from '@/lib/clusterNodes'
import { filterContents, filterGuests, parted } from '@/lib/running'
import { cn } from '@/lib/utils'
import { Heading, type HeadingLevel } from './Heading'
import { HostListeners } from './HostListeners'
import { NodeLink } from './NodeLink'
import { ContainerTile, GuestTile, StackTile } from './Tiles'
import { nodeSectionId, type Scope } from './targets'
import type { BoardSection } from './useRunningBoard'

// Columns as wide as a tile needs, one on a phone; min() keeps a single
// column from pushing past a screen narrower than the tile.
const grid = 'mt-2 grid gap-2.5 grid-cols-[repeat(auto-fill,minmax(min(100%,15rem),1fr))]'

const nothing = { stacks: [], standalone: [] }

/** What a server runs and what it only keeps, of what the search leaves. */
function shownOf(section: BoardSection, query: string) {
  const { node, guests } = section
  return parted(
    node.contents ? filterContents(node.contents, query) : nothing,
    guests?.load.phase === 'ready' ? filterGuests(guests.guests, query) : [],
  )
}

interface BodyProps {
  section: BoardSection
  scope: Scope
  query: string
  /** The level of the group headings ("스택 6"). */
  groupLevel: HeadingLevel
  /** Brings a node's section on this page into view: where a guest that is that node links. */
  onReveal?: (nodeId: string) => void
}

function Group({ title, level, note, children }: { title: string; level: HeadingLevel; note?: ReactNode; children?: ReactNode }) {
  return (
    <div className="px-4 pt-3 pb-1">
      <Heading level={level} className="text-caption font-semibold text-muted-foreground">{title}</Heading>
      {note}
      {children && <ul className={grid}>{children}</ul>}
    </div>
  )
}

/** What runs on one node, or why it cannot be shown; under it, folded, what does not run. */
export function NodeBody({ section, scope, query, groupLevel, onReveal }: BodyProps) {
  const { t, i18n } = useTranslation()
  const { node, load, guests } = section
  const { on, off } = shownOf(section, query)
  const stopped = off.stacks.length + off.standalone.length + off.guests.length
  const searching = query.trim() !== ''
  const [opened, setOpened] = useState(false)
  const stoppedId = useId()

  const guestTile = (g: (typeof on.guests)[number]) => <GuestTile key={`guest:${g.vmid}`} guest={g} server={guests?.servers.get(g.vmid)} onReveal={onReveal} />
  const stackTile = (s: (typeof on.stacks)[number], calm = false) => (
    <StackTile key={`${s.managed ? 'managed' : 'label'}:${s.name}`} stack={s} scope={scope} nodeId={node.id} calm={calm} />
  )
  const containerTile = (c: (typeof on.standalone)[number], calm = false) => <ContainerTile key={c.id} container={c} scope={scope} nodeId={node.id} calm={calm} />

  let content: ReactNode
  if (!load) {
    content = <p className="px-4 py-3 text-body text-muted-foreground">{t('running.node.notAsked')}</p>
  } else if (load.phase === 'loading') {
    content = (
      <div role="status" aria-label={t('common.loading')} className="space-y-2 px-4 py-3">
        <Skeleton className="h-16 w-full rounded-xl" />
        <Skeleton className="h-16 w-full rounded-xl" />
      </div>
    )
  } else if (load.phase === 'error') {
    content = (
      <div className="px-4 py-3">
        <ListLoadState loading={false} error={load.error} errorTitle={t('running.node.loadError')} onRetry={section.retry} />
      </div>
    )
  } else if (load.phase === 'noDocker') {
    content = <p className="px-4 py-3 text-body text-muted-foreground">{t('running.node.noDocker')}</p>
  } else if (node.contents) {
    const empty = node.contents.stacks.length === 0 && node.contents.standalone.length === 0
    content = (
      <>
        {load.refreshError && (
          <p className="flex flex-wrap items-center gap-x-2 px-4 pt-3 text-caption">
            <span className="text-destructive">{t('running.node.refreshError', { time: new Date(load.at).toLocaleTimeString(i18n.language) })}</span>
            <button type="button" onClick={section.retry} className="inline-flex min-h-11 items-center gap-1 rounded-md px-2 font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
              <RefreshCw className="size-3.5" aria-hidden="true" />{t('common.retry')}
            </button>
          </p>
        )}
        {on.stacks.length > 0 && <Group title={t('running.groups.stacks', { count: on.stacks.length })} level={groupLevel}>{on.stacks.map((s) => stackTile(s))}</Group>}
        {on.standalone.length > 0 && <Group title={t('running.groups.standalone', { count: on.standalone.length })} level={groupLevel}>{on.standalone.map((c) => containerTile(c))}</Group>}
        {empty && !guests && (
          <div className="px-4 py-6 text-center">
            <p className="text-body font-medium">{t('running.empty.title')}</p>
            <p className="mt-1 text-caption text-muted-foreground">
              {t('running.empty.hint')}{' '}
              <NodeLink target={{ to: '/appstore', onNode: scope === 'cluster' }} nodeId={node.id} className="font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{t('running.empty.appStore')}</NodeLink>
              {' · '}
              <NodeLink target={{ to: '/docker/stacks', onNode: scope === 'cluster' }} nodeId={node.id} className="font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{t('running.empty.stacks')}</NodeLink>
            </p>
          </div>
        )}
      </>
    )
  }

  // What stopped is looked through by a search too, which then opens it.
  const open = searching || opened
  return (
    <>
      {/* A Proxmox host's virtual machines and LXC containers, above its
          stacks; or, when they could not be listed, a line that says so and
          why — never as if there were none. */}
      {guests?.load.phase === 'error' && (
        <Group title={t('running.groups.guestsTitle')} level={groupLevel}
          note={<p role="alert" className="mt-1 break-words text-caption text-destructive">{t('running.guest.loadError')} {guests.load.error}</p>} />
      )}
      {on.guests.length > 0 && (
        <Group title={t('running.groups.guests', { count: on.guests.length })} level={groupLevel}
          note={guests?.load.phase === 'ready' && guests.load.refreshError && (
            <p className="mt-1 text-caption text-destructive">{t('running.node.refreshError', { time: new Date(guests.load.at).toLocaleTimeString(i18n.language) })}</p>
          )}
        >
          {on.guests.map(guestTile)}
        </Group>
      )}
      {content}
      {stopped > 0 && (
        <div className="px-4 pt-2">
          <Heading level={groupLevel} className="text-caption font-semibold text-muted-foreground">
            <button type="button" aria-expanded={open} aria-controls={open ? stoppedId : undefined} onClick={() => setOpened(!open)}
              className="inline-flex min-h-11 items-center gap-1.5 rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring md:pointer-fine:min-h-8"
            >
              <ChevronDown className={cn('size-3.5 shrink-0 transition-transform motion-reduce:transition-none', !open && '-rotate-90')} aria-hidden="true" />
              {t('running.groups.stopped', { count: stopped })}
            </button>
          </Heading>
          {open && (
            <ul id={stoppedId} className={cn(grid, 'mt-0 pb-1')}>
              {off.guests.map(guestTile)}
              {off.stacks.map((s) => stackTile(s, true))}
              {off.standalone.map((c) => containerTile(c, true))}
            </ul>
          )}
        </div>
      )}
      {/* Ports the host serves itself are a question for any node that answers, with Docker or without. */}
      {load && <div className="pt-2"><HostListeners node={section.nodeParam} /></div>}
    </>
  )
}

/** One node of the cluster: its name, what runs there in numbers, and the tiles unless folded. */
export function NodeSection({ section, folded, onToggle, query, onReveal }: {
  section: BoardSection
  folded: boolean
  onToggle: () => void
  query: string
  onReveal?: (nodeId: string) => void
}) {
  const { t, i18n } = useTranslation()
  const headingId = useId()
  const bodyId = useId()
  const { node, load } = section
  const { on } = shownOf(section, '')
  const ago = node.lastSeen ? lastSeenAgo(node.lastSeen, i18n.language) : ''
  const silent = node.status === 'offline'
  const counts = [
    on.guests.length > 0 && t('running.groups.guests', { count: on.guests.length }),
    on.stacks.length > 0 && t('running.groups.stacks', { count: on.stacks.length }),
    on.standalone.length > 0 && t('running.groups.standalone', { count: on.standalone.length }),
  ].filter(Boolean)
  return (
    <section id={nodeSectionId(node.id)} aria-labelledby={headingId} className="scroll-mt-16 rounded-2xl bg-card">
      <header className={cn('flex flex-wrap items-center gap-x-3 px-4 py-2', !folded && 'border-b border-border')}>
        <Heading level={2} id={headingId} className="min-w-0 text-heading font-semibold">
          <button
            type="button"
            data-node-toggle
            aria-expanded={!folded}
            aria-controls={folded ? undefined : bodyId}
            onClick={onToggle}
            className="inline-flex min-h-11 max-w-full items-center gap-1.5 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <ChevronDown className={cn('size-4 shrink-0 transition-transform motion-reduce:transition-none', folded && '-rotate-90')} aria-hidden="true" />
            <span className="min-w-0 break-words">{node.name}</span>
          </button>
        </Heading>
        {/* Under the name on a phone, in line with it. */}
        <p className={cn('basis-full pl-5.5 text-caption empty:hidden sm:ml-auto sm:basis-auto sm:pl-0 max-sm:-mt-1.5 max-sm:pb-1.5', silent || load?.phase === 'error' ? 'text-destructive' : 'text-muted-foreground')}>
          {silent ? [t('cluster.status.offline'), ago && t('running.node.lastSeen', { ago })].filter(Boolean).join(' · ')
            : load?.phase === 'error' && counts.length === 0 ? t('running.node.loadError') : counts.join(' · ')}
        </p>
      </header>
      {!folded && (
        <div id={bodyId} className="pb-1">
          <NodeBody section={section} scope="cluster" query={query} groupLevel={3} onReveal={onReveal} />
        </div>
      )}
    </section>
  )
}
