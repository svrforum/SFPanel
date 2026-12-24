import { useRef, type ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'
import { Search, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

type SearchFieldProps = Omit<ComponentProps<typeof Input>, 'value' | 'onChange' | 'type'> & {
  value: string
  onChange: (value: string) => void
  /** What it searches: read out, and shown in the empty box where no placeholder says more. */
  label: string
}

/**
 * The box that searches a list: filled, with the glass in it, where a form's
 * field is outlined. `className` lays out the box. Once there is a word in it
 * a button empties it and hands the box the focus, so the next word is typed
 * at once. Names of things are searched, not prose: a phone corrects and
 * capitalises nothing.
 */
export function SearchField({ value, onChange, label, placeholder = label, className, disabled, ...input }: SearchFieldProps) {
  const { t } = useTranslation()
  const box = useRef<HTMLDivElement>(null)
  return (
    <div ref={box} className={cn('relative', className)}>
      <Search aria-hidden="true" className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
      <Input
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        {...input}
        type="search"
        enterKeyHint="search"
        aria-label={label}
        placeholder={placeholder}
        disabled={disabled}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        // The browser's own cross is a mouse's size and only some browsers draw it.
        className={cn('min-h-11 rounded-xl border-0 bg-secondary/50 pl-9 text-base md:text-body md:pointer-fine:min-h-9 [&::-webkit-search-cancel-button]:hidden', value && 'pr-11')}
      />
      {value && !disabled && (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="absolute right-0 top-1/2 size-11 -translate-y-1/2 text-muted-foreground md:pointer-fine:right-0.5 md:pointer-fine:size-8"
          aria-label={t('common.clearSearch')}
          title={t('common.clearSearch')}
          onClick={() => {
            onChange('')
            box.current?.querySelector('input')?.focus()
          }}
        >
          <X />
        </Button>
      )}
    </div>
  )
}
