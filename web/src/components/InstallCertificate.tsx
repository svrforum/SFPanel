import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { ChevronDown, Download } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { thisDevice, type Device } from '@/lib/device'
import { downloadBlob } from '@/lib/utils'

const DEVICES: Device[] = ['android', 'ios', 'windows', 'mac']

function deviceText(device: Device, t: TFunction): { name: string; steps: string } {
  switch (device) {
    case 'android': return { name: t('certificate.android.name'), steps: t('certificate.android.steps') }
    case 'ios': return { name: t('certificate.ios.name'), steps: t('certificate.ios.steps') }
    case 'windows': return { name: t('certificate.windows.name'), steps: t('certificate.windows.steps') }
    case 'mac': return { name: t('certificate.mac.name'), steps: t('certificate.mac.steps') }
  }
}

/**
 * Getting the panel's own certificate onto the device in hand: the file, and
 * what to do with it there. The other devices' ways are folded. It is the
 * authority's certificate that is handed out, which outlives the one the
 * server sends by years.
 *
 * local: that of the panel this page came from, whatever server is shown.
 */
export function InstallCertificate({ local = false, weak = false }: { local?: boolean; weak?: boolean }) {
  const { t } = useTranslation()
  const [getting, setGetting] = useState(false)
  const here = thisDevice(navigator.userAgent, navigator.maxTouchPoints)
  const others = DEVICES.filter((device) => device !== here)

  const get = async () => {
    setGetting(true)
    try {
      downloadBlob(await api.downloadCACert({ local }), 'sfpanel-ca.crt')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err))
    } finally {
      setGetting(false)
    }
  }

  return (
    <div className="space-y-3">
      <Button onClick={get} loading={getting} variant={weak ? 'weak' : 'default'}>
        <Download aria-hidden="true" />
        {t('certificate.get')}
      </Button>
      {here && <p className="text-body">{deviceText(here, t).steps}</p>}
      <details className="group">
        <summary className="inline-flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-caption font-semibold text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
          {t('certificate.others')}
          <ChevronDown aria-hidden="true" className="size-3.5 group-open:rotate-180" />
        </summary>
        <dl className="space-y-3 pt-1">
          {others.map((device) => {
            const { name, steps } = deviceText(device, t)
            return (
              <div key={device}>
                <dt className="text-caption font-semibold">{name}</dt>
                <dd className="mt-0.5 text-caption text-muted-foreground">{steps}</dd>
              </div>
            )
          })}
        </dl>
      </details>
    </div>
  )
}
