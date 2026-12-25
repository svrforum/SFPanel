import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { chipBase } from '@/components/docker/chip'
import { StatusPill } from '@/components/StatusPill'
import { cn } from '@/lib/utils'

/** The containers that use an image, a volume or a network, each leading to it; a word where there are none. */
export function UsagePill({ inUse, usedBy }: { inUse: boolean; usedBy?: string[] }) {
  const { t } = useTranslation()
  if (!inUse) return <StatusPill tone="secondary">{t('docker.unused')}</StatusPill>
  if (!usedBy?.length) return <StatusPill tone="success">{t('docker.inUse')}</StatusPill>
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {usedBy.map((used) => {
        const name = used.replace(/^\//, '')
        return <Link key={used} to={`/docker/containers?search=${encodeURIComponent(name)}`} className={cn(chipBase, 'bg-secondary break-all text-foreground outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring')}>{name}</Link>
      })}
    </div>
  )
}
