import { containerNeedsAttention } from '@/lib/containerState'
import { useTranslation } from 'react-i18next'

export function ContainerStateBadge({ state, status = '', stopRequested, startFailed, dismissed }: { state: string; status?: string; stopRequested?: boolean; startFailed?: boolean; dismissed?: boolean }) {
  const { t } = useTranslation()
  const unhealthy = /unhealthy/i.test(status)
  const starting = /health:\s*starting/i.test(status)
  const attention = containerNeedsAttention(state, status, stopRequested, startFailed, dismissed)
  // An exit nobody asked for has a word of its own: "exited" alone reads as a job that is done.
  const label = unhealthy ? 'unhealthy' : starting ? 'starting' : attention && state === 'exited' ? 'crashed' : state.toLowerCase()
  const color = attention ? 'bg-destructive/10 text-destructive' : starting || state === 'paused' ? 'bg-warning/10 text-warning' : state === 'running' ? 'bg-success/10 text-success' : 'bg-secondary text-muted-foreground'
  // The longest of them does not fit its column in the container table, which cuts what is too long.
  const shape = startFailed ? 'rounded-2xl whitespace-normal text-center' : 'rounded-full'
  return <span title={status} className={`inline-flex items-center px-2 py-1 text-caption font-medium ${shape} ${color}`}>{startFailed ? t('docker.improvements.state.startFailed') : t(`docker.improvements.state.${label}`, label)}</span>
}
