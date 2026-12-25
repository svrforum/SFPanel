import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Power } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { usePolledResource } from '@/hooks/usePolledResource'
import { useConfirm } from '@/components/ConfirmDialog'
import ResourceStatus from '@/components/ResourceStatus'
import { ListLoadState } from '@/components/ListLoadState'
import { Button } from '@/components/ui/button'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { useLockoutGuard } from './useLockoutGuard'

const loadStatus = () => api.getFirewallStatus()

/**
 * Whether the firewall is on, what that means for the ports, and the switch:
 * the first line of the pages of the firewall. `line` is that line, `turnOff`
 * the item for the page's menu, `dialog` what a refusal opens. Nothing is said
 * to be managed before the server has answered: a Proxmox host that answers
 * late showed buttons it would refuse.
 */
export function useFirewallSwitch(onChanged: () => void) {
  const { t } = useTranslation()
  const confirm = useConfirm()
  const resource = usePolledResource(loadStatus, 60_000)
  const { data: status, retry } = resource
  const [turning, setTurning] = useState(false)
  const { handleLockoutError, clearLockout, lockoutDialog } = useLockoutGuard()
  const managed = !!status && status.installed !== false && (status.manager ?? 'ufw') === 'ufw'
  const active = managed && status.active

  const changed = useCallback(() => { retry(); onChanged() }, [retry, onChanged])

  const turnOn = async (force = false): Promise<void> => {
    setTurning(true)
    try {
      await api.enableFirewall(force)
      clearLockout()
      toast.success(t('firewall.status.turnedOn'))
      changed()
    } catch (err: unknown) {
      const allowed = async (ports: string[]) => {
        try {
          for (const port of ports) await api.addFirewallRule({ action: 'allow', port, protocol: 'tcp', from: 'any', to: '', comment: '' })
          await turnOn()
        } catch (e) {
          toast.error(e instanceof Error ? e.message : t('common.error'))
        }
      }
      if (!handleLockoutError(err, () => turnOn(true), allowed)) toast.error(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setTurning(false)
    }
  }

  const askOn = async () => {
    if (await confirm({ title: t('firewall.status.enableTitle'), description: t('firewall.status.enableConfirm'), confirmLabel: t('firewall.status.enable') })) await turnOn()
  }
  const askOff = async () => {
    if (!await confirm({ title: t('firewall.status.disableTitle'), description: t('firewall.status.disableConfirm'), confirmLabel: t('firewall.status.disable'), danger: true })) return
    try {
      await api.disableFirewall()
      toast.success(t('firewall.status.turnedOff'))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('common.error'))
    }
    changed()
  }

  const says = !status ? null
    : status.manager === 'pve-firewall' ? t('firewall.managedByPve')
    : !managed ? t('firewall.status.notInstalledHint')
    : !active ? t('firewall.status.off')
    : status.default_incoming === 'allow' ? t('firewall.status.onButOpen') : t('firewall.status.on')

  const line = resource.error && !status ? (
    <ListLoadState loading={false} error={resource.message || t('common.error')} errorTitle={t('firewall.status.loadError')} onRetry={retry} />
  ) : says && (
    <>
      <ResourceStatus resource={resource} />
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl bg-card px-4 py-3">
        <p className="min-w-0 flex-1 basis-56 text-body">{says}</p>
        {managed && !active && <Button size="sm" loading={turning} onClick={() => void askOn()}>{t('firewall.status.enable')}</Button>}
      </div>
    </>
  )

  return {
    status, managed, active, line, dialog: lockoutDialog,
    turnOff: active ? <DropdownMenuItem variant="destructive" onSelect={() => void askOff()}><Power />{t('firewall.status.disableTitle')}</DropdownMenuItem> : undefined,
  }
}
