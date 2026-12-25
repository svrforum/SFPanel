import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertCircle, AlertTriangle, CheckCircle2, CircleArrowUp, Loader2, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export type NoticeTone = 'running' | 'todo' | 'success' | 'warning' | 'failed'

/** `text`: the width below which the action goes under the words. What there is to do is a short line, and keeps its button beside it on a phone. */
const TONE: Record<NoticeTone, { box: string; icon: ReactNode; text?: string }> = {
  running: { box: 'bg-card', icon: <Loader2 className="h-4 w-4 animate-spin text-primary" /> },
  todo: { box: 'bg-primary/10', icon: <CircleArrowUp className="h-4 w-4 text-primary" />, text: 'basis-36' },
  success: { box: 'bg-success/10 text-success', icon: <CheckCircle2 className="h-4 w-4" /> },
  warning: { box: 'bg-warning/10 text-warning', icon: <AlertTriangle className="h-4 w-4" /> },
  failed: { box: 'bg-destructive/10 text-destructive', icon: <AlertCircle className="h-4 w-4" /> },
}

/**
 * One line above the list of servers: what is going on, what there is to do,
 * or how something ended. `detail` is a second line under it; `action` stands
 * beside it where there is room; with onClose it stays until it is closed.
 */
export function Notice({ tone, detail, action, onClose, children, ...rest }: {
  tone: NoticeTone
  children: ReactNode
  detail?: ReactNode
  action?: ReactNode
  onClose?: () => void
  'data-testid'?: string
}) {
  const { t } = useTranslation()
  const { box, icon, text = 'basis-56' } = TONE[tone]
  return (
    <div role={tone === 'failed' ? 'alert' : 'status'} className={cn('flex items-start gap-2 rounded-xl p-3', box)} {...rest}>
      {/* As high as the first line with its padding, so that the mark stands level with it. */}
      <span aria-hidden="true" className="flex h-7.5 shrink-0 items-center">{icon}</span>
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
        <div className={cn('min-w-0 flex-1 py-1', text)}>
          <p className="break-words text-body font-medium">{children}</p>
          {detail && <p className="mt-0.5 break-words text-caption">{detail}</p>}
        </div>
        {action}
      </div>
      {onClose && (
        <Button variant="ghost" size="icon-sm" aria-label={t('common.close')} onClick={onClose}>
          <X />
        </Button>
      )}
    </div>
  )
}
