import { useTranslation } from 'react-i18next'
import { ArrowUpRight } from 'lucide-react'
import { chipBase } from '@/components/docker/chip'
import { cn } from '@/lib/utils'
import type { PortChip } from '@/lib/running'

/**
 * The published ports. A link opens the service in a new tab; a port bound to
 * loopback, a UDP port and one that does not speak HTTP are words only.
 */
export function PortChips({ ports, className }: { ports: PortChip[]; className?: string }) {
  const { t } = useTranslation()
  if (ports.length === 0) return null
  return (
    <ul aria-label={t('running.port.list')} className={cn('flex flex-wrap gap-1.5', className)}>
      {ports.map((p) => {
        const label = p.proto === 'tcp' ? String(p.port) : `${p.port}/${p.proto}`
        return (
          <li key={`${p.port}/${p.proto}`}>
            {p.href ? (
              <a
                href={p.href}
                target="_blank"
                rel="noopener noreferrer"
                className={cn(chipBase, 'bg-[color-mix(in_srgb,var(--primary)_10%,var(--card))] font-semibold text-primary hover:bg-[color-mix(in_srgb,var(--primary)_15%,var(--card))] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring')}
              >
                {label}
                <ArrowUpRight className="size-3.5" aria-hidden="true" />
                <span className="sr-only"> ({t('running.port.newTab')})</span>
              </a>
            ) : (
              <span className={cn(chipBase, 'bg-secondary text-muted-foreground')}>
                {p.internal ? t('running.port.internal', { port: label }) : label}
              </span>
            )}
          </li>
        )
      })}
    </ul>
  )
}
