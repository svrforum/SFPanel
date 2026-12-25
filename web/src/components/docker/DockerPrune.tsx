import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { formatBytes } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

export type PruneKind = 'images' | 'volumes' | 'networks' | 'containers'
const KINDS: PruneKind[] = ['images', 'volumes', 'networks', 'containers']

/** What Docker calls a volume nobody named: 64 hexadecimal digits. */
const UNNAMED_VOLUME = /^[0-9a-f]{64}$/
const OWN_NETWORKS = ['bridge', 'host', 'none']

interface Counts {
  images?: number
  volumes?: number
  networks?: number
  /** Their names: a stopped container may be one somebody means to start again. */
  containers?: string[]
}

/** What each line would take, counted by the rule the server cleans up by. A list that could not be read has no number. */
async function count(): Promise<Counts> {
  const [images, volumes, networks, containers] = await Promise.allSettled([api.getImages(), api.getVolumes(), api.getNetworks(), api.getContainers()])
  return {
    images: images.status === 'fulfilled' ? (images.value ?? []).filter((i) => !i.in_use && (i.RepoTags ?? []).every((tag) => tag === '<none>:<none>')).length : undefined,
    volumes: volumes.status === 'fulfilled' ? (volumes.value ?? []).filter((v) => !v.in_use && UNNAMED_VOLUME.test(v.Name)).length : undefined,
    networks: networks.status === 'fulfilled' ? (networks.value ?? []).filter((n) => !n.in_use && n.Scope === 'local' && !OWN_NETWORKS.includes(n.Name)).length : undefined,
    containers: containers.status === 'fulfilled' ? (containers.value ?? []).filter((c) => ['exited', 'created', 'dead'].includes(c.State)).map((c) => (c.Names?.[0] ?? c.Id.slice(0, 12)).replace(/^\//, '')) : undefined,
  }
}

/**
 * The one clean-up, opened from the page of what it is for, with that line
 * ticked. It says how many of each there are and what goes with them, so it is
 * the question as well: its button asks no second one.
 */
export default function DockerPrune({ open, onOpenChange, only }: { open: boolean; onOpenChange: (open: boolean) => void; only: PruneKind }) {
  const { t } = useTranslation()
  const [chosen, setChosen] = useState<Set<PruneKind>>(() => new Set([only]))
  const [counts, setCounts] = useState<Counts>({})
  const [pruning, setPruning] = useState(false)
  const [report, setReport] = useState<string[]>([])

  useEffect(() => {
    if (!open) return
    let current = true
    setChosen(new Set([only]))
    setReport([])
    setCounts({})
    void count().then((c) => { if (current) setCounts(c) })
    return () => { current = false }
  }, [open, only])

  const sizeOf = (kind: PruneKind) => (kind === 'containers' ? counts.containers?.length : counts[kind])

  const handlePrune = async () => {
    setPruning(true)
    const results: string[] = []
    let failed = false
    const actions = { containers: () => api.pruneContainers(), images: () => api.pruneImages(), volumes: () => api.pruneVolumes(), networks: () => api.pruneNetworks() }
    try {
      for (const kind of KINDS) {
        if (!chosen.has(kind)) continue
        try {
          const result = await actions[kind]()
          results.push(`${t(`docker.sidebar.${kind}`)}: ${result.deleted} · ${formatBytes(result.space_reclaimed || 0)}`)
        } catch (err) {
          failed = true
          results.push(`${t(`docker.sidebar.${kind}`)}: ${err instanceof Error ? err.message : String(err)}`)
        }
      }
      setReport(results)
      if (failed) toast.error(t('docker.improvements.partialPrune'))
      else toast.success(t('docker.prune.success'))
      setCounts(await count())
    } finally {
      window.dispatchEvent(new Event('docker-resources-changed'))
      setPruning(false)
    }
  }

  const line = (kind: PruneKind) => {
    const n = sizeOf(kind)
    if (n === undefined) return { label: t(`docker.sidebar.${kind}`), note: '' }
    return {
      images: { label: t('docker.prune.images', { count: n }), note: t('docker.prune.imagesNote') },
      volumes: { label: t('docker.prune.volumes', { count: n }), note: t('docker.prune.volumesNote') },
      networks: { label: t('docker.prune.networks', { count: n }), note: t('docker.prune.networksNote') },
      containers: { label: t('docker.prune.containers', { count: n }), note: counts.containers?.join(', ') ?? '' },
    }[kind]
  }
  const nothing = [...chosen].every((kind) => sizeOf(kind) === 0)

  return (
    <Dialog open={open} onOpenChange={(value) => { if (!pruning) onOpenChange(value) }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('docker.prune.title')}</DialogTitle>
          <DialogDescription>{t('docker.prune.kept')}</DialogDescription>
        </DialogHeader>
        {report.length > 0 && <ul role="status" className="space-y-1 break-words text-body">{report.map((text) => <li key={text}>{text}</li>)}</ul>}
        <div className="space-y-1">
          {KINDS.map((kind) => {
            const { label, note } = line(kind)
            return (
              <label key={kind} className="flex min-h-11 cursor-pointer items-start gap-3 py-2">
                <input
                  type="checkbox"
                  disabled={pruning}
                  checked={chosen.has(kind)}
                  onChange={(e) => setChosen((prev) => { const next = new Set(prev); if (e.target.checked) next.add(kind); else next.delete(kind); return next })}
                  className="mt-0.5 size-4 shrink-0 rounded outline-none focus-visible:ring-2 focus-visible:ring-ring"
                />
                <span className="min-w-0">
                  <span className="block text-body font-medium">{label}</span>
                  {note && <span className="block max-h-24 overflow-y-auto text-caption text-muted-foreground wrap-anywhere">{note}</span>}
                </span>
              </label>
            )
          })}
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={pruning} onClick={() => onOpenChange(false)}>{report.length > 0 ? t('common.close') : t('common.cancel')}</Button>
          <Button variant="destructive" loading={pruning} disabled={chosen.size === 0 || nothing} onClick={() => void handlePrune()}>{t('docker.prune.action')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
