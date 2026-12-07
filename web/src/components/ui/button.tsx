import * as React from "react"
import { type VariantProps } from "class-variance-authority"
import { Slot } from "radix-ui"
import { Loader2Icon } from "lucide-react"

import { cn } from "@/lib/utils"
import { buttonVariants } from "./button-variants"

function Button({
  className,
  variant = "default",
  size = "default",
  asChild = false,
  loading = false,
  disabled,
  children,
  ...props
}: React.ComponentProps<"button"> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean
    /** The button is doing what it was pressed for: a spinner takes the place
     *  of its label, aria-busy is set and it cannot be pressed again. The label
     *  stays where it is, unseen, so the button keeps its width and its name
     *  and the row around it does not shift. It is hidden by colour and opacity,
     *  not visibility, which would take the name away from a screen reader; and
     *  the spinner sits in a span so it is not the direct icon child the size
     *  rules narrow the padding for. Ignored when asChild (the child owns its
     *  content). */
    loading?: boolean
  }) {
  const Comp = asChild ? Slot.Root : "button"

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }), loading && !asChild && 'relative text-transparent [&>*:not([data-busy])]:opacity-0')}
      disabled={asChild ? disabled : disabled || loading}
      aria-busy={loading || undefined}
      {...props}
    >
      {asChild ? (
        children
      ) : (
        <>
          {loading && (
            <span data-busy aria-hidden="true" className={cn('absolute inset-0 grid place-items-center', BUSY_COLOUR[variant ?? 'default'])}>
              <Loader2Icon className="animate-spin" />
            </span>
          )}
          {children}
        </>
      )}
    </Comp>
  )
}

// The spinner's colour is the label's, which the button itself has made
// transparent while it works.
const BUSY_COLOUR: Record<NonNullable<VariantProps<typeof buttonVariants>['variant']>, string> = {
  default: 'text-primary-foreground',
  destructive: 'text-white',
  weak: 'text-primary',
  outline: 'text-secondary-foreground',
  secondary: 'text-secondary-foreground',
  ghost: 'text-foreground',
  link: 'text-primary',
}

export { Button }
