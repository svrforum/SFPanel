import { useTranslation } from 'react-i18next'
import { HeartPulse, Info, Loader2, MoreHorizontal, Play, RotateCw, ScrollText, Square, Terminal } from 'lucide-react'
import { ContainerLine, ContainerLines } from '@/components/docker/ContainerLine'
import { ContainerStateBadge } from '@/components/docker/ContainerStateBadge'
import { EmptyState } from '@/components/EmptyState'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { containerProblem, runningContainer } from '@/lib/running'
import { problemText } from '@/pages/running/words'
import type { ComposeService, Container } from '@/types/api'

/**
 * A stack's services, the ones that need looking at first and with the reason.
 * Its state is the service list's; its ports are its container's, which say
 * more of a port than the list's own words do.
 */
export function StackServices({ services, containers, host, busy, onAction, onHealthcheck, onInspect, onLogs, onShell }: {
  services: ComposeService[]
  containers: Container[]
  host: string | null
  /** The service something is being done to. */
  busy: string | null
  onAction: (action: 'restart' | 'stop' | 'start', service: string) => void
  onHealthcheck: (svc: ComposeService) => void
  onInspect: (svc: ComposeService) => void
  onLogs: (svc: ComposeService) => void
  onShell: (svc: ComposeService) => void
}) {
  const { t, i18n } = useTranslation()
  if (services.length === 0) return <EmptyState>{t('docker.stacks.noContainers')}</EmptyState>

  const lines = services.map((svc) => {
    const own = svc.container_id ? containers.find((c) => c.Id.startsWith(svc.container_id)) : undefined
    const c = runningContainer({
      Id: svc.container_id, Names: [svc.name], Image: svc.image, State: svc.state, Status: svc.status, Ports: own?.Ports ?? [], Created: 0, Labels: {},
      stop_requested: svc.stop_requested, start_failed: svc.start_failed, dismissed: svc.dismissed,
    }, null, host)
    return { svc, c, wrong: containerProblem(c) !== null }
  }).sort((a, b) => Number(b.wrong) - Number(a.wrong) || a.svc.name.localeCompare(b.svc.name))

  return (
    <ContainerLines label={t('docker.stacks.services')}>
      {lines.map(({ svc, c, wrong }) => {
        const working = busy === svc.name
        const up = svc.state === 'running' || svc.state === 'restarting'
        return (
          <ContainerLine
            key={svc.container_id || svc.name}
            name={svc.name}
            onOpen={svc.container_id ? () => (wrong ? onLogs(svc) : onInspect(svc)) : undefined}
            badge={<ContainerStateBadge state={svc.state} status={svc.status} stopRequested={svc.stop_requested} startFailed={svc.start_failed} dismissed={svc.dismissed} />}
            reason={problemText(c, t, i18n.language)}
            detail={svc.image.startsWith('sha256:') ? svc.image.slice(0, 19) : svc.image}
            ports={c.ports}
            actions={(
              <>
                <Button variant="outline" size="sm" disabled={!svc.container_id} onClick={() => onLogs(svc)}>
                  <ScrollText />{t('docker.containers.logs')}
                </Button>
                <Button variant="outline" size="sm" disabled={working} onClick={() => onAction(up || !wrong ? 'restart' : 'start', svc.name)}>
                  {working ? <Loader2 className="animate-spin" /> : up || !wrong ? <RotateCw /> : <Play />}
                  {up || !wrong ? t('docker.containers.restart') : t('docker.containers.start')}
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon-sm" aria-label={t('docker.containers.moreFor', { name: svc.name })} title={t('common.moreActions')}><MoreHorizontal /></Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    {up
                      ? <DropdownMenuItem disabled={working} onSelect={() => onAction('stop', svc.name)}><Square />{t('docker.containers.stop')}</DropdownMenuItem>
                      : !wrong && <DropdownMenuItem disabled={working} onSelect={() => onAction('start', svc.name)}><Play />{t('docker.containers.start')}</DropdownMenuItem>}
                    <DropdownMenuItem disabled={svc.state !== 'running' || !svc.container_id} onSelect={() => onShell(svc)}><Terminal />{t('docker.containers.shell')}</DropdownMenuItem>
                    <DropdownMenuItem disabled={!svc.container_id} onSelect={() => onInspect(svc)}><Info />{t('docker.containers.inspect')}</DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onHealthcheck(svc)}><HeartPulse />{t('compose.healthcheck.title')}</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </>
            )}
          />
        )
      })}
    </ContainerLines>
  )
}
