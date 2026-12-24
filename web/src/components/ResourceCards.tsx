import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Cpu, HardDrive, MemoryStick, Network } from 'lucide-react'
import MetricsCard from '@/components/MetricsCard'
import type { LiveMetrics } from '@/hooks/useLiveMetrics'
import { rootFilesystem, worstFilesystem } from '@/lib/filesystems'
import { formatBytes } from '@/lib/utils'
import type { Filesystem } from '@/types/api'

/** How busy and how full one server is, in four cards that each lead to what makes it so. */
export function ResourceCards({ live, filesystems }: { live: LiveMetrics; filesystems: Filesystem[] | undefined }) {
  const { t } = useTranslation()
  const { metrics, rate, fresh } = live
  const worst = useMemo(() => worstFilesystem(filesystems), [filesystems])
  const root = useMemo(() => rootFilesystem(filesystems), [filesystems])
  const diskPercent = worst?.use_percent ?? metrics?.disk_percent
  const diskDescription = worst ? `${worst.mount_point} · ${formatBytes(worst.used)} / ${formatBytes(worst.size)}` : metrics ? `/ · ${formatBytes(metrics.disk_used)} / ${formatBytes(metrics.disk_total)}` : undefined

  return (
    <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
      <MetricsCard title={t('dashboard.cpuUsage')} value={metrics ? `${metrics.cpu.toFixed(1)}%` : '—'} percent={metrics?.cpu} to="/processes" icon={<Cpu className="size-4" />} description={t('dashboard.openProcesses')} />
      <MetricsCard title={t('dashboard.memory')} value={metrics ? `${metrics.mem_percent.toFixed(1)}%` : '—'} percent={metrics?.mem_percent} to="/processes" icon={<MemoryStick className="size-4" />}
        description={metrics ? `${formatBytes(metrics.mem_used)} / ${formatBytes(metrics.mem_total)}${metrics.mem_arc ? ` · ${t('dashboard.zfsCache', { size: formatBytes(metrics.mem_arc) })}` : ''}` : undefined}
        subLabel={t('dashboard.swap')} subValue={metrics ? metrics.swap_total > 0 ? `${formatBytes(metrics.swap_used)} / ${formatBytes(metrics.swap_total)}` : t('dashboard.swapDisabled') : undefined} />
      <MetricsCard title={t('dashboard.disk')} value={diskPercent != null ? `${diskPercent.toFixed(1)}%` : '—'} percent={diskPercent} to="/disk/filesystems" icon={<HardDrive className="size-4" />} description={diskDescription}
        subLabel={worst?.mount_point !== '/' && root ? '/' : undefined} subValue={root ? `${root.use_percent.toFixed(1)}%` : undefined} />
      <MetricsCard title={t('dashboard.network')} value={rate && fresh ? `↑ ${formatBytes(rate.sent)}/s\n↓ ${formatBytes(rate.recv)}/s` : '—'} to="/network/interfaces" icon={<Network className="size-4" />} description={t(rate && fresh ? 'dashboard.networkRate' : 'dashboard.waitingRate')} />
    </div>
  )
}
