import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'
import type { PortRuleTarget } from '../AddPortRuleDialog'

/** Closes a port a container publishes, to everybody or to one source. Docker forwards those before ufw sees them, so a ufw rule does nothing there. */
export function ContainerRuleDialog({ target, onClose, onAdded }: { target: PortRuleTarget | null; onClose: () => void; onAdded: () => void }) {
  const { t } = useTranslation()
  const [source, setSource] = useState('')
  const [adding, setAdding] = useState(false)
  // The port outlives `target`, so the closing animation still names it.
  const [prev, setPrev] = useState(target)
  const [shown, setShown] = useState(target)
  if (prev !== target) {
    setPrev(target)
    if (target) {
      setShown(target)
      setSource('')
    }
  }

  const block = async () => {
    if (!target) return
    setAdding(true)
    try {
      await api.addDockerUserRule({ port: target.port, protocol: target.proto, source: source.trim(), action: 'drop' })
      toast.success(t('firewall.docker.blockedNow', { port: target.port }))
      onAdded()
      onClose()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('common.error'))
    } finally {
      setAdding(false)
    }
  }

  return (
    <Dialog open={!!target} onOpenChange={(open) => { if (!adding && !open) onClose() }}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('firewall.docker.blockTitle', { port: shown?.port ?? '', proto: (shown?.proto ?? '').toUpperCase() })}</DialogTitle>
          <DialogDescription>{t('firewall.docker.blockDesc')}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {/* Source IP */}
          <div className="space-y-1.5">
            <label htmlFor="docker-rule-source" className="text-body font-medium">{t('firewall.docker.source')}</label>
            <Input
              id="docker-rule-source"
              value={source}
              onChange={(e) => setSource(e.target.value)}
              placeholder="192.0.2.0/24"
              aria-describedby="docker-rule-source-hint"
              className="rounded-xl text-base md:text-body"
            />
            <p id="docker-rule-source-hint" className="text-caption text-muted-foreground">{t('firewall.docker.sourceHint')}</p>
          </div>
        </div>
        <DialogFooter className="gap-2">
          <Button variant="outline" onClick={() => onClose()} disabled={adding}>
            {t('common.cancel')}
          </Button>
          <Button variant="destructive" loading={adding} disabled={adding} onClick={() => void block()}>
            {t('firewall.docker.blockPort')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
