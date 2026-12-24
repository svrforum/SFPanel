import { useEffect, useId, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export interface Step {
  title: string
  /** done: over, and what came of it stands in the title's place. open: being done. later: only its title, so that the way ahead is known. */
  state: 'done' | 'open' | 'later'
  outcome?: string
  /** Back into a step that is done. */
  onChange?: () => void
  body: ReactNode
}

/** A numbered way through a form, one step at a time. */
export function Steps({ steps }: { steps: Step[] }) {
  const { t } = useTranslation()
  const id = useId()
  const now = steps.findIndex((step) => step.state === 'open')

  // What was pressed to get to a step goes with the step before it, and the
  // focus would be lost with it: it goes to the title of the step that opened.
  const last = useRef(now)
  useEffect(() => {
    if (last.current === now) return
    last.current = now
    document.getElementById(`${id}-${now}`)?.focus()
  }, [id, now])

  return (
    <ol className="space-y-5">
      {steps.map(({ title, state, outcome, onChange, body }, i) => (
        <li key={i} aria-current={i === now ? 'step' : undefined} className="flex gap-3">
          <span
            aria-hidden="true"
            className={cn(
              'flex size-6 shrink-0 items-center justify-center rounded-full text-caption font-bold tabular-nums',
              state === 'open' ? 'bg-primary text-primary-foreground' : state === 'done' ? 'bg-success/10 text-success' : 'bg-secondary text-muted-foreground',
            )}
          >
            {state === 'done' ? <Check className="size-3.5" strokeWidth={3} /> : i + 1}
          </span>
          {/* The button is taller than its line; the row keeps the line's height. */}
          <div className={cn('min-w-0 flex-1', state === 'done' ? 'flex h-6 items-center gap-3' : 'space-y-3')}>
            <h3
              id={`${id}-${i}`}
              tabIndex={-1}
              className={cn('min-w-0 text-body font-semibold leading-6 outline-none', state === 'later' && 'text-muted-foreground', state === 'done' && 'truncate')}
              title={state === 'done' ? outcome : undefined}
            >
              {state === 'done' ? outcome : title}
            </h3>
            {state === 'done' && <Button variant="link" size="sm" className="shrink-0 px-0" onClick={onChange}>{t('settings.alerts.connection.edit')}</Button>}
            {state === 'open' && body}
          </div>
        </li>
      ))}
    </ol>
  )
}
