import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { isAgent } from '@/lib/clusterNodes'
import type { ClusterNode } from '@/types/api'

/** How many agents may be chosen to go at once, short of all of them. */
const AT_A_TIME = [1, 2, 3, 5, 10, 20]

/**
 * What the update will do, and the one thing there is to choose about it: how
 * many agents go at a time. Managers always go one by one, the leader last.
 */
export function ClusterUpdateDialog({ open, onOpenChange, nodes, behind, version, onStart }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  nodes: ClusterNode[]
  /** The servers known to be behind; none when it was opened to look for a release. */
  behind: ClusterNode[]
  version?: string
  onStart: (agentsAtATime: number) => void
}) {
  const { t } = useTranslation()
  const choiceId = useId()
  const [choice, setChoice] = useState('1')
  // It opens on the careful choice each time, whatever was chosen before.
  const [wasOpen, setWasOpen] = useState(open)
  if (wasOpen !== open) {
    setWasOpen(open)
    if (open) setChoice('1')
  }

  const known = behind.length > 0 && !!version
  const silent = nodes.filter((n) => n.status === 'offline')
  const agents = (known ? behind : nodes.filter((n) => n.status === 'online')).filter(isAgent).length
  const all = nodes.filter(isAgent).length

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{known ? t('cluster.update.title', { version }) : t('cluster.update.menu')}</DialogTitle>
          <DialogDescription>{known ? t('cluster.update.order', { count: behind.length }) : t('cluster.update.look')}</DialogDescription>
        </DialogHeader>
        {silent.length > 0 && (
          <p className="break-words text-body text-muted-foreground">{t('cluster.update.skips', { names: silent.map((n) => n.name).join(', ') })}</p>
        )}
        {agents > 1 && (
          <div className="flex items-center justify-between gap-3">
            <label htmlFor={choiceId} className="text-body">{t('cluster.update.atATime')}</label>
            <Select value={choice} onValueChange={setChoice}>
              <SelectTrigger id={choiceId} className="min-w-24"><SelectValue /></SelectTrigger>
              <SelectContent>
                {AT_A_TIME.filter((n) => n < agents).map((n) => (
                  <SelectItem key={n} value={String(n)}>{t('cluster.update.agentCount', { count: n })}</SelectItem>
                ))}
                <SelectItem value="all">{t('cluster.update.allAgents')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
          <Button
            onClick={() => {
              onOpenChange(false)
              onStart(choice === 'all' ? all : Number(choice))
            }}
          >
            {t('cluster.update.action')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
