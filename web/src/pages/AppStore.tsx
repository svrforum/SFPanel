import { useState, useEffect, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { Search, RotateCcw, Package, X, AlertCircle, Star, CheckCircle2 } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { appStoreIconUrl } from '@/lib/appstore'
import { Button } from '@/components/ui/button'
import AppStoreDetailModal from '@/pages/AppStoreDetail'
import type { AppStoreCategory, AppStoreApp } from '@/types/api'
import { LoadingBlock } from '@/components/LoadingBlock'
import { SearchField } from '@/components/SearchField'

const chip = (on: boolean) => `shrink-0 min-h-9 rounded-full px-3 text-body font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring ${
  on ? 'bg-primary text-primary-foreground' : 'bg-secondary/50 text-muted-foreground hover:bg-secondary'
}`

export default function AppStore() {
  const { t, i18n } = useTranslation()
  const lang = i18n.language.startsWith('ko') ? 'ko' : 'en'
  const navigate = useNavigate()
  const { appId } = useParams<{ appId?: string }>()

  const [categories, setCategories] = useState<AppStoreCategory[]>([])
  const [apps, setApps] = useState<AppStoreApp[]>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)
  const [selectedCategory, setSelectedCategory] = useState('')
  const [search, setSearch] = useState('')
  const [installedOnly, setInstalledOnly] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [stale, setStale] = useState(false)
  const [failedIcons, setFailedIcons] = useState<Set<string>>(new Set())
  const [updates, setUpdates] = useState<Record<string, boolean>>({})

  // The URL (/appstore/:appId) is the source of truth for which detail is open.
  const selectedAppId = appId ?? null

  const closeApp = useCallback(() => {
    navigate('/appstore')
  }, [navigate])

  const loadData = useCallback(async (category?: string) => {
    try {
      const [cats, appList] = await Promise.all([
        api.getAppStoreCategories(),
        api.getAppStoreApps(category || undefined),
      ])
      setCategories(cats)
      setApps(appList)
      setFailedIcons(new Set())
      setLoadError(false)
    } catch {
      setLoadError(true)
      toast.error(t('appStore.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    loadData()
    api.getAppStoreStatus().then((s) => setStale(s.stale)).catch(() => {})
  }, [loadData])

  // Lazily check installed apps for available updates (best-effort, never
  // throws) — in parallel, so a slow registry lookup doesn't delay every
  // badge behind it.
  //
  // Once per app per visit. This effect is keyed on `apps`, and `apps` is
  // replaced by every category click and every retry — so each click re-ran
  // a registry lookup per installed app (a DistributionInspect against
  // Docker Hub or wherever the image lives, with no cache behind it). Ten
  // installed apps meant ten remote HTTPS calls per click, for a badge that
  // was already on screen. The set of checked ids lives in a ref so the
  // effect can still run when the list changes and simply skip what it has
  // already asked about.
  const checkedRef = useRef<Set<string>>(new Set())
  useEffect(() => {
    const pending = apps.filter((a) => a.installed && !checkedRef.current.has(a.id))
    if (pending.length === 0) return
    for (const a of pending) checkedRef.current.add(a.id)
    let cancelled = false
    void Promise.allSettled(pending.map(async (a) => {
      try {
        const r = await api.checkStackUpdates(a.id)
        if (!cancelled && r.has_updates) setUpdates((m) => ({ ...m, [a.id]: true }))
      } catch {
        /* docker absent / not scanned — no badge */
      }
    }))
    return () => { cancelled = true }
  }, [apps])

  const handleRetry = async () => {
    setLoading(true)
    await loadData(selectedCategory)
  }

  const handleCategoryClick = async (categoryId: string) => {
    setSelectedCategory(categoryId)
    setLoading(true)
    await loadData(categoryId)
  }

  const handleRefresh = async () => {
    setRefreshing(true)
    try {
      const { stale: kept } = await api.refreshAppStore()
      if (kept) toast.warning(t('appStore.staleCatalog'))
      else toast.success(t('appStore.refreshSuccess'))
      setStale(!!kept)
      await loadData(selectedCategory)
    } catch {
      toast.error(t('appStore.loadFailed'))
    } finally {
      setRefreshing(false)
    }
  }

  const filteredApps = apps
    .filter((app) => {
      if (installedOnly && !app.installed) return false
      if (!search) return true
      const q = search.toLowerCase()
      const desc = app.description[lang] || app.description['en'] || ''
      return app.name.toLowerCase().includes(q) || desc.toLowerCase().includes(q)
    })
    .sort((a, b) => {
      // featured first, then alphabetical by name
      if (!!a.featured !== !!b.featured) return a.featured ? -1 : 1
      return a.name.localeCompare(b.name)
    })

  return (
    <div className="space-y-6">
      {stale && (
        <div className="flex items-center gap-2 rounded-xl bg-warning/10 px-3 py-2 text-body text-warning ring-1 ring-warning/20">
          <AlertCircle className="h-4 w-4 shrink-0" />
          <span className="min-w-0 flex-1">{t('appStore.staleCatalog')}</span>
          <Button variant="outline" size="sm" className="shrink-0" onClick={() => { void handleRefresh() }} disabled={refreshing}>
            <RotateCcw />
            {refreshing ? t('appStore.refreshing') : t('appStore.refresh')}
          </Button>
        </div>
      )}
      <h2 className="sr-only">{t('layout.nav.appstore')}</h2>

      <SearchField
        className="sm:max-w-xs"
        label={t('appStore.search')}
        placeholder={t('appStore.searchPlaceholder')}
        value={search}
        onChange={setSearch}
      />

      {/* One scrolling row on a phone, where wrapping took five lines before
          the first app. */}
      <div className="-mx-1 flex gap-2 overflow-x-auto px-1 pb-1 sm:flex-wrap sm:overflow-visible">
        <button type="button" aria-pressed={installedOnly} onClick={() => setInstalledOnly((v) => !v)} className={chip(installedOnly)}>
          {t('appStore.installed')}
        </button>
        <button type="button" aria-pressed={selectedCategory === ''} onClick={() => handleCategoryClick('')} className={chip(selectedCategory === '')}>
          {t('appStore.all')}
        </button>
        {categories.map((cat) => (
          <button key={cat.id} type="button" aria-pressed={selectedCategory === cat.id} onClick={() => handleCategoryClick(cat.id)} className={chip(selectedCategory === cat.id)}>
            {cat.name[lang] || cat.name['en']}
          </button>
        ))}
      </div>

      {/* App Grid */}
      {loading ? (
        <LoadingBlock shape="cards" />
      ) : loadError ? (
        <div className="flex flex-col items-center justify-center py-16 text-muted-foreground">
          <AlertCircle className="h-10 w-10 mb-3 text-destructive opacity-70" />
          <p className="text-body mb-4">{t('appStore.loadFailed')}</p>
          <Button variant="outline" size="sm" onClick={handleRetry}>
            <RotateCcw className="h-4 w-4 mr-2" />
            {t('appStore.retry')}
          </Button>
        </div>
      ) : filteredApps.length === 0 ? (
        search ? (
          <div className="flex flex-col items-center justify-center py-16 text-muted-foreground">
            <Search className="h-10 w-10 mb-3 opacity-40" />
            <p className="text-body mb-4">{t('appStore.noResults', { query: search })}</p>
            <Button variant="outline" size="sm" onClick={() => setSearch('')}>
              <X className="h-4 w-4 mr-2" />
              {t('common.clearSearch')}
            </Button>
          </div>
        ) : installedOnly ? (
          <div className="flex flex-col items-center justify-center py-16 text-muted-foreground">
            <CheckCircle2 className="h-10 w-10 mb-3 opacity-40" />
            <p className="text-body mb-4">{t('appStore.noInstalledApps')}</p>
            <Button variant="outline" size="sm" onClick={() => setInstalledOnly(false)}>
              <X className="h-4 w-4 mr-2" />
              {t('appStore.installedOnly')}
            </Button>
          </div>
        ) : (
          <div className="flex flex-col items-center justify-center py-16 text-muted-foreground">
            <Package className="h-10 w-10 mb-3 opacity-40" />
            <p className="text-body">{t('appStore.noApps')}</p>
          </div>
        )
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
          {filteredApps.map((app) => (
            // The name is a link stretched over the card, so the whole card
            // opens the app; the update button sits above it as a sibling
            // rather than a button inside a button.
            <div
              key={app.id}
              className="relative bg-card rounded-2xl p-5 hover:card-shadow-hover transition group has-[a:focus-visible]:ring-2 has-[a:focus-visible]:ring-ring"
            >
              <div className="flex items-start gap-4">
                <div className="h-12 w-12 rounded-xl bg-secondary/30 p-1.5 flex items-center justify-center overflow-hidden shrink-0 group-hover:scale-105 transition-transform">
                  {failedIcons.has(app.id) ? (
                    <div className="flex items-center justify-center h-full w-full text-primary">
                      <Package className="h-6 w-6" />
                    </div>
                  ) : (
                    <img
                      src={appStoreIconUrl(app.id, app.icon)}
                      alt={app.name}
                      className="h-full w-full object-contain"
                      onError={() => setFailedIcons(prev => new Set(prev).add(app.id))}
                    />
                  )}
                </div>
                <div className="flex-1 min-w-0">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <h3 className="text-heading font-semibold truncate">
                        <Link to={`/appstore/${app.id}`} className="outline-none after:absolute after:inset-0 after:rounded-2xl">{app.name}</Link>
                      </h3>
                      {app.featured && (
                        <span role="img" title={t('appStore.featured')} aria-label={t('appStore.featured')} className="shrink-0 text-warning">
                          <Star className="size-3.5 fill-current" aria-hidden="true" />
                        </span>
                      )}
                    </div>
                    {app.installed && updates[app.id] && (
                      <button
                        type="button"
                        onClick={() => navigate(`/docker/stacks/${app.id}?update=1`)}
                        className="relative z-10 inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-caption font-medium bg-primary/10 text-primary outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-0"
                      >
                        {t('appStore.updateAvailable')}
                      </button>
                    )}
                    {app.installed ? (
                      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-success/10 text-success shrink-0">
                        {t('appStore.installed')}
                      </span>
                    ) : app.stack_exists ? (
                      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-secondary text-muted-foreground shrink-0">
                        {t('appStore.stackExists')}
                      </span>
                    ) : (
                      <span className="inline-flex items-center px-2 py-0.5 rounded-full text-caption font-medium bg-primary/10 text-primary shrink-0">
                        {t('appStore.install')}
                      </span>
                    )}
                  </div>
                  <p className="text-caption text-muted-foreground mt-1 line-clamp-2">
                    {app.description[lang] || app.description['en'] || ''}
                  </p>
                  <div className="flex items-center gap-2 mt-2">
                    {app.ports.length > 0 && (
                      <span className="text-caption text-muted-foreground">
                        {t('appStore.port')}: {app.ports.join(', ')}
                      </span>
                    )}
                  </div>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Detail Modal */}
      <AppStoreDetailModal
        appId={selectedAppId}
        open={selectedAppId !== null}
        onClose={closeApp}
        onInstalled={() => loadData(selectedCategory)}
      />
    </div>
  )
}
