import * as React from "react"
import { type VariantProps } from "class-variance-authority"
import { Tabs as TabsPrimitive } from "radix-ui"

import { cn } from "@/lib/utils"
import { useActiveThumb } from "@/hooks/useActiveThumb"
import { useScrollHint } from "@/hooks/useScrollHint"
import { tabItem, tabThumb } from "./tab-strip"
import { tabsListVariants } from "./tabs-variants"

function Tabs({
  className,
  orientation = "horizontal",
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      data-orientation={orientation}
      orientation={orientation}
      className={cn(
        // min-w-0 so a wide child (long string, table) can't force the tabs
        // wrapper to its min-content width and overflow a constrained dialog.
        "group/tabs flex gap-2 min-w-0 data-[orientation=horizontal]:flex-col",
        className
      )}
      {...props}
    />
  )
}

function TabsList({
  className,
  variant = "default",
  ref,
  children,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> &
  VariantProps<typeof tabsListVariants>) {
  // One thumb behind the open tab, which slides to the next one opened. The
  // open tab is the library's to say, so it is read from the list itself.
  const { list: listRef, thumb } = useActiveThumb<HTMLDivElement>('[data-state="active"]')
  useScrollHint(listRef)
  const setList = (node: HTMLDivElement | null) => {
    listRef.current = node
    if (typeof ref === "function") ref(node)
    else if (ref) ref.current = node
  }
  return (
    <TabsPrimitive.List
      ref={setList}
      data-slot="tabs-list"
      data-variant={variant}
      // max-w-full + overflow-x-auto so a tab list with many tabs scrolls
      // horizontally on narrow screens instead of overflowing the page
      // (e.g. Settings' 6 tabs on mobile). Harmless when the tabs fit.
      className={cn(tabsListVariants({ variant }), "max-w-full overflow-x-auto no-scrollbar", className)}
      {...props}
    >
      {variant === "default" && <span ref={thumb} aria-hidden="true" data-tab-thumb className={tabThumb} />}
      {children}
    </TabsPrimitive.List>
  )
}

function TabsTrigger({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      data-slot="tabs-trigger"
      className={cn(
        tabItem,
        // Grows from the width of its words. From nothing (flex-1) only the browser's
        // own floor held it that wide, and the Android app puts another in its place.
        "relative grow basis-auto data-[state=active]:text-foreground disabled:pointer-events-none disabled:opacity-50 group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        // The line variant has no strip and no thumb: a rule under the open tab.
        "group-data-[variant=line]/tabs-list:rounded-none after:bg-foreground after:absolute after:opacity-0 after:transition-opacity group-data-[orientation=horizontal]/tabs:after:inset-x-0 group-data-[orientation=horizontal]/tabs:after:bottom-0 group-data-[orientation=horizontal]/tabs:after:h-0.5 group-data-[orientation=vertical]/tabs:after:inset-y-0 group-data-[orientation=vertical]/tabs:after:right-0 group-data-[orientation=vertical]/tabs:after:w-0.5 group-data-[variant=line]/tabs-list:data-[state=active]:after:opacity-100",
        className
      )}
      {...props}
    />
  )
}

function TabsContent({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Content>) {
  return (
    <TabsPrimitive.Content
      data-slot="tabs-content"
      className={cn("flex-1 min-w-0 outline-none", className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent }
