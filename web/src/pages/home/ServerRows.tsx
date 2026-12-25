import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Box } from 'lucide-react'
import { NodeStatusMark } from '@/components/cluster/NodeStatusMark'
import ResourceStatus from '@/components/ResourceStatus'
import { Button } from '@/components/ui/button'
import { serverState, serverText } from '@/lib/attention'
import type { FleetServer } from '@/lib/attentionAnswers'
import { agoText } from '@/lib/relativeTime'
import { hrefWithNode } from '@/lib/serverScope'
import { usageText } from '@/lib/usage'
import { cn } from '@/lib/utils'

const COLUMNS = 'md:grid-cols-[minmax(0,3fr)_minmax(0,4fr)_4rem_4rem_4rem_5rem] md:gap-x-4'
const TONE = { online: 'text-muted-foreground', suspect: 'text-warning', offline: 'text-destructive', '': 'text-muted-foreground' }

interface Figure {
  label: string
  /** null while it is not known, or says nothing. */
  value: string | null
  tone?: string
  /** Stands for the word where four numbers share a phone's line. */
  icon?: typeof Box
}

/** What is said of a server in numbers: a phone reads each after its own word, a wider screen under the word heading its column. */
function useFigures({ metrics, load }: FleetServer): Figure[] {
  const { t } = useTranslation()
  // The server names its fullest filesystem; the leader knows of the root's alone.
  const fullest = load?.phase === 'ready' ? load.report.disk?.percent : undefined
  const share = (label: string, value: number | undefined): Figure => (
    value === undefined ? { label, value: null } : { label, value: `${Math.round(value)}%`, tone: usageText(value) }
  )
  return [
    share(t('home.server.cpu'), metrics?.cpu_percent),
    share(t('home.server.memory'), metrics?.memory_percent),
    share(t('home.server.disk'), fullest ?? metrics?.disk_percent),
    // 0 is also what a server without Docker has.
    { label: t('home.server.containers'), value: metrics?.container_count ? String(metrics.container_count) : null, icon: Box },
  ]
}

/** One server: how it is, how busy and how full. The row opens its dashboard. */
function Row({ server, now, onRetry }: { server: FleetServer; now: number; onRetry: (id: string) => void }) {
  const { t, i18n } = useTranslation()
  const state = serverState(server)
  const { mark, text, detail, usual } = serverText(state, (at) => agoText(at, i18n.language, now), t)
  const canRetry = state.kind === 'failed' || (state.kind === 'answered' && state.last !== null)
  const figures = useFigures(server)

  return (
    <li className={cn('relative grid min-h-14 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-0.5 px-4 py-2.5 transition-colors has-[a:hover]:bg-accent', COLUMNS)}>
      <Link
        to={hrefWithNode('/dashboard', server.id)}
        className="flex min-w-0 items-center gap-2 text-body font-semibold outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-inset focus-visible:after:ring-ring"
      >
        <span className="flex w-3 shrink-0 justify-center"><NodeStatusMark status={mark} /></span>
        <span className="min-w-0 break-words">{server.name}</span>
      </Link>
      {/* A phone has the state beside the name and since when under both; a wider screen has them in one column. */}
      <div className="contents md:flex md:flex-wrap md:items-center md:gap-x-2">
        <div className="flex items-center md:contents">
          <p className={cn('text-caption', TONE[mark], usual && 'max-md:sr-only')}>{text}</p>
          {canRetry && (
            <Button variant="ghost" size="sm" className="relative -mr-3 text-primary md:order-1" onClick={() => onRetry(server.id)}>
              {t('common.retry')}<span className="sr-only">: {server.name}</span>
            </Button>
          )}
        </div>
        {detail && <p className="col-span-2 min-w-0 break-words text-caption text-muted-foreground max-md:pl-5">{detail}</p>}
      </div>
      {figures.some((f) => f.value !== null) && (
        <div className="col-span-2 flex flex-wrap gap-x-3 text-caption text-muted-foreground max-md:pl-5 md:contents">
          {figures.map(({ label, value, tone, icon: Icon }) => (
            <p key={label} className={cn('md:text-right', value === null && 'max-md:hidden')}>
              {value !== null && (
                <>
                  {Icon && <Icon aria-hidden="true" className="mr-1 inline size-3.5 align-[-2px] md:hidden" />}
                  <span className={Icon ? 'sr-only' : 'md:sr-only'}>{label} </span>
                  <span className={cn('font-medium tabular-nums text-foreground', tone)}>{value}</span>
                </>
              )}
            </p>
          ))}
        </div>
      )}
    </li>
  )
}

/**
 * Every server of the cluster in one row, each opening its dashboard. An
 * answer that is late or missing is said in its own row, beside the numbers
 * the leader has of it.
 */
export function ServerRows({ servers, now, onRetry, list }: {
  servers: FleetServer[]
  now: number
  onRetry: (id: string) => void
  /** How the list itself was read: said only once it failed or is old. */
  list: { error: string | null; at: number | null; retry: () => void }
}) {
  const { t } = useTranslation()
  const headingId = useId()
  const heads = [t('home.server.name'), t('home.server.state'), t('home.server.cpu'), t('home.server.memory'), t('home.server.disk'), t('home.server.containers')]
  return (
    <section aria-labelledby={headingId} className="overflow-hidden rounded-2xl bg-card">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 px-4 pt-3.5 pb-1">
        <h2 id={headingId} className="text-heading font-semibold">{t('home.server.title', { count: servers.length })}</h2>
        {(list.error !== null || list.at !== null) && <ResourceStatus resource={{ loading: false, error: list.error !== null, updatedAt: list.at, retry: list.retry }} />}
      </div>
      <div aria-hidden="true" className={cn('hidden px-4 py-1 text-caption text-muted-foreground md:grid', COLUMNS)}>
        {heads.map((head, i) => <span key={head} className={cn(i > 1 && 'text-right', i === 0 && 'pl-5')}>{head}</span>)}
      </div>
      <ul className="divide-y divide-border">
        {servers.map((server) => <Row key={server.id} server={server} now={now} onRetry={onRetry} />)}
      </ul>
    </section>
  )
}
