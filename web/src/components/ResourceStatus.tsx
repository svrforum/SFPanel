import { useTranslation } from 'react-i18next'
import { useNow } from '@/hooks/useNow'
import { STALE_MS, type ResourceStatus as Status } from '@/hooks/usePolledResource'
import { relativeSince } from '@/lib/relativeTime'

/**
 * How far the values beside it can be trusted, said only when they cannot: a
 * read that is on its way for the first time, one that failed, or a value more
 * than three minutes old. A list that reads itself again every few seconds has
 * nothing to say, and a time that always stood there was read by nobody, so a
 * value ten minutes old looked like a fresh one.
 */
export default function ResourceStatus({ resource, label }: { resource: Status; label?: string }) {
  const { t, i18n } = useTranslation()
  const now = useNow(30_000)
  const { updatedAt, error, loading, retry } = resource
  const ago = updatedAt != null && now - updatedAt >= STALE_MS
    ? t('common.valueFrom', { ago: relativeSince(new Date(updatedAt).toISOString(), i18n.language, now) })
    : ''
  if (!error && !ago && updatedAt != null) return null
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 text-caption text-muted-foreground">
      {label && <span>{label}</span>}
      {error ? (
        <>
          <span role="status">
            <span className="text-destructive">{t(updatedAt ? 'dashboard.refreshFailed' : 'dashboard.loadFailed')}</span>
            {ago && ` · ${ago}`}
          </span>
          <button type="button" onClick={retry} disabled={loading}
            className="min-h-11 rounded-md px-2 font-medium text-primary hover:underline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50">
            {t(loading ? 'common.loading' : 'dashboard.retry')}
          </button>
        </>
      ) : <span>{ago || t('common.loading')}</span>}
    </div>
  )
}
