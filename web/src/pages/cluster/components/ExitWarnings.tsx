import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { warningText, type ApiWarning } from '@/lib/warnings'

/** What a leave or a disband could not do, and has to be done by hand on another server. */
export function ExitWarnings({ title, warnings, open, onClose }: {
  title: string
  warnings: ApiWarning[]
  open: boolean
  onClose: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose() }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="text-warning">{title}</DialogTitle>
          <DialogDescription asChild>
            <div className="space-y-2">
              {warnings.map((w, i) => (
                <p key={i} className="break-words">{warningText(w, t)}</p>
              ))}
            </div>
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button onClick={onClose}>{t('common.confirm')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
