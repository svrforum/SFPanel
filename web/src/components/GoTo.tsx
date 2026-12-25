import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Layers, Terminal } from 'lucide-react'
import { NodeStatusMark } from '@/components/cluster/NodeStatusMark'
import { SearchField } from '@/components/SearchField'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { useGoTargets } from '@/hooks/useGoTargets'
import { findTargets, type GoTarget } from '@/lib/goTo'
import { cn } from '@/lib/utils'

interface GoToProps {
  /** Something was picked, and its address opened. */
  onGo: () => void
  autoFocus?: boolean
  /** Stands under the empty field in place of what is near. */
  children?: ReactNode
  className?: string
}

/** One field that opens a page, a server, a session or a stack by its name. */
export function GoTo({ onGo, autoFocus = false, children, className }: GoToProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [text, setText] = useState('')
  // The servers are asked once somebody means to use it: the phone's drawer is opened for its tiles too.
  const [asking, setAsking] = useState(autoFocus)
  const { targets, waiting, silent, catchUp } = useGoTargets(asking)
  const groups = useMemo(() => findTargets(text, targets), [text, targets])
  const rows = groups.flatMap((g) => g.targets)
  const [picked, setPicked] = useState<string | null>(null)
  const at = Math.max(0, rows.findIndex((r) => r.id === picked))
  const active = rows[at]
  const listId = useId()
  const optionId = (row: GoTarget) => `${listId}-${rows.indexOf(row)}`
  const list = useRef<HTMLDivElement>(null)
  const idle = text.trim() === '' && children !== undefined

  // Answers that came late are drawn at the next key, or now when there is no row they could move.
  const nothing = rows.length === 0
  useEffect(() => { if (!waiting && nothing) catchUp() }, [waiting, nothing, catchUp])
  useEffect(() => { list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }) }, [active?.id])

  const go = (target: GoTarget) => {
    onGo()
    navigate(target.to)
  }
  const onKeyDown = (e: KeyboardEvent) => {
    // Enter and the arrows belong to a syllable that is still being put together.
    if (e.nativeEvent.isComposing || idle || !active) return
    if (e.key === 'Enter') { e.preventDefault(); go(active) }
    else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      setPicked(rows[(at + (e.key === 'ArrowDown' ? 1 : -1) + rows.length) % rows.length].id)
    }
  }

  const row = (target: GoTarget) => {
    const Icon = target.icon ?? (target.kind === 'stack' ? Layers : Terminal)
    return (
      // The keyboard stays in the field, which says which one is active.
      <div
        key={target.id}
        id={optionId(target)}
        role="option"
        aria-selected={target === active}
        onClick={() => go(target)}
        onPointerMove={(e) => { if (e.pointerType === 'mouse') setPicked(target.id) }}
        className={cn('flex min-h-11 cursor-pointer items-center gap-3 rounded-xl px-3 text-body', target === active && 'bg-secondary')}
      >
        <span className="flex w-4 shrink-0 justify-center text-muted-foreground">
          {target.kind === 'server' ? <NodeStatusMark status={target.status ?? ''} /> : <Icon aria-hidden="true" className="size-4" />}
        </span>
        <span className="max-w-[70%] shrink-0 truncate font-medium" title={target.name}>{target.name}</span>
        <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground" title={target.detail}>{target.detail}</span>
        {target.note && <span className="max-w-[35%] shrink truncate text-caption text-muted-foreground" title={target.note}>{target.note}</span>}
      </div>
    )
  }

  const kinds = { page: t('goTo.pages'), server: t('goTo.servers'), session: t('goTo.sessions'), stack: t('goTo.stacks') }
  return (
    <div className={cn('flex min-h-0 flex-col', className)}>
      <SearchField
        value={text}
        onChange={(value) => { setText(value); setPicked(null); catchUp() }}
        label={t('goTo.field')}
        autoFocus={autoFocus}
        onFocus={() => setAsking(true)}
        onKeyDown={onKeyDown}
        role="combobox"
        aria-expanded={!idle && rows.length > 0}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={!idle && active ? optionId(active) : undefined}
      />
      {idle ? children : (
        <div ref={list} className="mt-2 min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <div id={listId} role="listbox" aria-label={t('goTo.title')}>
            {groups.map((g) => (
              <div key={g.kind} role="group" aria-labelledby={`${listId}-${g.kind}`} className="pb-1">
                <p id={`${listId}-${g.kind}`} className="px-3 pt-2 pb-1 text-caption font-semibold text-muted-foreground">{kinds[g.kind]}</p>
                {g.targets.map(row)}
              </div>
            ))}
          </div>
          <p role="status" className="px-3 py-2 text-caption text-muted-foreground empty:hidden">
            {waiting ? t('goTo.waiting') : nothing ? t('goTo.nothing') : ''}
          </p>
          {silent.length > 0 && (
            <p className="px-3 pb-2 text-caption text-warning">{silent[0] ? t('goTo.silent', { names: silent.join(', ') }) : t('goTo.silentHere')}</p>
          )}
        </div>
      )}
    </div>
  )
}

/** The same, near the top of the window: what is typed stays where it is while the list under it changes. */
export function GoToDialog({ open, onOpenChange, onGone }: { open: boolean; onOpenChange: (open: boolean) => void; onGone: () => void }) {
  const { t } = useTranslation()
  const gone = useRef(false)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        aria-describedby={undefined}
        onOpenAutoFocus={() => { gone.current = false }}
        // To the page that was picked, not back to the button that opened this.
        onCloseAutoFocus={(e) => { if (gone.current) { e.preventDefault(); onGone() } }}
        className="flex max-h-[70dvh] flex-col overflow-hidden p-3 sm:top-[10dvh] sm:translate-y-0 sm:p-3"
      >
        <DialogTitle className="sr-only">{t('goTo.title')}</DialogTitle>
        <GoTo autoFocus onGo={() => { gone.current = true; onOpenChange(false) }} />
      </DialogContent>
    </Dialog>
  )
}
