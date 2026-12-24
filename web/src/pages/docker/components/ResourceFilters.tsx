import { useTranslation } from 'react-i18next'
import { SearchInput } from '@/components/SearchInput'

const SELECT = 'h-9 rounded-xl bg-secondary/50 px-2.5 text-base outline-none focus-visible:ring-2 focus-visible:ring-ring md:text-body'

/** `of` names what the search looks in: images alone have tags. */
export function ResourceFilters({ of, query, onQuery, usage, onUsage, sort, onSort, count, sizeSort = true }: {
  of: 'images' | 'volumes' | 'networks'
  query: string; onQuery: (value: string) => void
  usage: string; onUsage: (value: string) => void
  sort: string; onSort: (value: string) => void; count: number; sizeSort?: boolean
}) {
  const { t } = useTranslation()
  const label = t(of === 'images' ? 'docker.improvements.search' : 'docker.improvements.searchByUse')
  return <div className="flex flex-wrap items-center gap-2">
    <SearchInput className="min-w-40 flex-1" aria-label={label} placeholder={label} value={query} onChange={e => onQuery(e.target.value)} />
    <select className={SELECT} aria-label={t('common.status')} value={usage} onChange={e => onUsage(e.target.value)}>
      <option value="all">{t('docker.improvements.all')}</option><option value="used">{t('docker.inUse')}</option><option value="unused">{t('docker.unused')}</option>
    </select>
    {sizeSort && <select className={SELECT} aria-label={t('docker.improvements.sort')} value={sort} onChange={e => onSort(e.target.value)}>
      <option value="name">{t('common.name')}</option><option value="size">{t('docker.improvements.sizeSort')}</option>
    </select>}
    <span className="text-caption text-muted-foreground" role="status">{t('docker.improvements.results', { count })}</span>
  </div>
}
