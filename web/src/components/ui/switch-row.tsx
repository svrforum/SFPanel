import { useId } from 'react'
import { cn } from '@/lib/utils'

/**
 * Something that is on or off and changes at once. The whole row is the
 * switch and its words are the name, so that a thumb need not find the track.
 * Where the knob stands says the state beside the colour.
 */
export function SwitchRow({ label, note, checked, onChange, disabled }: {
  label: string
  note?: string
  checked: boolean
  onChange: (checked: boolean) => void
  disabled?: boolean
}) {
  const id = useId()
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-labelledby={`${id}-label`}
      aria-describedby={note ? `${id}-note` : undefined}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className="flex min-h-11 w-full items-center justify-between gap-4 rounded-lg py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
    >
      <span className="min-w-0">
        <span id={`${id}-label`} className="block text-body font-medium">{label}</span>
        {note && <span id={`${id}-note`} className="mt-0.5 block text-caption text-muted-foreground">{note}</span>}
      </span>
      <span
        aria-hidden="true"
        className={cn(
          'relative h-6 w-10 shrink-0 rounded-full border border-transparent transition-colors duration-150',
          checked ? 'bg-primary' : 'bg-muted-foreground/75',
        )}
      >
        <span className={cn('absolute left-[3px] top-[3px] size-4 rounded-full bg-white motion-safe:transition-[translate] motion-safe:duration-150', checked && 'translate-x-4')} />
      </span>
    </button>
  )
}
