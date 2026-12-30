"use client"

import * as React from "react"
import { Toggle as TogglePrimitive } from "@base-ui/react/toggle"
import { ToggleGroup as ToggleGroupPrimitive } from "@base-ui/react/toggle-group"
import { type VariantProps } from "class-variance-authority"
import { cn } from "cn"

import { toggleVariants } from "@/components/ui/toggle"

const ToggleGroupContext = React.createContext<
  VariantProps<typeof toggleVariants> & {
    spacing?: number
    orientation?: "horizontal" | "vertical"
  }
>({
  size: "default",
  variant: "default",
  spacing: 2,
  orientation: "horizontal",
})

function ToggleGroup({
  className,
  variant,
  size,
  spacing = 2,
  orientation = "horizontal",
  children,
  ...props
}: ToggleGroupPrimitive.Props &
  VariantProps<typeof toggleVariants> & {
    spacing?: number
    orientation?: "horizontal" | "vertical"
  }) {
  return (
    <ToggleGroupPrimitive
      data-slot="toggle-group"
      data-variant={variant}
      data-size={size}
      data-spacing={spacing}
      data-orientation={orientation}
      style={{ "--gap": spacing } as React.CSSProperties}
      className={cn(
        "group/toggle-group flex w-fit flex-row items-center gap-[--spacing(var(--gap))] rounded-lg data-[spacing=0]:gap-0.5 data-[spacing=0]:bg-muted data-[spacing=0]:w-fit! data-[spacing=0]:p-[3px] data-vertical:flex-col data-vertical:items-stretch",
        className
      )}
      {...props}
    >
      <ToggleGroupContext.Provider
        value={{ variant, size, spacing, orientation }}
      >
        {children}
      </ToggleGroupContext.Provider>
    </ToggleGroupPrimitive>
  )
}

function ToggleGroupItem({
  className,
  children,
  variant = "default",
  size = "default",
  ...props
}: TogglePrimitive.Props & VariantProps<typeof toggleVariants>) {
  const context = React.useContext(ToggleGroupContext)

  return (
    <TogglePrimitive
      data-slot="toggle-group-item"
      data-variant={context.variant || variant}
      data-size={context.size || size}
      data-spacing={context.spacing}
      className={cn(
        "shrink-0 focus:z-10 focus-visible:z-10",
        toggleVariants({
          variant: context.variant || variant,
          size: context.size || size,
        }),
        "group-data-[spacing=0]/toggle-group:rounded-md group-data-[spacing=0]/toggle-group:border-0 group-data-[spacing=0]/toggle-group:bg-transparent group-data-[spacing=0]/toggle-group:px-2.5 group-data-[spacing=0]/toggle-group:text-muted-foreground group-data-[spacing=0]/toggle-group:hover:text-foreground group-data-[spacing=0]/toggle-group:aria-pressed:bg-card group-data-[spacing=0]/toggle-group:aria-pressed:text-foreground group-data-[spacing=0]/toggle-group:aria-pressed:shadow-xs group-data-[spacing=0]/toggle-group:aria-pressed:ring-0 dark:group-data-[spacing=0]/toggle-group:aria-pressed:bg-accent group-data-[spacing=0]/toggle-group:data-[size=default]:h-[1.875rem] group-data-[spacing=0]/toggle-group:data-[size=sm]:h-[1.625rem]",
        className
      )}
      {...props}
    >
      {children}
    </TogglePrimitive>
  )
}

export { ToggleGroup, ToggleGroupItem }
