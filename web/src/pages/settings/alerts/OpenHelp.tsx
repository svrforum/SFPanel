import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { InstallCertificate } from '@/components/InstallCertificate'
import { api } from '@/lib/api'
import { panelAddress, sameOrigin } from './connectionText'

/**
 * Why a message's link may not open on the phone, the likeliest first. The
 * panel's own certificate is one no phone knows, and the browser inside
 * Telegram may not even offer to go on past the warning.
 */
export function OpenHelp({ address }: { address: string }) {
  const { t } = useTranslation()
  const [ownCertificate, setOwnCertificate] = useState(false)
  // Each manager has a certificate of its own, and this page can hand out only
  // that of the panel it came from.
  const here = sameOrigin(address, panelAddress(api.serverUrl, window.location.origin))
  const https = /^https:/i.test(address)

  useEffect(() => {
    if (!here || !https) return
    let left = false
    api.getTLSStatus({ local: true })
      .then((status) => { if (!left) setOwnCertificate(status.enabled && status.managed) })
      .catch(() => { /* Without an answer the certificate is not mentioned: the HTTPS tab says what failed. */ })
    return () => { left = true }
  }, [here, https])

  return (
    <ul className="space-y-3 text-body">
      <li>{t('settings.alerts.connection.open.signIn')}</li>
      <li className="break-words">{t('settings.alerts.connection.open.reach', { address })}</li>
      {https && !here && <li>{t('settings.alerts.connection.open.certificateElsewhere')}</li>}
      {https && here && ownCertificate && (
        <li className="space-y-3">
          <p>{t('settings.alerts.connection.open.certificate')}</p>
          <InstallCertificate local weak />
        </li>
      )}
    </ul>
  )
}
