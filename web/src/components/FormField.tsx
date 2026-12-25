import type { ComponentProps } from 'react'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

/** A field with its error under it: a toast left the field unmarked and went away. */
export function FormField({ id, label, error, hint, ...input }: { id: string; label: string; error?: string; hint?: string } & Omit<ComponentProps<typeof Input>, 'id'>) {
  const described = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ')
  return (
    <div className="space-y-2">
      <Label htmlFor={id} className="text-body">{label}</Label>
      <Input id={id} aria-invalid={error ? true : undefined} aria-describedby={described || undefined} {...input} />
      {hint && <p id={`${id}-hint`} className="text-caption text-muted-foreground">{hint}</p>}
      {error && <p id={`${id}-error`} className="text-caption text-destructive">{error}</p>}
    </div>
  )
}
