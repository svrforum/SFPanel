import { useTranslation } from 'react-i18next'
import { useServerScope } from '@/hooks/useServerScope'

// What a session is called: its folder.
const SESSION = 'api-server'

/**
 * What a message looks like and what it gives away, before the first one is
 * sent: names of folders and containers go through somebody else's servers.
 */
export function MessageExample({ lang }: { lang?: 'ko' | 'en' }) {
  const { t } = useTranslation()
  // The words of the message are in its own language, which need not be this page's.
  const { t: say } = useTranslation(undefined, { lng: lang })
  const { clusterEnabled, currentName } = useServerScope()
  return (
    <figure className="max-w-md space-y-2">
      <figcaption className="text-caption font-medium text-muted-foreground">{t('settings.alerts.connection.send.example')}</figcaption>
      <div className="space-y-2 rounded-2xl bg-secondary/60 p-3">
        <p className="text-body break-words">
          {clusterEnabled && currentName && <><code className="font-mono text-caption">{currentName}</code> · </>}
          <code className="font-mono text-caption">{SESSION}</code> · {say('home.session.permission')}
        </p>
        <p className="rounded-lg bg-card py-1.5 text-center text-caption font-semibold text-primary">{say('settings.alerts.connection.send.open')}</p>
      </div>
      <p className="text-caption text-muted-foreground">{t('settings.alerts.connection.send.privacy')}</p>
    </figure>
  )
}
