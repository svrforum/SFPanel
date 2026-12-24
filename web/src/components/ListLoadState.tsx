import { useTranslation } from 'react-i18next'
import { AlertCircle, AlertTriangle, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useNow } from '@/hooks/useNow'
import { STALE_MS, type ResourceStatus } from '@/hooks/usePolledResource'
import { relativeSince } from '@/lib/relativeTime'

/**
 * Above a list that is kept after a later read failed: that it is not new, how
 * old it is once that is more than three minutes, why, and the way to ask
 * again. Nothing while reads succeed, and nothing before a first answer, when
 * there is no list to keep and ListLoadState says so in its place. The first
 * line of a page, under its head: a toast at every poll was gone before it was
 * read and left the old list looking current.
 */
export function StaleListNote({ resource }: { resource: ResourceStatus }) {
  const { t, i18n } = useTranslation()
  const now = useNow(30_000)
  const { error, updatedAt, message, loading, retry } = resource
  if (!error || updatedAt === null) return null
  const old = now - updatedAt >= STALE_MS
  return (
    <div role="status" className="flex items-center gap-2 rounded-xl bg-warning/10 p-3">
      <AlertTriangle aria-hidden="true" className="h-4 w-4 shrink-0 text-warning" />
      <div className="min-w-0 flex-1">
        <p className="text-body font-medium text-warning">
          {t('dashboard.refreshFailed')}
          {old && ` · ${t('common.valueFrom', { ago: relativeSince(new Date(updatedAt).toISOString(), i18n.language, now) })}`}
        </p>
        {message && <p className="mt-0.5 break-words text-caption text-muted-foreground">{message}</p>}
      </div>
      <Button variant="outline" size="sm" onClick={retry} disabled={loading}>{t('common.retry')}</Button>
    </div>
  )
}

// First-load error banner + loading skeleton shared by list pages. Callers
// gate it on "no data yet" (list.length === 0) — once data exists the pages
// keep showing the stale list under a StaleListNote instead.
export function ListLoadState({
  loading,
  error,
  errorTitle,
  onRetry,
  skeletonCount = 8,
}: {
  loading: boolean
  error: string | null
  /** Pre-translated headline for the error banner (e.g. t('services.loadError')). */
  errorTitle: string
  onRetry: () => void
  skeletonCount?: number
}) {
  const { t } = useTranslation()
  if (error) {
    return (
      <div role="alert" className="bg-destructive/10 text-destructive rounded-xl p-3 flex items-start gap-2">
        <AlertCircle className="h-4 w-4 mt-0.5 shrink-0" />
        <div className="min-w-0 flex-1">
          <p className="text-body font-medium">{errorTitle}</p>
          <p className="text-caption mt-0.5 break-words">{error}</p>
        </div>
        <Button variant="outline" size="sm" className="shrink-0" onClick={onRetry}>
          <RefreshCw className="h-3.5 w-3.5" />
          {t('common.retry')}
        </Button>
      </div>
    )
  }
  if (loading) {
    return (
      <div className="bg-card rounded-2xl p-3 space-y-2">
        {Array.from({ length: skeletonCount }).map((_, i) => (
          <Skeleton key={i} className="h-10 w-full rounded-xl" />
        ))}
      </div>
    )
  }
  return null
}
