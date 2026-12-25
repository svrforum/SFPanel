import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ListChecks, Loader2, Package, Search } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { PackageSearchResult } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Row, RowList } from '@/components/RowList'
import { StatusPill } from '@/components/StatusPill'
import { useConfirm } from '@/components/ConfirmDialog'
import type { SSEOutput } from '@/components/OutputDialog'
import { useFleetRunHref } from '@/hooks/useServerLinks'
import type { AptTransactions } from '@/pages/packages/useAptTransaction'
import { failure } from '@/pages/packages/failure'
import { SearchField } from '@/components/SearchField'

// apt search, install and remove. An install is a package transaction
// (useAptTransaction): apt runs in a unit of its own on the node and its
// dialog streams it. A remove is a unary call whose captured output goes into
// the shared output dialog.
export function PackageSearchCard({ output, tx }: { output: SSEOutput; tx: AptTransactions }) {
  const { t } = useTranslation()
  const confirm = useConfirm()
  // Offered for an installed package too: another server may not have it.
  const fleet = useFleetRunHref()
  const [searchQuery, setSearchQuery] = useState('')
  const [searchResults, setSearchResults] = useState<PackageSearchResult[]>([])
  const [more, setMore] = useState(false)
  const [hasSearched, setHasSearched] = useState(false)
  const [searching, setSearching] = useState(false)
  const [installName, setInstallName] = useState<string | null>(null)
  const [removeName, setRemoveName] = useState<string | null>(null)

  const handleSearch = useCallback(async () => {
    if (!searchQuery.trim()) return
    setSearching(true)
    setHasSearched(true)
    try {
      const data = await api.searchPackages(searchQuery.trim())
      setSearchResults(data.packages || [])
      setMore((data.found ?? 0) > (data.packages ?? []).length)
    } catch (err) {
      toast.error(failure(t('packages.searchFailed'), err))
    } finally {
      setSearching(false)
    }
  }, [searchQuery, t])

  const handleInstallPackage = useCallback(
    async (name: string) => {
      setInstallName(name)
      try {
        const done = await tx.install(name)
        if (done?.result === 'success') {
          // Update search results to reflect installed status
          setSearchResults((prev) =>
            prev.map((pkg) => (pkg.name === name ? { ...pkg, installed: true } : pkg)),
          )
        }
      } finally {
        setInstallName(null)
      }
    },
    [tx],
  )

  const handleRemovePackage = useCallback(
    async (name: string) => {
      const ok = await confirm({
        title: t('packages.removeTitle', { name }),
        description: t('packages.removeDesc', { name }),
        confirmLabel: t('packages.removeAction'),
        danger: true,
      })
      if (!ok) return
      setRemoveName(name)
      output.openOutput(t('packages.removingPackage', { name }))
      try {
        output.appendOutput(t('packages.removeStarted', { name }) + '\n')
        const result = (await api.removePackage(name)) as { output?: string }
        if (result?.output) {
          output.appendOutput(result.output)
        }
        output.appendOutput('\n' + t('packages.removeSuccess', { name }) + '\n')
        output.finishOutput()
        toast.success(t('packages.removeSuccess', { name }))
        // Update search results to reflect removed status
        setSearchResults((prev) =>
          prev.map((pkg) => (pkg.name === name ? { ...pkg, installed: false } : pkg)),
        )
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : t('packages.removeFailed', { name })
        output.appendOutput('\n' + t('packages.error') + ': ' + message + '\n')
        output.finishOutput()
        toast.error(message)
      } finally {
        setRemoveName(null)
      }
    },
    [confirm, output, t],
  )

  return (
    <div className="bg-card rounded-2xl">
      <div className="px-6 pt-5 pb-4">
        <h3 className="text-heading font-semibold flex items-center gap-2">
          <Package className="h-4 w-4" aria-hidden="true" />
          {t('packages.searchAndInstall')}
        </h3>
      </div>
      <div className="px-6 pb-5 space-y-4">
        {/* Search bar */}
        <div className="flex items-center gap-2 max-w-xl">
          <SearchField
            className="flex-1"
            label={t('packages.searchLabel')}
            placeholder={t('packages.searchPlaceholder')}
            value={searchQuery}
            onChange={setSearchQuery}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !searching) handleSearch()
            }}
            disabled={searching}
          />
          <Button
           
            onClick={handleSearch}
            disabled={searching || !searchQuery.trim()}
          >
            {searching ? (
              <Loader2 className="animate-spin" aria-hidden="true" />
            ) : (
              <Search aria-hidden="true" />
            )}
            {t('packages.search')}
          </Button>
        </div>

        {searchResults.length > 0 && (
          <div className="-mx-6">
            <RowList label={t('packages.searchAndInstall')}>
              {searchResults.map((pkg) => (
                <Row
                  key={pkg.name}
                  title={pkg.name}
                  meta={pkg.description}
                  value={pkg.installed ? <StatusPill tone="success">{t('packages.installed')}</StatusPill> : undefined}
                  actions={
                    <span className="flex items-center gap-1">
                      {pkg.installed ? (
                        <Button size="sm" variant="ghost" className="text-destructive" loading={removeName === pkg.name} disabled={removeName === pkg.name || tx.busy} aria-label={t('packages.removeName', { name: pkg.name })} onClick={() => void handleRemovePackage(pkg.name)}>
                          {t('packages.remove')}
                        </Button>
                      ) : (
                        <Button size="sm" variant="outline" loading={installName === pkg.name} disabled={installName === pkg.name || tx.busy} aria-label={t('packages.installName', { name: pkg.name })} onClick={() => void handleInstallPackage(pkg.name)}>
                          {t('packages.install')}
                        </Button>
                      )}
                      {fleet && (
                        <Button asChild size="icon-sm" variant="ghost">
                          <Link to={fleet('builtin/package-install', { packages: pkg.name })} aria-label={t('cluster.tasks.fleet.installOnManyFor', { name: pkg.name })} title={t('cluster.tasks.fleet.installOnMany')}><ListChecks /></Link>
                        </Button>
                      )}
                    </span>
                  }
                />
              ))}
            </RowList>
            {more && <p className="px-6 pt-2 text-caption text-muted-foreground">{t('packages.searchCut', { count: searchResults.length })}</p>}
          </div>
        )}

        {/* Empty search state */}
        {searchResults.length === 0 && !searching && hasSearched && (
          <div className="text-center text-body text-muted-foreground py-6">
            {t('packages.noSearchResults')}
          </div>
        )}
      </div>
    </div>
  )
}
