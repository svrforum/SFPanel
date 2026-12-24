// One look for every row of tabs, whether its tabs are addresses (SubNavTabs)
// or a state of the page (Tabs): a tinted strip, and one raised thumb that
// slides behind the open tab (hooks/useActiveThumb). The strip's corner is
// the thumb's plus the padding between them.

/** The strip. `isolate`, so the thumb can sit under the tabs and over the tint. */
export const tabStrip = "relative isolate flex items-center gap-1 rounded-xl bg-secondary p-1"

/**
 * The thumb. White on the tint in the light theme; in the dark one the card
 * is darker than the strip, so it is a lighter veil instead. The transparent
 * border is the edge forced colours draw, where a fill is not painted.
 */
export const tabThumb =
  "pointer-events-none absolute left-0 top-0 -z-10 rounded-lg border border-transparent bg-card opacity-0 shadow-sm ease-standard dark:bg-white/15 dark:shadow-none data-[ready]:motion-safe:transition-[translate,width,height,opacity] data-[ready]:motion-safe:duration-[220ms]"

/**
 * A tab. 40px under the finger, 32px under a pointer; the open one is told by
 * its ink and the thumb. Its scroll margin is wider than the 32px over which
 * a strip fades where there is more of it (index.css), so the open tab,
 * scrolled into view, comes to rest clear of the fade.
 */
export const tabItem =
  "flex h-10 shrink-0 scroll-mx-10 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-3 text-sm font-semibold text-muted-foreground transition-colors duration-150 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring md:h-8 md:text-caption"

export const tabItemOpen = "text-foreground"
