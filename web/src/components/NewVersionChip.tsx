import { useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { newVersionHeldBack, onNewVersionHeldBack } from '@/lib/newVersion'

/**
 * The panel was updated and this tab would have loaded the new version, were
 * it not for text that is not saved or sent yet. Said while that is so, with
 * the way to load it anyway; an edit makes the browser ask first.
 */
export function NewVersionChip() {
  const { t } = useTranslation()
  if (!useSyncExternalStore(onNewVersionHeldBack, newVersionHeldBack)) return null
  return (
    <div role="status" data-new-version className="flex max-w-full items-center gap-2 rounded-2xl bg-card py-1.5 pl-3.5 pr-1.5 shadow-float">
      <span className="min-w-0 text-body font-semibold">{t('layout.newVersion.title')}</span>
      <Button variant="weak" size="sm" className="min-h-11 md:pointer-fine:min-h-8" onClick={() => window.location.reload()}>
        {t('layout.newVersion.reload')}
      </Button>
    </div>
  )
}
