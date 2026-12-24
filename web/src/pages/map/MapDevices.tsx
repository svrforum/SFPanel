import { useTranslation } from 'react-i18next'
import { SearchField } from '@/components/SearchField'
import { NetworkView } from '../running/network/NetworkView'
import { useMapContext } from './mapContext'

/** The map's devices tab: each network the servers are on, then each server from the inside. */
export default function MapDevices() {
  const { t } = useTranslation()
  const { sections, scope, round, query, setQuery } = useMapContext()
  return (
    <>
      <SearchField
        className="sm:max-w-xs"
        label={t('running.network.search.label')}
        placeholder={t('running.network.search.placeholder')}
        value={query}
        onChange={setQuery}
      />
      <NetworkView sections={sections} scope={scope} query={query} round={round} level={2} onClearQuery={() => setQuery('')} />
    </>
  )
}
