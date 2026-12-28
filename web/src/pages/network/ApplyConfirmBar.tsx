import { useEffect, useId, useState, type Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { AlertTriangle } from 'lucide-react'
import { Button } from '@/components/ui/button'

/**
 * The countdown after a network change, and the button that keeps it.
 *
 * `netplan generate` rejects a malformed file, but nothing rejects a perfectly
 * valid one that moves the host off the address the operator is reaching it
 * on — which is how this actually goes wrong, and why the handler's own
 * comment has always said a remote admin should not be able to brick a server
 * with one click. The server keeps the previous files and puts them back
 * unless it hears otherwise within a minute.
 *
 * Rendering this bar is itself part of the test: if the change broke the
 * connection, the page cannot load, the button cannot be pressed, and the
 * rollback happens exactly as it should.
 *
 * Only the title is a live region: the countdown under it changes every
 * second and would be read out every second. The button carries both as its
 * description, so moving focus to it says what it is for and how long is left.
 */
export function ApplyConfirmBar({
  deadline,
  error,
  onConfirm,
  onExpired,
  actionRef,
}: {
  deadline: number | null
  /** What applying reported: it may have done half of it. Said here, as a toast would lie over the button. */
  error?: string
  onConfirm: () => void
  onExpired: () => void
  actionRef?: Ref<HTMLButtonElement>
}) {
  const { t } = useTranslation()
  const [remaining, setRemaining] = useState(0)
  const titleId = useId()
  const descId = useId()

  useEffect(() => {
    if (!deadline) return
    const tick = () => {
      const left = Math.max(0, Math.round((deadline - Date.now()) / 1000))
      setRemaining(left)
      if (left === 0) onExpired()
    }
    tick()
    const timer = window.setInterval(tick, 1000)
    return () => window.clearInterval(timer)
  }, [deadline, onExpired])

  if (!deadline) return null

  return (
    <div className="rounded-2xl bg-card shadow-lg">
      <div className="flex flex-wrap items-center gap-3 rounded-2xl border border-warning/30 bg-warning/10 px-4 py-3">
        <AlertTriangle className="h-4 w-4 shrink-0 text-warning" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <p id={titleId} role="alert" className="text-body font-medium">{t('network.confirmTitle')}</p>
          <p id={descId} className="text-caption text-muted-foreground">
            {t('network.confirmDesc', { count: remaining })}
          </p>
          {error && <p className="mt-1 text-caption text-destructive break-words line-clamp-4">{t('network.applyHadErrors', { reason: error })}</p>}
        </div>
        <Button
          ref={actionRef}
          size="sm"
          onClick={onConfirm}
          aria-describedby={`${titleId} ${descId}`}
          className="shrink-0"
        >
          {t('network.confirmAction')}
        </Button>
      </div>
    </div>
  )
}
