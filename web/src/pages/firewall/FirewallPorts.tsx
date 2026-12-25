import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ChevronDown, ChevronRight, Plus, ShieldBan, ShieldCheck } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useServerScope } from '@/hooks/useServerScope'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/EmptyState'
import { ListLoadState } from '@/components/ListLoadState'
import { LoadingBlock } from '@/components/LoadingBlock'
import { PageActions } from '@/components/PageActions'
import ResourceStatus from '@/components/ResourceStatus'
import { Row, RowList } from '@/components/RowList'
import { SearchField } from '@/components/SearchField'
import { filterPortRows, isContainerPort, portGroups, reachOf } from '@/components/portmap/portRows'
import type { PortMapRow } from '@/types/api'
import { AddPortRuleDialog, type PortRuleTarget } from './AddPortRuleDialog'
import { ContainerRuleDialog } from './components/ContainerRuleDialog'
import { useFirewallSwitch } from './useFirewallSwitch'

const loadPorts = () => api.getPortMap()
const targetOf = (r: PortMapRow): PortRuleTarget => ({ port: r.port, proto: r.proto === 'udp' ? 'udp' : 'tcp' })

/**
 * Every port something listens on, with one answer each: who can connect. The
 * ones that can be reached come first; what is closed, and what the server
 * keeps to itself, wait behind a line. A program's port is opened and closed
 * with a ufw rule, a container's with a rule of its own (ContainerRuleDialog).
 */
export default function FirewallPorts() {
  const { t } = useTranslation()
  const { href } = useServerScope()
  const ports = usePolledResource(loadPorts, 60_000)
  const { retry } = ports
  const firewall = useFirewallSwitch(retry)
  const [search, setSearch] = useState('')
  const [opened, setOpened] = useState({ blocked: false, local: false })
  const [ruleFor, setRuleFor] = useState<PortRuleTarget | null>(null)
  const [blockFor, setBlockFor] = useState<PortRuleTarget | null>(null)
  const [busy, setBusy] = useState<string | null>(null)

  const unblock = async (r: PortMapRow) => {
    setBusy(`${r.proto}/${r.port}`)
    try {
      const { rules } = await api.getDockerFirewall()
      const rule = (rules ?? []).find((x) => !x.stale && x.port === r.port && x.protocol === r.proto && x.action === 'drop' && !x.source)
      if (rule) await api.deleteDockerUserRule(rule.number)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setBusy(null)
      retry()
    }
  }

  const reachText = (r: PortMapRow) => ({
    anyone: t('firewall.ports.anyone'),
    only: t('firewall.ports.only', { from: (r.reach_from ?? []).join(', ') }),
    blocked: t('firewall.ports.blocked'),
    local: t('firewall.docker.localOnly'),
    unknown: t('firewall.ports.unknown'),
  })[reachOf(r)]

  const action = (r: PortMapRow): ReactNode => {
    const reach = reachOf(r)
    if (reach === 'local') return undefined
    const { port, proto } = targetOf(r)
    const name = { port, proto: proto.toUpperCase() }
    if (isContainerPort(r)) {
      return reach === 'blocked'
        ? <Button variant="ghost" size="sm" loading={busy === `${r.proto}/${r.port}`} aria-label={t('firewall.ports.unblockFor', name)} onClick={() => void unblock(r)}><ShieldCheck />{t('firewall.ports.unblock')}</Button>
        : <Button variant="ghost" size="sm" aria-label={t('firewall.ports.blockFor', name)} onClick={() => setBlockFor(targetOf(r))}><ShieldBan />{t('firewall.docker.blockPort')}</Button>
    }
    if (!firewall.managed) return undefined
    return <Button variant="ghost" size="sm" aria-label={t('firewall.ports.addRuleFor', name)} onClick={() => setRuleFor(targetOf(r))}><Plus />{t('firewall.ports.addRule')}</Button>
  }

  // The same container comes once for each address it publishes on.
  const holder = (r: PortMapRow): ReactNode => {
    const containers = (r.containers ?? []).filter((c, i, all) => all.findIndex((x) => x.id === c.id) === i)
    if (containers.length === 0) return r.process?.name ?? ''
    return containers.map((c, i) => (
      <span key={c.id}>{i > 0 && ', '}<Link to={href(`/docker/containers?container=${encodeURIComponent(c.id)}`)} className="rounded-sm text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">{c.name}</Link></span>
    ))
  }

  const list = (rows: PortMapRow[], label: string) => (
    <RowList label={label}>
      {rows.map((r) => (
        <Row
          key={`${r.proto}/${r.port}`}
          title={<>{r.port} <span className="text-caption font-normal uppercase text-muted-foreground">{r.proto}</span></>}
          value={<span className="text-caption text-muted-foreground">{reachText(r)}</span>}
          meta={holder(r)}
          actions={action(r)}
        />
      ))}
    </RowList>
  )

  const all = ports.data ?? []
  const q = search.trim()
  const found = filterPortRows(all, q)
  const groups = portGroups(found)
  const fold = (key: 'blocked' | 'local', label: string) => groups[key].length > 0 && (
    <div>
      <Button variant="ghost" size="sm" className="text-muted-foreground" aria-expanded={opened[key]} onClick={() => setOpened((o) => ({ ...o, [key]: !o[key] }))}>
        {opened[key] ? <ChevronDown /> : <ChevronRight />}{label}
      </Button>
      {opened[key] && <div className="mt-1">{list(groups[key], label)}</div>}
    </div>
  )

  return (
    <div className="space-y-3">
      <PageActions menu={firewall.turnOff} />
      <h2 className="sr-only">{t('firewall.tabs.ports')}</h2>
      {firewall.line}
      {ports.error && !ports.data ? (
        <ListLoadState loading={false} error={ports.message || t('firewall.portmap.loadFailed')} errorTitle={t('firewall.portmap.loadFailed')} onRetry={retry} />
      ) : !ports.data ? <LoadingBlock shape="rows" /> : (
        <>
          <ResourceStatus resource={ports} />
          <SearchField label={t('firewall.ports.search')} value={search} onChange={setSearch} />
          {q ? (
            found.length > 0 ? list([...groups.open, ...groups.blocked, ...groups.local], t('firewall.tabs.ports'))
              : <EmptyState>{/^\d+$/.test(q) ? t('firewall.ports.nothingListens', { port: q }) : t('firewall.ports.noMatch', { q })}</EmptyState>
          ) : (
            <>
              {groups.open.length > 0 ? list(groups.open, t('firewall.tabs.ports')) : <EmptyState>{t('firewall.ports.none')}</EmptyState>}
              {fold('blocked', t('firewall.ports.blockedCount', { count: groups.blocked.length }))}
              {fold('local', t('firewall.ports.localCount', { count: groups.local.length }))}
            </>
          )}
        </>
      )}
      <AddPortRuleDialog target={ruleFor} onClose={() => setRuleFor(null)} onAdded={retry} />
      <ContainerRuleDialog target={blockFor} onClose={() => setBlockFor(null)} onAdded={retry} />
      {firewall.dialog}
    </div>
  )
}
