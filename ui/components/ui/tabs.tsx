"use client"

import * as React from "react"
import { Tabs as TabsPrimitive } from "@base-ui/react/tabs"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

function Tabs({
  className,
  orientation = "horizontal",
  ...props
}: TabsPrimitive.Root.Props) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      data-orientation={orientation}
      className={cn(
        "group/tabs flex gap-2 data-horizontal:flex-col",
        className
      )}
      {...props}
    />
  )
}

const tabsListVariants = cva(
  "cn-tabs-list",
  {
    variants: {
      variant: {
        default: "bg-muted",
        line: "gap-3 bg-transparent",
        page: "gap-3 bg-transparent no-scrollbar w-full max-w-full justify-start overflow-x-auto overflow-y-hidden border-b px-0 pb-0 *:flex-none *:px-1.5",
      },
    },
    defaultVariants: {
      variant: "default",
    },
  }
)

function TabsList({
  className,
  variant = "default",
  children,
  ...props
}: TabsPrimitive.List.Props & VariantProps<typeof tabsListVariants>) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      data-variant={variant === "page" ? "line" : variant}
      className={cn(tabsListVariants({ variant }), className)}
      {...props}
    >
      <TabsPrimitive.Indicator
        renderBeforeHydration
        data-slot="tabs-indicator"
        className={cn(
          "pointer-events-none absolute left-0 -z-1 w-(--active-tab-width) translate-x-(--active-tab-left) transition-[translate,width] duration-200 ease-standard",
          variant !== "default"
            ? "cn-tabs-indicator-line"
            : "cn-tabs-indicator"
        )}
      />
      {children}
    </TabsPrimitive.List>
  )
}

function TabsTrigger({ className, ...props }: TabsPrimitive.Tab.Props) {
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-trigger"
      className={cn(
        "cn-tabs-trigger",
        "group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:data-active:bg-transparent dark:group-data-[variant=line]/tabs-list:data-active:border-transparent dark:group-data-[variant=line]/tabs-list:data-active:bg-transparent",
        "data-active:text-foreground dark:data-active:text-foreground",
        "group-data-[variant=line]/tabs-list:h-full",
        className
      )}
      {...props}
    />
  )
}

function MarkVisited({ onVisit }: { onVisit: () => void }) {
  React.useEffect(onVisit, [onVisit])
  return null
}

// `retain` keeps a panel mounted after its first visit, so returning to it reuses loaded data.
function TabsContent({ className, retain = false, children, ...props }: TabsPrimitive.Panel.Props & { retain?: boolean }) {
  const [visited, setVisited] = React.useState(false)
  const visit = React.useCallback(() => setVisited(true), [])
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-content"
      className={cn("flex-1 text-xs/relaxed outline-none data-hidden:hidden", className)}
      {...(retain ? { keepMounted: visited } : {})}
      {...props}
    >
      {retain && !visited && <MarkVisited onVisit={visit} />}
      {children}
    </TabsPrimitive.Panel>
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants }
