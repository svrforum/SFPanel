import { useTranslation } from 'react-i18next'
import { LoadingBlock } from '@/components/LoadingBlock'
import { PageHeader } from '@/components/PageHeader'
import { useServerAttention } from '@/hooks/useServerAttention'
import { useServerScope } from '@/hooks/useServerScope'
import { coverage, fleetProblems, headline, type AttentionServer, type HeadlineState } from '@/lib/attention'
import { useFleetAttention } from './home/useFleetAttention'

/**
 * The first screen: whether anything needs the operator, on any server. In a
 * cluster every server is asked for itself; a panel that is one server asks
 * itself.
 */
export default function Home() {
  const { clusterEnabled } = useServerScope()
  if (clusterEnabled === true) return <ClusterHome />
  if (clusterEnabled === false) return <ServerHome />
  return <LoadingBlock shape="rows" count={3} />
}

/** The page's name is for a screen reader; what is seen first is what there is to do. */
function HomeHeader({ servers, list }: { servers: AttentionServer[]; list: HeadlineState['list'] }) {
  const { t } = useTranslation()
  const { title, note } = headline({ problems: fleetProblems(servers).length, coverage: coverage(servers), list }, t)
  return <PageHeader title={<><span className="sr-only">{t('home.title')}: </span>{title}</>} subtitle={note} />
}

function ClusterHome() {
  const { servers, list } = useFleetAttention()
  return <HomeHeader servers={servers} list={list} />
}

function ServerHome() {
  const { server } = useServerAttention()
  return <HomeHeader servers={[server]} list="ready" />
}
