import { useTranslation } from 'react-i18next'
import { SearchInput } from '@/components/SearchInput'

/** The search box above a board, a canvas or the network map; `network` names what it finds there. */
export function SearchField({ value, onChange, network }: { value: string; onChange: (value: string) => void; network?: boolean }) {
  const { t } = useTranslation()
  return (
    <SearchInput
      className="sm:max-w-xs"
      type="search"
      aria-label={t(network ? 'running.network.search.label' : 'running.search.label')}
      placeholder={t(network ? 'running.network.search.placeholder' : 'running.search.placeholder')}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  )
}
