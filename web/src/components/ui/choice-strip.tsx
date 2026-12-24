import { useId, type ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { useActiveThumb } from '@/hooks/useActiveThumb'
import { tabItem, tabItemOpen, tabStrip, tabThumb } from './tab-strip'

/**
 * One of a few values, all of them in sight: radio buttons in the strip the
 * tabs have. For a value, not for a page: a tab opens something, and this
 * changes a setting or a field.
 */
export function ChoiceStrip<T extends string | number>({ label, value, options, onChange, disabled, className }: {
  /** What is chosen, for a screen reader; the page says it beside the strip. */
  label: string
  value: T
  options: { value: T; label: ReactNode }[]
  onChange: (value: T) => void
  disabled?: boolean
  className?: string
}) {
  const name = useId()
  const { list, thumb } = useActiveThumb<HTMLDivElement>('[data-state="active"]')
  return (
    <div ref={list} role="radiogroup" aria-label={label} className={cn(tabStrip, 'w-fit max-w-full flex-wrap', className)}>
      <span ref={thumb} aria-hidden="true" className={tabThumb} />
      {options.map((option) => {
        const chosen = option.value === value
        return (
          <label
            key={option.value}
            data-state={chosen ? 'active' : 'inactive'}
            className={cn(
              tabItem,
              'relative has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-inset has-[:focus-visible]:ring-ring',
              disabled ? 'opacity-60' : 'cursor-pointer',
              chosen && tabItemOpen,
            )}
          >
            <input
              type="radio"
              name={name}
              value={option.value}
              checked={chosen}
              disabled={disabled}
              onChange={() => onChange(option.value)}
              className="sr-only"
            />
            {option.label}
          </label>
        )
      })}
    </div>
  )
}
