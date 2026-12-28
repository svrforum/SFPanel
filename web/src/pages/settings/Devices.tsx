import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Monitor, Smartphone } from 'lucide-react'
import { api, type ApiError } from '@/lib/api'
import type { LoginDevice } from '@/types/api'
import { formatWhen, relativeSince } from '@/lib/relativeTime'
import { describeUserAgent } from '@/lib/userAgent'
import { useConfirm } from '@/components/ConfirmDialog'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'

const said = (err: unknown) => (err instanceof Error ? err.message : String(err))

/** Where the account is signed in, this browser first, each with the way to sign it out. */
export default function Devices() {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const [list, setList] = useState<LoginDevice[] | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  // A login's id while it is signed out, 'others' for all of them.
  const [ending, setEnding] = useState<string | null>(null)

  const load = useCallback(() => {
    api.getLoginDevices().then((d) => {
      setLoadError(null)
      setList([...d].sort((a, b) => Number(b.current) - Number(a.current) || b.last_seen_at.localeCompare(a.last_seen_at)))
    }, (err: unknown) => setLoadError(said(err)))
  }, [])
  useEffect(() => { load() }, [load])

  const nameOf = (d: LoginDevice) => {
    const { browser, system } = describeUserAgent(d.user_agent)
    return [browser, system].filter(Boolean).join(' · ') || t('settings.devices.unknown')
  }

  const end = async (what: string, run: () => Promise<unknown>, done: string) => {
    setEnding(what)
    try {
      await run()
      toast.success(done)
    } catch (err: unknown) {
      // Gone already: the list read below says so.
      if ((err as ApiError).code !== 'NOT_FOUND') toast.error(t('settings.devices.failed'), { description: said(err) })
    } finally {
      setEnding(null)
      load()
    }
  }
  const endOthers = async () => {
    if (!(await confirm({
      title: t('settings.devices.askOthers'),
      description: t('settings.devices.askOthersBody'),
      confirmLabel: t('settings.devices.endOthers'),
      danger: true,
    }))) return
    await end('others', () => api.endOtherLoginDevices(), t('settings.devices.endedOthers'))
  }

  return (
    <section aria-labelledby="devices-title" className="mt-4 rounded-2xl bg-card p-4 md:p-6">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1 basis-60">
          <h2 id="devices-title" className="text-heading font-semibold">{t('settings.devices.title')}</h2>
          <p className="mt-0.5 text-body text-muted-foreground">{t('settings.devices.about')}</p>
        </div>
        {list && list.filter((d) => !d.current).length > 1 && list.some((d) => d.current) && (
          <Button variant="outline" onClick={endOthers} loading={ending === 'others'} disabled={ending !== null}>{t('settings.devices.endOthers')}</Button>
        )}
      </div>
      {list === null ? (
        <div className="mt-3">
          <ListLoadState loading={!loadError} error={loadError} errorTitle={t('settings.devices.loadFailed')} onRetry={() => { setLoadError(null); load() }} skeletonCount={1} />
        </div>
      ) : (
        <ul className="mt-3 divide-y divide-border">
          {list.map((d) => {
            const name = nameOf(d)
            const Icon = describeUserAgent(d.user_agent).phone ? Smartphone : Monitor
            return (
              <li key={d.id} className="flex items-center gap-3 py-3 last:pb-0">
                <Icon aria-hidden="true" className="h-5 w-5 shrink-0 text-muted-foreground" />
                <div className="min-w-0 flex-1">
                  <p className="text-body font-medium">{name}</p>
                  <p className="mt-0.5 break-words text-caption text-muted-foreground" title={d.signed_in_at && t('settings.devices.signedIn', { when: formatWhen(d.signed_in_at, i18n.language) })}>
                    {[d.current ? t('settings.devices.current') : t('settings.devices.lastUsed', { ago: relativeSince(d.last_seen_at, i18n.language) }), d.ip].filter(Boolean).join(' · ')}
                  </p>
                </div>
                {!d.current && (
                  <Button variant="ghost" size="sm" aria-label={t('settings.devices.endNamed', { name })} loading={ending === d.id} disabled={ending !== null}
                    onClick={() => void end(d.id, () => api.endLoginDevice(d.id), t('settings.devices.ended', { name }))}>
                    {t('settings.devices.end')}
                  </Button>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
