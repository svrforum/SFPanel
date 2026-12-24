import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { StatusPill } from '@/components/StatusPill'
import { useServerScope } from '@/hooks/useServerScope'
import { api } from '@/lib/api'
import type { AlertConnection } from '@/types/api'
import { connectedOf } from './connectionText'
import { ConnectionSetup } from './ConnectionSetup'
import { ConnectionView } from './ConnectionView'

/**
 * Where the panel sends what it says of itself: one place for every server,
 * whichever is shown. Unlike the rules under it, which each server has and
 * watches for itself.
 */
export function ConnectionCard() {
  const { t } = useTranslation()
  const { clusterEnabled } = useServerScope()
  const [connection, setConnection] = useState<AlertConnection | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [replacing, setReplacing] = useState(false)
  const [fresh, setFresh] = useState(false)

  useEffect(() => {
    let left = false
    api.getAlertConnection()
      .then((answer) => {
        if (left) return
        setConnection(answer)
        setError(null)
      })
      .catch((err: unknown) => { if (!left) setError(err instanceof Error ? err.message : String(err)) })
    return () => { left = true }
  }, [attempt])
  const reload = useCallback(() => setAttempt((n) => n + 1), [])

  const connected = connectedOf(connection)
  const adopt = (answer: AlertConnection) => {
    setConnection(answer)
    setReplacing(false)
    setFresh(true)
  }

  return (
    <section aria-label={t('settings.alerts.connection.title')} className="space-y-5 rounded-2xl bg-card p-4 md:p-6">
      <div>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <h2 className="text-heading font-semibold">{t('settings.alerts.connection.title')}</h2>
          {clusterEnabled === true && <StatusPill tone="secondary">{t('settings.alerts.connection.shared')}</StatusPill>}
        </div>
        <p className="mt-1 text-body text-muted-foreground">{t('settings.alerts.connection.intro')}</p>
      </div>
      {error && !connection && (
        <ListLoadState loading={false} error={error} errorTitle={t('settings.alerts.connection.loadFailed')} onRetry={() => { setError(null); reload() }} />
      )}
      {!error && !connection && <LoadingBlock shape="lines" />}
      {connection && (connected && !replacing ? (
        <ConnectionView
          connection={connected}
          fresh={fresh}
          onSeen={() => setFresh(false)}
          onAnswer={(answer) => { setConnection(answer); if (!connectedOf(answer)) setFresh(false) }}
          onReload={reload}
          onReplace={() => setReplacing(true)}
        />
      ) : (
        <ConnectionSetup
          current={connected}
          sender={connection.sender ?? ''}
          onConnected={adopt}
          onCancel={connected ? () => setReplacing(false) : undefined}
        />
      ))}
    </section>
  )
}
