import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { MetaLine } from '@/components/MetaLine'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { useRowFocus } from '@/hooks/useRowFocus'
import type { AttentionActions } from '@/hooks/useServerAttention'
import { lineText, problemText, whereText, type ItemLine, type MutedLine } from '@/lib/attention'

type Line = ItemLine | MutedLine
type Act = 'restore' | 'hide'

/**
 * The way back for what was put aside: each line is restored here, and one
 * that keeps recurring is hidden for good, or taken back from that. Opened by
 * a quiet button that says how many there are, where there are any.
 */
export function DismissedDialog({ dismissed, muted, showServer, hide, restore }: {
  dismissed: ItemLine[]
  muted: MutedLine[]
  /** Name the server of each: on a page about several. */
  showServer: boolean
} & Pick<AttentionActions, 'hide' | 'restore'>) {
  const { t } = useTranslation()
  const hiddenId = useId()
  const [open, setOpen] = useState(false)
  // What a line's server is being told, by the line's key, until it has answered.
  const [told, setTold] = useState<Readonly<Record<string, Act | undefined>>>({})
  const keepFocus = useRowFocus()
  const count = dismissed.length + muted.length
  // It stays open when the last line is taken back, though the button that opened it is gone by then.
  if (count === 0 && !open) return null

  const row = (line: Line, acts: { act: Act; label: string; run: () => Promise<void> }[]) => {
    // Hidden for good, an item has a kind and a name left and no data: it reads without the numbers.
    const { title } = 'now' in line ? lineText(line, t) : problemText(line.item, '', t)
    const where = whereText(line, showServer)
    const press = async (pressed: HTMLElement, act: Act, run: () => Promise<void>) => {
      const dialog = pressed.closest<HTMLElement>('[role=dialog]')
      keepFocus(pressed, () => dialog)
      setTold((prev) => ({ ...prev, [line.key]: act }))
      try {
        await run()
      } catch (err) {
        toast.error(err instanceof Error ? err.message : String(err))
      } finally {
        setTold((prev) => ({ ...prev, [line.key]: undefined }))
      }
    }
    return (
      <li key={line.key} className="space-y-2 py-3 sm:flex sm:items-center sm:gap-4 sm:space-y-0">
        <div className="min-w-0 flex-1">
          <p className="text-body font-semibold">{title}</p>
          <p className="break-words text-caption text-muted-foreground"><MetaLine facts={where} /></p>
        </div>
        <div className="flex shrink-0 gap-2">
          {acts.map(({ act, label, run }) => (
            <Button
              key={act}
              variant={act === 'restore' ? 'outline' : 'ghost'}
              size="sm"
              data-act={act}
              loading={told[line.key] === act}
              disabled={told[line.key] !== undefined}
              className={act === 'hide' ? 'text-muted-foreground' : undefined}
              onClick={(e) => void press(e.currentTarget, act, run)}
            >
              {label}<span className="sr-only">: {[title, ...where].join(' · ')}</span>
            </Button>
          ))}
        </div>
      </li>
    )
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {count > 0 && (
        <DialogTrigger asChild>
          <Button variant="ghost" size="sm" className="ml-1 text-muted-foreground">{t('home.aside.open', { count })}</Button>
        </DialogTrigger>
      )}
      <DialogContent
        onCloseAutoFocus={(e) => {
          if (count > 0) return
          e.preventDefault()
          document.getElementById('main-content')?.focus({ preventScroll: true })
        }}
      >
        <DialogHeader>
          <DialogTitle>{t('home.aside.title')}</DialogTitle>
          <DialogDescription>{count > 0 ? t('home.aside.hint') : t('home.aside.none')}</DialogDescription>
        </DialogHeader>
        {dismissed.length > 0 && (
          <ul className="divide-y divide-border">
            {dismissed.map((line) => row(line, [
              { act: 'restore', label: t('home.aside.restore'), run: () => restore(line) },
              // A server that is off cannot be told, and is over by itself when it is heard again.
              ...(line.item.kind === 'server_offline' ? [] : [{ act: 'hide' as const, label: t('home.aside.hide'), run: () => hide(line) }]),
            ]))}
          </ul>
        )}
        {muted.length > 0 && (
          <section aria-labelledby={hiddenId}>
            <h3 id={hiddenId} className="text-body font-semibold">{t('home.aside.hidden')}</h3>
            <ul className="divide-y divide-border">
              {muted.map((line) => row(line, [{ act: 'restore', label: t('home.aside.restore'), run: () => restore(line) }]))}
            </ul>
          </section>
        )}
      </DialogContent>
    </Dialog>
  )
}
