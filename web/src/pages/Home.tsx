import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ArrowUpRight } from 'lucide-react'
import { toast } from 'sonner'
import { ProblemList } from '@/components/attention/ProblemList'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { PageHeader } from '@/components/PageHeader'
import { ResourceCards } from '@/components/ResourceCards'
import ResourceStatus from '@/components/ResourceStatus'
import { Button } from '@/components/ui/button'
import { useLiveMetrics } from '@/hooks/useLiveMetrics'
import { useOverview } from '@/hooks/useOverview'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerAttention, type AttentionActions } from '@/hooks/useServerAttention'
import { useServerScope } from '@/hooks/useServerScope'
import { api } from '@/lib/api'
import {
  coverage, fleetAside, fleetProblems, fleetSessions, fleetSuggestions, headline, noSessionsText, problemText, serverState, sourcesText, whereText,
  type AttentionServer, type HeadlineState, type ItemLine,
} from '@/lib/attention'
import { DismissedDialog } from './home/DismissedDialog'
import { ServerRows } from './home/ServerRows'
import { SessionList } from './home/SessionList'
import { Suggestions } from './home/Suggestions'
import { useFleetAttention } from './home/useFleetAttention'

/**
 * The first screen: whether anything needs the operator, on any server, and
 * the sessions that wait for them. In a cluster every server is asked for
 * itself; a panel that is one server asks itself.
 */
export default function Home() {
  const { clusterEnabled } = useServerScope()
  if (clusterEnabled === true) return <ClusterHome />
  if (clusterEnabled === false) return <ServerHome />
  return <Frame head={<Head list="loading" servers={[]} now={0} />}><LoadingBlock shape="rows" count={3} /></Frame>
}

function Frame({ head, children }: { head: ReactNode; children: ReactNode }) {
  return <div className="mx-auto max-w-[1400px] space-y-4 md:space-y-5">{head}{children}</div>
}

/**
 * The page's name is for a screen reader; what is seen first is what there is
 * to do, and it is read out when it changes.
 */
function Head({ servers, now, list, why, children }: {
  servers: AttentionServer[]
  now: number
  list: HeadlineState['list']
  /** Why the one server there is was not read in full. */
  why?: string
  children?: ReactNode
}) {
  const { t } = useTranslation()
  const { title, note } = headline({ problems: fleetProblems(servers).length, coverage: coverage(servers, now), list }, t)
  return (
    <PageHeader
      title={<><span className="sr-only">{t('home.title')}: </span><span aria-live="polite">{title}</span></>}
      subtitle={[note, why].filter(Boolean).join(' · ')}
    >
      {children}
    </PageHeader>
  )
}

const reason = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** What needs the operator, the sessions that wait, the servers themselves (children) and what there is to set up. */
function Body({ servers, now, list, showServer, actions, children }: {
  servers: AttentionServer[]
  now: number
  list: HeadlineState['list']
  /** Lines name their server, unless there is no other to tell it from. */
  showServer: boolean
  actions: AttentionActions
  children: ReactNode
}) {
  const { t } = useTranslation()
  const problems = useMemo(() => fleetProblems(servers), [servers])
  const suggestions = useMemo(() => fleetSuggestions(servers), [servers])
  const aside = useMemo(() => fleetAside(servers), [servers])
  const sessions = useMemo(() => fleetSessions(servers, now), [servers, now])
  const noneText = noSessionsText({ unread: sessions.unread.length, coverage: coverage(servers, now), list }, t)
  const [unfolded, setUnfolded] = useState<boolean | null>(null)

  const undo = async (lines: ItemLine[]) => {
    try {
      await Promise.all(lines.map(actions.restore))
    } catch (err) {
      toast.error(reason(err))
    }
  }
  const dismiss = async (lines: ItemLine[]) => {
    const { title } = problemText(lines[0].item, lines[0].now, t)
    try {
      await actions.dismiss(lines)
    } catch (err) {
      toast.error(reason(err))
      return
    }
    // The thumb may have meant the line beside it, and the way back in the
    // list of what was put aside is a screen further down.
    toast(t('home.list.dismissed'), {
      id: 'home-dismissed',
      description: lines.length > 1 ? title : [title, ...whereText(lines[0], showServer)].join(' · '),
      action: { label: t('home.list.undo'), onClick: () => void undo(lines) },
    })
  }

  const first = problems.length === 0 && sessions.waiting.length === 0
  const recommended = (
    <Suggestions
      groups={suggestions}
      chosen={unfolded}
      onChoose={setUnfolded}
      showServer={showServer}
      first={first}
      seeTo={actions.seeTo}
      onDismiss={(group) => void dismiss(group.lines)}
    />
  )

  return (
    <>
      {first && recommended}
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,22rem),1fr))] items-start gap-4 md:gap-5">
        <ProblemList lines={problems} now={now} showServer={showServer} onDismiss={(line) => void dismiss([line])} />
        <SessionList sessions={sessions} now={now} showServer={showServer} noneText={noneText} />
      </div>
      {children}
      {!first && recommended}
      <DismissedDialog dismissed={aside.dismissed} muted={aside.muted} showServer={showServer} hide={actions.hide} restore={actions.restore} />
    </>
  )
}

function ClusterHome() {
  const { t } = useTranslation()
  const fleet = useFleetAttention()
  const { now, list, listError, listAt, refresh, retry } = fleet
  // Without a list the attached server has an id and no name.
  const servers = useMemo(() => fleet.servers.map((s) => (s.name ? s : { ...s, name: t('home.server.attached') })), [fleet.servers, t])
  const listed = fleet.servers.some((s) => s.node)

  return (
    <Frame head={<Head servers={servers} now={now} list={list} />}>
      <Body servers={servers} now={now} list={list} showServer={!listed || servers.length > 1} actions={fleet}>
        {listed ? (
          <ServerRows servers={servers} now={now} onRetry={retry} list={{ error: listError, at: listAt, retry: refresh }} />
        ) : (
          <ListLoadState
            loading={list === 'loading'}
            // The page's first line says one of the two already.
            errorTitle={list === 'noLeader' ? t('home.headline.noList') : t('home.server.onlyAttached')}
            error={list === 'loading' ? null : list === 'noLeader' ? t('home.server.onlyAttached') : listError}
            onRetry={refresh}
            skeletonCount={3}
          />
        )}
      </Body>
    </Frame>
  )
}

const loadFilesystems = async () => {
  const list = await api.getFilesystems()
  return Array.isArray(list) ? list : []
}

function ServerHome() {
  const { t } = useTranslation()
  const { status } = useServerScope()
  const attention = useServerAttention()
  const { server, now, retry } = attention
  const servers = useMemo(() => [server], [server])
  const overview = useOverview()
  const filesystems = usePolledResource(loadFilesystems, 30_000)
  const live = useLiveMetrics(overview)
  // What the last visit kept, "this is one server", says nothing of a cluster
  // joined since, or of one that did not start with the panel.
  const list = status === null ? 'loading' : status.configured ? 'notStarted' : 'ready'
  const state = serverState(server)
  // Of its sessions the line under the title speaks already.
  const unread = state.kind === 'answered' ? sourcesText(state.missing.filter((s) => s !== 'sessions'), t) : ''
  const why = server.load?.phase === 'error' ? server.load.error : unread && t('home.server.missing', { sources: unread })
  const canRetry = why !== '' || (state.kind === 'answered' && state.last !== null)

  return (
    <Frame
      head={(
        <Head servers={servers} now={now} list={list} why={why}>
          {list === 'notStarted' && <Button asChild variant="outline" size="sm"><Link to="/cluster/overview">{t('home.headline.openCluster')}</Link></Button>}
          {state.kind === 'old' && <Button asChild variant="outline" size="sm"><Link to="/settings?tab=system">{t('home.headline.updatePanel')}</Link></Button>}
          {canRetry && <Button variant="outline" size="sm" onClick={retry}>{t('common.retry')}</Button>}
        </Head>
      )}
    >
      <Body servers={servers} now={now} list={list} showServer={false} actions={attention}>
        <section aria-labelledby="home-here">
          <div className="flex items-center justify-between gap-3">
            <h2 id="home-here" className="text-heading font-semibold">{t('home.server.here')}</h2>
            <Link to="/dashboard" className="inline-flex min-h-11 items-center gap-1 rounded-md px-2 text-body font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
              {t('layout.nav.dashboard')}<ArrowUpRight aria-hidden="true" className="size-4" />
            </Link>
          </div>
          <ResourceCards live={live} filesystems={filesystems.data} />
          {(overview.error || filesystems.error) && <ResourceStatus resource={overview.error ? overview : filesystems} />}
        </section>
      </Body>
    </Frame>
  )
}
