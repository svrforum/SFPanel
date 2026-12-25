import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { CircleArrowUp, MoreHorizontal, Pencil, Power, ShieldCheck } from 'lucide-react'
import { toast } from 'sonner'
import { usePrompt } from '@/components/PromptDialog'
import { TypeToConfirmDialog } from '@/components/TypeToConfirmDialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { api } from '@/lib/api'
import type { ApiWarning } from '@/lib/warnings'

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/**
 * What is done to the cluster as a whole, which is seldom, behind one button.
 * Without a leader nothing can be written to it; it can still be disbanded.
 */
export function ClusterMenu({ name, hasLeader, updating, onUpdate, onRenamed, onDisbanded }: {
  name: string
  hasLeader: boolean
  /** An update is under way: another cannot be started. */
  updating: boolean
  onUpdate: () => void
  onRenamed: () => void
  onDisbanded: (warnings?: ApiWarning[]) => void
}) {
  const { t } = useTranslation()
  const prompt = usePrompt()
  const [disbandOpen, setDisbandOpen] = useState(false)
  const [disbanding, setDisbanding] = useState(false)
  const asks = (label: string) => t('common.asks', { label })

  // The name is cluster-wide: any manager can change it (the server hands the
  // write to the leader).
  const rename = async () => {
    const entered = await prompt({
      title: t('cluster.rename.title'),
      description: t('cluster.rename.hint'),
      defaultValue: name,
      confirmLabel: t('cluster.rename.action'),
    })
    const next = entered?.trim()
    if (!next || next === name) return
    try {
      await api.renameCluster(next)
      toast.success(t('cluster.rename.done', { name: next }))
      onRenamed()
    } catch (err) {
      toast.error((err as { code?: string }).code === 'INVALID_NAME' ? t('cluster.rename.invalid') : message(err))
    }
  }

  const disband = async () => {
    setDisbanding(true)
    try {
      const { warnings } = await api.disbandCluster()
      setDisbandOpen(false)
      onDisbanded(warnings)
    } catch (err) {
      toast.error(message(err))
    } finally {
      setDisbanding(false)
    }
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" className="-mr-2" aria-label={t('cluster.actions')}>
            <MoreHorizontal aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {hasLeader && (
            <>
              <DropdownMenuItem disabled={updating} onClick={onUpdate}>
                <CircleArrowUp />
                {asks(t('cluster.update.menu'))}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={rename}>
                <Pencil />
                {asks(t('cluster.rename.action'))}
                <span className="ml-auto max-w-40 truncate pl-3 text-muted-foreground">{name}</span>
              </DropdownMenuItem>
            </>
          )}
          <DropdownMenuItem asChild>
            <Link to="/cluster/security"><ShieldCheck />{t('cluster.nav.security')}</Link>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={() => setDisbandOpen(true)}>
            <Power />
            {asks(t('cluster.disband.action'))}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <TypeToConfirmDialog
        open={disbandOpen}
        onOpenChange={setDisbandOpen}
        title={t('cluster.disband.title', { name })}
        description={t('cluster.disband.description', { name })}
        confirmPhrase={name}
        confirmLabel={t('cluster.disband.action')}
        loading={disbanding}
        onConfirm={disband}
      />
    </>
  )
}
