import { cva } from "class-variance-authority"

// Variant tokens live next to button.tsx in their own module so Vite's
// fast-refresh boundary stays clean — react-refresh/only-export-components
// requires component files to export *only* components.
//
// A button gives under the finger: it shrinks to 0.96 while it is held and
// comes back when let go, unless the system asks for less motion. A disabled
// one takes no pointer events, so it never does. The transition names what
// changes; `transition` alone animated every property, layout included.
//
// Three weights and no outlines: a filled button for the one thing a screen
// is for, a tinted one beside it, and a neutral fill for the rest. `outline`
// is the neutral fill too — a border and a shadow on every button of a
// toolbar left none of them standing out.
//
// A switch that is on (aria-pressed) takes the tint, as the open entry of the
// menu does. Filled, it stood beside the screen's one main button and looked
// like it.
export const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-lg text-sm font-semibold transition-[scale,background-color,color,opacity,box-shadow] duration-150 ease-out motion-safe:active:scale-[0.96] disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4 shrink-0 [&_svg]:shrink-0 [&>svg]:mx-0 outline-none focus-visible:ring-ring focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-offset-background aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground hover:bg-primary/90",
        destructive:
          "bg-destructive text-white hover:bg-destructive/90 focus-visible:ring-destructive dark:focus-visible:ring-destructive dark:bg-destructive/60",
        weak: "bg-primary/10 text-primary hover:bg-primary/15",
        outline:
          "bg-secondary text-secondary-foreground hover:bg-foreground/15 aria-pressed:bg-primary/10 aria-pressed:text-primary",
        secondary:
          "bg-secondary text-secondary-foreground hover:bg-foreground/15",
        ghost:
          "hover:bg-accent hover:text-accent-foreground aria-pressed:bg-primary/10 aria-pressed:text-primary",
        link: "text-primary underline-offset-4 hover:underline",
      },
      size: {
        default: "h-9 px-4 py-2 has-[>svg]:px-3",
        xs: "h-6 gap-1 rounded-md px-2 text-xs has-[>svg]:px-1.5 [&_svg:not([class*='size-'])]:size-3",
        sm: "h-8 gap-1.5 px-3 has-[>svg]:px-2.5",
        lg: "h-10 px-6 has-[>svg]:px-4",
        icon: "size-9",
        "icon-xs": "size-6 rounded-md [&_svg:not([class*='size-'])]:size-3",
        "icon-sm": "size-8",
        "icon-lg": "size-10",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)
