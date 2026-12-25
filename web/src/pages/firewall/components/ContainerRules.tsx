import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useConfirm } from '@/components/ConfirmDialog'
import { Row, RowList } from '@/components/RowList'
import { StatusPill } from '@/components/StatusPill'
import { Button } from '@/components/ui/button'

type ContainerRule = Awaited<ReturnType<typeof api.getDockerFirewall>>['rules'][number]

/** The rules over containers' ports, which ufw does not list; nothing where there are none. */
export function ContainerRules() {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const [rules, setRules] = useState<ContainerRule[]>([])
  // Without Docker, or on a server that cannot say, there is nothing to add to the page.
  const read = useCallback(() => { api.getDockerFirewall().then((d) => setRules(d.rules ?? []), () => {}) }, [])
  useEffect(() => { read() }, [read])

  const remove = async (rule: ContainerRule) => {
    if (!await confirm({
      title: t('firewall.docker.deleteTitle', { number: rule.number }),
      description: t('firewall.docker.deleteConfirm', {
        port: rule.port, protocol: rule.protocol.toUpperCase(), source: rule.source || t('firewall.rules.any'),
        action: rule.action === 'drop' ? t('firewall.docker.drop') : t('firewall.docker.accept'),
      }),
      confirmLabel: t('firewall.docker.deleteRule'),
      danger: true,
    })) return
    try {
      await api.deleteDockerUserRule(rule.number)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('common.error'))
    }
    read()
  }

  if (rules.length === 0) return null
  const stale = rules.filter((r) => r.stale).length
  return (
    <section className="space-y-2">
      <h2 className="px-1 text-body font-semibold">{t('firewall.docker.rules')}</h2>
      {stale > 0 && (
        <div role="alert" className="flex items-start gap-2 rounded-xl bg-warning/10 p-3 text-body text-warning">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>{t('firewall.docker.staleBanner', { count: stale })}</span>
        </div>
      )}
      <RowList label={t('firewall.docker.rules')}>
        {rules.map((rule) => (
          <Row
            key={rule.number}
            title={<>{rule.port} <span className="text-caption font-normal uppercase text-muted-foreground">{rule.protocol}</span></>}
            value={rule.stale ? <StatusPill tone="warning">{t('firewall.docker.stale')}</StatusPill> : rule.action === 'drop' ? t('firewall.docker.drop') : t('firewall.docker.accept')}
            meta={rule.source || t('firewall.ports.anyone')}
            actions={<Button variant="ghost" size="icon-sm" className="text-destructive" title={t('firewall.docker.deleteRule')} aria-label={t('firewall.docker.deleteRule')} onClick={() => void remove(rule)}><Trash2 /></Button>}
          />
        ))}
      </RowList>
    </section>
  )
}
