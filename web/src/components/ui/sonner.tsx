"use client"

import { useEffect, useState } from "react"
import {
  CircleCheckIcon,
  InfoIcon,
  Loader2Icon,
  OctagonXIcon,
  TriangleAlertIcon,
} from "lucide-react"
import { Toaster as Sonner, type ToasterProps } from "sonner"

import { getThemePref, resolveTheme } from "@/lib/theme"

const Toaster = ({ ...props }: ToasterProps) => {
  // Drive the toaster from the app's resolved theme (not the OS directly) so it
  // matches an explicit Light/Dark override, and re-render on theme change.
  const [theme, setTheme] = useState<"light" | "dark">(() => resolveTheme(getThemePref()))
  useEffect(() => {
    const sync = () => setTheme(resolveTheme(getThemePref()))
    window.addEventListener("sfpanel:themechange", sync)
    const mql = window.matchMedia("(prefers-color-scheme: dark)")
    mql.addEventListener("change", sync)
    return () => {
      window.removeEventListener("sfpanel:themechange", sync)
      mql.removeEventListener("change", sync)
    }
  }, [])

  return (
    <Sonner
      theme={theme}
      className="toaster group"
      // Low and in the middle, on every width: what was just done is said
      // where the eye already is, not in a corner of a wide screen.
      position="bottom-center"
      // Clear the mobile BottomNav (h-14 = 56px) + the iOS home-indicator so
      // success/error toasts don't land on top of the nav bar.
      mobileOffset={{ bottom: "calc(56px + env(safe-area-inset-bottom, 0px) + 12px)" }}
      icons={{
        success: <CircleCheckIcon className="size-4" />,
        info: <InfoIcon className="size-4" />,
        warning: <TriangleAlertIcon className="size-4" />,
        error: <OctagonXIcon className="size-4" />,
        loading: <Loader2Icon className="size-4 animate-spin" />,
      }}
      // The library's own grey for the second line is made for a slip of the
      // page's colour, and on ours it was as dark, or as light, as the slip.
      toastOptions={{ classNames: { description: "text-inherit!" } }}
      style={
        {
          // A dark slip on a light screen and a light one on a dark screen: a
          // card-coloured toast was one more white box among the cards.
          "--normal-bg": "var(--toast)",
          "--normal-text": "var(--toast-foreground)",
          "--normal-border": "transparent",
          "--border-radius": "1rem",
        } as React.CSSProperties
      }
      {...props}
    />
  )
}

export { Toaster }
