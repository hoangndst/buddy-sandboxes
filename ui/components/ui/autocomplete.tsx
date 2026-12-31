"use client"

import { Autocomplete as AutocompletePrimitive } from "@base-ui/react/autocomplete"
import { cn } from "@/lib/utils"
import { Input } from "@/components/ui/input"

// A text input that accepts any value and suggests known ones.
const Autocomplete = AutocompletePrimitive.Root

function AutocompleteInput({ className, ...props }: Omit<AutocompletePrimitive.Input.Props, "className"> & { className?: string }) {
  return <AutocompletePrimitive.Input render={<Input className={className} />} {...props} />
}

function AutocompleteContent({ className, ...props }: AutocompletePrimitive.List.Props) {
  return (
    <AutocompletePrimitive.Portal>
      <AutocompletePrimitive.Positioner sideOffset={4} className="isolate z-50">
        <AutocompletePrimitive.Popup
          data-slot="autocomplete-content"
          className={cn("max-h-[min(15rem,var(--available-height))] w-(--anchor-width) min-w-36 origin-(--transform-origin) overflow-x-hidden overflow-y-auto bg-popover text-popover-foreground shadow-md ring-1 ring-foreground/10 duration-100 data-empty:hidden data-[side=bottom]:slide-in-from-top-2 data-[side=top]:slide-in-from-bottom-2 data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95 rounded-lg p-1")}
        >
          <AutocompletePrimitive.List data-slot="autocomplete-list" className={cn(className)} {...props} />
        </AutocompletePrimitive.Popup>
      </AutocompletePrimitive.Positioner>
    </AutocompletePrimitive.Portal>
  )
}

function AutocompleteItem({ className, ...props }: AutocompletePrimitive.Item.Props) {
  return (
    <AutocompletePrimitive.Item
      data-slot="autocomplete-item"
      className={cn(
        "flex w-full cursor-default items-center gap-2 px-2 outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground min-h-7 rounded-md py-1 text-xs/relaxed [&_svg:not([class*='size-'])]:size-3.5",
        className
      )}
      {...props}
    />
  )
}

export { Autocomplete, AutocompleteContent, AutocompleteInput, AutocompleteItem }
