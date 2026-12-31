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
          className={cn("cn-autocomplete-content")}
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
        "cn-autocomplete-item",
        className
      )}
      {...props}
    />
  )
}

export { Autocomplete, AutocompleteContent, AutocompleteInput, AutocompleteItem }
