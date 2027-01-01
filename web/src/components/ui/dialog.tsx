import * as React from "react"
import { XIcon } from "lucide-react"
import { useTranslation } from "react-i18next"
import { Dialog as DialogPrimitive } from "radix-ui"

import { cn } from "@/lib/utils"
import { Button } from "@/components/ui/button"

function Dialog({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Root>) {
  return <DialogPrimitive.Root data-slot="dialog" {...props} />
}

function DialogTrigger({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Trigger>) {
  return <DialogPrimitive.Trigger data-slot="dialog-trigger" {...props} />
}

function DialogPortal({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Portal>) {
  return <DialogPrimitive.Portal data-slot="dialog-portal" {...props} />
}

function DialogClose({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Close>) {
  return <DialogPrimitive.Close data-slot="dialog-close" {...props} />
}

function DialogOverlay({
  className,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Overlay>) {
  return (
    <DialogPrimitive.Overlay
      data-slot="dialog-overlay"
      className={cn(
        // It goes with the dialog, not before it. A press in between reached the
        // page, and a dialog opened again by it came up under its own overlay.
        "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:duration-200 data-[state=open]:fade-in-0 fixed inset-0 z-50 bg-black/50",
        className
      )}
      {...props}
    />
  )
}

function DialogContent({
  className,
  children,
  showCloseButton = true,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Content> & {
  showCloseButton?: boolean
}) {
  const { t } = useTranslation()
  return (
    <DialogPortal data-slot="dialog-portal">
      <DialogOverlay />
      <DialogPrimitive.Content
        data-slot="dialog-content"
        className={cn(
          // A height limit and its own scroll make every dialog scroll-safe:
          // tall content can no longer push the footer (Confirm/Cancel)
          // off-screen, which on a small or keyboard-up viewport made
          // destructive actions unreachable. The scroll stays in the dialog.
          "bg-card data-[state=open]:animate-in data-[state=closed]:animate-out fixed z-50 grid w-full gap-4 overflow-y-auto overscroll-contain border border-transparent shadow-float outline-none ease-standard",
          // A phone: a sheet across the bottom edge, where the thumb is. It
          // rises from the edge and leaves by it, and stands on the keyboard
          // when one is up (index.css: bottom-keyboard, max-h-sheet).
          "max-sm:inset-x-0 max-sm:bottom-keyboard max-sm:max-h-sheet max-sm:rounded-t-3xl max-sm:p-5 max-sm:pb-[calc(1.25rem+env(safe-area-inset-bottom,0px))] max-sm:duration-300 max-sm:data-[state=open]:slide-in-from-bottom max-sm:data-[state=closed]:duration-200 max-sm:data-[state=closed]:slide-out-to-bottom",
          // Wider: a window in the middle, as wide as its content asks and no
          // wider than the screen less a margin, whatever max-width a page gives it.
          "sm:top-[50%] sm:left-[50%] sm:w-[calc(100%-2rem)] sm:max-w-lg sm:max-h-[calc(100dvh-2rem)] sm:translate-x-[-50%] sm:translate-y-[-50%] sm:rounded-2xl sm:p-6 sm:duration-200 sm:data-[state=open]:fade-in-0 sm:data-[state=open]:zoom-in-95 sm:data-[state=closed]:fade-out-0 sm:data-[state=closed]:zoom-out-95",
          className
        )}
        {...props}
      >
        {children}
        {showCloseButton && (
          <DialogPrimitive.Close
            data-slot="dialog-close"
            className="absolute top-3 right-3 flex size-9 items-center justify-center rounded-full text-muted-foreground transition-[scale,background-color,color] duration-150 ease-out hover:bg-accent hover:text-foreground motion-safe:active:scale-[0.96] outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4"
          >
            <XIcon />
            <span className="sr-only">{t("common.close")}</span>
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Content>
    </DialogPortal>
  )
}

function DialogHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="dialog-header"
      className={cn("flex flex-col gap-2 pr-8 text-left", className)}
      {...props}
    />
  )
}

function DialogFooter({
  className,
  showCloseButton = false,
  children,
  ...props
}: React.ComponentProps<"div"> & {
  showCloseButton?: boolean
}) {
  const { t } = useTranslation()
  return (
    <div
      data-slot="dialog-footer"
      className={cn(
        // A phone: the buttons share the row, each as wide as the others and
        // 48px under the thumb; one too long for its share takes a row of its own.
        "flex flex-row flex-wrap gap-2 max-sm:[&>a]:h-12 max-sm:[&>a]:min-w-[40%] max-sm:[&>a]:flex-1 max-sm:[&>button]:h-12 max-sm:[&>button]:min-w-[40%] max-sm:[&>button]:flex-1 sm:justify-end",
        className
      )}
      {...props}
    >
      {children}
      {showCloseButton && (
        <DialogPrimitive.Close asChild>
          <Button variant="outline">{t("common.close")}</Button>
        </DialogPrimitive.Close>
      )}
    </div>
  )
}

function DialogTitle({
  className,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Title>) {
  return (
    <DialogPrimitive.Title
      data-slot="dialog-title"
      className={cn("text-xl leading-snug font-bold text-balance sm:text-lg", className)}
      {...props}
    />
  )
}

function DialogDescription({
  className,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Description>) {
  return (
    <DialogPrimitive.Description
      data-slot="dialog-description"
      className={cn("text-muted-foreground text-sm", className)}
      {...props}
    />
  )
}

export {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogOverlay,
  DialogPortal,
  DialogTitle,
  DialogTrigger,
}
