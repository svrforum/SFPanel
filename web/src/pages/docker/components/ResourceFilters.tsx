import { useTranslation } from 'react-i18next'
import { SearchField } from '@/components/SearchField'

const SELECT = 'h-9 rounded-xl bg-secondary/50 px-2.5 text-base outline-none focus-visible:ring-2 focus-visible:ring-ring md:text-body'

export function ResourceFilters({ query, onQuery, usage, onUsage, count }: {
  query: string; onQuery: (value: string) => void
  usage: string; onUsage: (value: string) => void
  count: number
}) {
  const { t } = useTranslation()
  return <div className="flex flex-wrap items-center gap-2">
    <SearchField className="min-w-40 flex-1" label={t('docker.improvements.search')} placeholder={t('docker.improvements.search')} value={query} onChange={onQuery} />
    <select className={SELECT} aria-label={t('common.status')} value={usage} onChange={e => onUsage(e.target.value)}>
      <option value="all">{t('docker.improvements.all')}</option><option value="used">{t('docker.inUse')}</option><option value="unused">{t('docker.unused')}</option>
    </select>
    <span className="text-caption text-muted-foreground" role="status">{t('docker.improvements.results', { count })}</span>
  </div>
}
