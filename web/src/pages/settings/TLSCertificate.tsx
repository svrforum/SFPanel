import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronDown } from 'lucide-react'
import { CopyBlock } from '@/components/CopyBlock'
import { InstallCertificate } from '@/components/InstallCertificate'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { useServerScope } from '@/hooks/useServerScope'
import { api } from '@/lib/api'
import { formatWhen } from '@/lib/relativeTime'
import type { TLSStatus } from '@/types/api'

// What server: in config.yaml takes to turn HTTPS on, indented as it goes there.
const TURN_ON = '  tls:\n    enabled: true'

// The panel's certificate: how to get it onto this device first, and what it
// is behind a press.
//
// Certificate material is per server, not the cluster's: each one runs its own
// authority, so looking at another server with ?node= must show, and hand out,
// that server's. The API client's withNode() carries that through the raw
// fetch of the file.
export default function TLSCertificate() {
  const { t } = useTranslation()
  const { clusterEnabled, selected } = useServerScope()
  const [status, setStatus] = useState<TLSStatus | null>(null)
  // A read that failed: the section used to vanish as if the panel served
  // plain HTTP, and the authority could not be fetched from here.
  const [loadError, setLoadError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    let cancelled = false
    api
      .getTLSStatus()
      .then((s) => {
        if (!cancelled) setStatus(s)
      })
      .catch((err: unknown) => {
        if (!cancelled) setLoadError(err instanceof Error ? err.message : String(err))
      })
    return () => {
      cancelled = true
    }
  }, [attempt])

  const retry = useCallback(() => {
    setLoadError(null)
    setAttempt((n) => n + 1)
  }, [])

  if (loadError) {
    return (
      <Card title={t('settings.tls.title')}>
        <ListLoadState loading={false} error={loadError} errorTitle={t('settings.tls.loadFailed')} onRetry={retry} />
      </Card>
    )
  }
  if (!status) return <LoadingBlock shape="form" count={2} className="mt-4" />

  if (!status.enabled) {
    // This very page came over HTTPS from the panel that has none: somebody in
    // front of it serves that.
    const proxied = window.location.protocol === 'https:' && !api.serverUrl && selected === null
    return (
      <Card title={t('settings.tls.title')}>
        {proxied ? (
          <p className="text-body">{t('settings.tls.proxied')}</p>
        ) : (
          <>
            <p className="text-body">{t('settings.tls.http')}</p>
            <CopyBlock text={TURN_ON} />
          </>
        )}
      </Card>
    )
  }

  // The panel knows its files and nothing of the ones it was given.
  if (!status.managed) {
    return (
      <Card title={t('settings.tls.title')}>
        <p className="text-body">{t('settings.tls.own')}</p>
      </Card>
    )
  }

  return (
    <Card title={t('certificate.title')}>
      {(status.days_until_renew ?? 999) <= 0 && <p className="rounded-xl bg-warning/10 p-3 text-body text-warning">{t('settings.tls.renewPending')}</p>}
      <p className="text-body text-muted-foreground">{t('certificate.body')}</p>
      <InstallCertificate />
      {clusterEnabled && <p className="text-caption text-muted-foreground">{t('certificate.cluster')}</p>}
      <p className="text-caption text-muted-foreground">{t('settings.tls.app')}</p>
      <Details status={status} />
    </Card>
  )
}

function Card({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mt-4 space-y-3 rounded-2xl bg-card p-4 md:p-6">
      <h2 className="text-heading font-semibold">{title}</h2>
      {children}
    </section>
  )
}

function Details({ status }: { status: TLSStatus }) {
  const { t } = useTranslation()
  const names = [...(status.dns_names ?? []), ...(status.ip_addresses ?? [])]
  return (
    <details className="group border-t border-border pt-1">
      <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 rounded-md text-body font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring">
        {t('settings.tls.details')}
        <ChevronDown aria-hidden="true" className="size-4 text-muted-foreground group-open:rotate-180" />
      </summary>
      <div className="space-y-5 pb-1 pt-2">
        {/* The two are told apart by name: the only fingerprint shown used to
            be the authority's, and it never matched the one the app asks an
            operator to compare. */}
        <Certificate title={t('settings.tls.served')} note={t('settings.tls.servedNote')} fingerprint={status.fingerprint} until={status.not_after}>
          {names.length > 0 && (
            <Fact label={t('settings.tls.validFor')}>
              <span className="flex flex-wrap gap-1">
                {names.map((name) => (
                  <span key={name} className="rounded bg-secondary px-1.5 py-0.5 font-mono break-all">{name}</span>
                ))}
              </span>
            </Fact>
          )}
        </Certificate>
        <Certificate title={t('settings.tls.authorityFile')} fingerprint={status.ca_fingerprint} until={status.ca_not_after}>
          {status.ca_subject && <Fact label={t('settings.tls.authority')}>{status.ca_subject}</Fact>}
        </Certificate>
        <p className="text-caption text-muted-foreground">{t('settings.tls.renewalNote')}</p>
      </div>
    </details>
  )
}

function Certificate({ title, note, fingerprint, until, children }: {
  title: string
  note?: string
  /** Absent from a server older than the field. */
  fingerprint?: string
  until?: string
  children?: ReactNode
}) {
  const { t, i18n } = useTranslation()
  return (
    <section className="space-y-2">
      <h3 className="text-body font-semibold">{title}</h3>
      {note && <p className="text-caption text-muted-foreground">{note}</p>}
      <dl className="space-y-2 text-caption">
        {fingerprint && <Fact label={t('settings.tls.fingerprint')}><code className="font-mono break-all">{fingerprint}</code></Fact>}
        {until && <Fact label={t('settings.tls.expires')}>{formatWhen(until, i18n.language)}</Fact>}
        {children}
      </dl>
    </section>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="mt-0.5">{children}</dd>
    </div>
  )
}
