import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { ChevronDown, ChevronRight, ListChecks, RefreshCw } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { CODE_MESSAGES } from '@/lib/codeMessages'
import { formatWhen } from '@/lib/relativeTime'
import { toastWarnings } from '@/lib/warnings'
import type { PackageUpdate } from '@/types/api'
import { Button } from '@/components/ui/button'
import { Row, RowList } from '@/components/RowList'
import { StatusPill } from '@/components/StatusPill'
import { useConfirm } from '@/components/ConfirmDialog'
import { useNow } from '@/hooks/useNow'
import { useFleetRunHref } from '@/hooks/useServerLinks'
import { useServerScope } from '@/hooks/useServerScope'
import type { AptTransactions } from '@/pages/packages/useAptTransaction'

const OLD_LIST_DAYS = 7
/** Names that stop more than their own service: Docker takes every container with it, a kernel waits for a restart. */
const DOCKER = /^(docker-ce|docker\.io|containerd(\.io)?)$/
const KERNEL = /^(linux-(image|generic|headers-generic)|proxmox-kernel|pve-kernel)/

/**
 * What can be updated on this server, by the lists it already has, and since
 * when a restart is owed: the first thing on the page, and nothing to press
 * for it. An upgrade is a package transaction (useAptTransaction): apt runs in
 * a unit of its own on the server and the dialog streams it.
 */
export function SystemUpdatesCard({ tx }: { tx: AptTransactions }) {
  const { t, i18n } = useTranslation()
  const confirm = useConfirm()
  const fleet = useFleetRunHref()
  const { href } = useServerScope()
  const now = useNow(60_000)
  // Null until known: an older server says nothing before it is asked to check.
  const [updates, setUpdates] = useState<PackageUpdate[] | null>(null)
  const [listsAt, setListsAt] = useState<string | null>(null)
  const [rebootSince, setRebootSince] = useState<string | null>(null)
  // Repositories the last check could not read: "up to date" is then not known.
  const [unread, setUnread] = useState(0)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [open, setOpen] = useState(false)
  const [checking, setChecking] = useState(false)
  const [upgradingHere, setUpgradingHere] = useState(false)
  // Any transaction holds the buttons; the label is an upgrade's own.
  const busy = tx.busy
  const upgrading = upgradingHere || tx.running?.kind === 'upgrade'

  // The answer to the first question must not come after a check's and undo it.
  const asked = useRef(0)
  const read = useCallback(async () => {
    const mine = ++asked.current
    try {
      const data = await api.getPendingUpdates()
      if (mine !== asked.current || !Array.isArray(data.updates)) return
      setUpdates(data.updates)
      setListsAt(data.lists_at ?? null)
      setRebootSince(data.reboot_required_since ?? null)
      setSelected(new Set())
    } catch {
      // An older server, or apt busy: the check below is still there to press.
    }
  }, [])
  useEffect(() => { void read() }, [read])

  const check = async () => {
    setChecking(true)
    asked.current++
    try {
      const data = await api.checkUpdates()
      setUpdates(data.updates ?? [])
      setListsAt(data.last_checked || new Date().toISOString())
      setUnread((data.warnings ?? []).length)
      setSelected(new Set())
      // A repository that could not be refreshed, while the others were:
      // Proxmox's enterprise repository without a subscription.
      toastWarnings(data.warnings, t)
    } catch (err: unknown) {
      const code = err instanceof Error ? (err as Error & { code?: string }).code : undefined
      if (code && CODE_MESSAGES[code]) {
        toast.error((err as Error).message)
        if (code === 'APT_TRANSACTION_RUNNING') tx.refresh()
      } else {
        const message = err instanceof Error ? err.message : ''
        toast.error(message ? `${t('packages.checkUpdatesFailed')}: ${message}` : t('packages.checkUpdatesFailed'))
      }
    } finally {
      setChecking(false)
    }
  }

  const list = [...(updates ?? [])].sort((a, b) => Number(!!b.security) - Number(!!a.security) || a.name.localeCompare(b.name))
  const security = list.filter((p) => p.security).length

  const upgrade = async (names?: string[]) => {
    const taken = names ? list.filter((p) => names.includes(p.name)) : list
    const ok = await confirm({
      title: names ? t('packages.updateSomeTitle', { count: taken.length }) : t('packages.updateAllTitle', { count: taken.length }),
      description: [
        t('packages.updateDesc'),
        taken.some((p) => DOCKER.test(p.name)) && t('packages.updateHasDocker'),
        taken.some((p) => KERNEL.test(p.name)) && t('packages.updateHasKernel'),
      ].filter(Boolean).join(' '),
      confirmLabel: t('packages.updateAction'),
    })
    if (!ok) return
    setUpgradingHere(true)
    try {
      const done = await tx.upgrade(names ?? [])
      if (done?.result === 'success') await read()
    } finally {
      setUpgradingHere(false)
    }
  }

  const toggle = (name: string) => setSelected((prev) => {
    const next = new Set(prev)
    if (!next.delete(name)) next.add(name)
    return next
  })

  const age = listsAt ? Math.floor((now - new Date(listsAt).getTime()) / 86_400_000) : 0
  const from = listsAt && (age >= OLD_LIST_DAYS ? t('packages.listOld', { count: age }) : t('packages.listFrom', { when: formatWhen(listsAt, i18n.language, now) }))
  const says = updates === null ? t('packages.neverChecked')
    : list.length > 0 ? t('packages.updatesCount', { count: list.length })
    : unread > 0 ? t('packages.nothingInWhatWasRead', { count: unread }) : t('packages.allCurrent')

  return (
    <section aria-labelledby="packages-updates-title" className="space-y-3">
      {rebootSince && (
        <p className="rounded-2xl bg-warning/10 px-4 py-3 text-body">
          {t('packages.rebootOwed', { when: formatWhen(rebootSince, i18n.language, now) })}{' '}
          <Link to={fleet ? fleet('builtin/reboot') : href('/terminal')} className="font-semibold text-primary hover:underline">{fleet ? t('packages.restartServer') : t('packages.openTerminal')}</Link>
        </p>
      )}
      <div className="space-y-4 rounded-2xl bg-card p-5">
        <div>
          <h3 id="packages-updates-title" className="text-heading font-semibold">{says}</h3>
          {(security > 0 || from) && <p className="mt-0.5 text-body text-muted-foreground">{[security > 0 && t('packages.securityCount', { count: security }), from].filter(Boolean).join(' · ')}</p>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {list.length > 0 && (selected.size > 0
            ? <Button loading={upgrading} disabled={busy || checking} onClick={() => void upgrade([...selected])}>{t('packages.updateSome', { count: selected.size })}</Button>
            : <Button loading={upgrading} disabled={busy || checking} onClick={() => void upgrade()}>{t('packages.updateAll')}</Button>)}
          <Button variant="outline" loading={checking} disabled={checking || busy} onClick={() => void check()}>{!checking && <RefreshCw />}{updates === null ? t('packages.checkNow') : t('packages.checkAgain')}</Button>
          {fleet && <Button asChild variant="ghost"><Link to={fleet('builtin/package-update')}><ListChecks />{t('cluster.tasks.fleet.updateOnMany')}</Link></Button>}
        </div>
        {list.length > 0 && (
          <div>
            <Button variant="ghost" size="sm" className="-ml-2 text-muted-foreground" aria-expanded={open} onClick={() => setOpen(!open)}>
              {open ? <ChevronDown /> : <ChevronRight />}{t('packages.whatChanges')}
            </Button>
            {open && (
              <div className="-mx-5 -mb-5 mt-1 border-t border-border">
                <RowList label={t('packages.whatChanges')}>
                  {list.map((p) => (
                    <Row
                      key={p.name}
                      lead={<input type="checkbox" className="size-4 accent-primary" checked={selected.has(p.name)} onChange={() => toggle(p.name)} aria-label={p.name} />}
                      title={p.name}
                      value={p.security ? <StatusPill tone="warning">{t('packages.security')}</StatusPill> : undefined}
                      meta={p.current_version ? `${p.current_version} → ${p.new_version}` : p.new_version}
                    />
                  ))}
                </RowList>
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  )
}
