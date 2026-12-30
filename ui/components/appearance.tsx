"use client";

import type { MouseEvent } from "react";
import { Check, Desktop, Moon, PaintBrushBroad, Sun } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverDescription, PopoverHeader, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { useAppearance, type Mode, type RevealOrigin } from "@/hooks/use-appearance";
import { palettes, type PaletteId } from "@/lib/palettes";
import { cn } from "@/lib/utils";

const modes: { id: Mode; label: string; icon: typeof Sun }[] = [
  { id: "light", label: "Light", icon: Sun },
  { id: "dark", label: "Dark", icon: Moon },
  { id: "system", label: "System", icon: Desktop },
];

function originOf(event: MouseEvent<HTMLElement>): RevealOrigin {
  const box = event.currentTarget.getBoundingClientRect();
  return { x: box.left + box.width / 2, y: box.top + box.height / 2 };
}

// The wrapper sets data-palette, so the regular color utilities paint this sample in that palette.
function PalettePreview({ id }: { id: PaletteId }) {
  return (
    <span data-palette={id} aria-hidden="true" className="flex h-14 w-full gap-1 overflow-hidden rounded-md bg-sidebar p-1 ring-1 ring-foreground/10">
      <span className="flex w-1/4 flex-col gap-1 p-0.5">
        <span className="h-1.5 w-full rounded-full bg-sidebar-primary" />
        <span className="h-1 w-3/4 rounded-full bg-sidebar-foreground/35" />
        <span className="h-1 w-2/3 rounded-full bg-sidebar-foreground/35" />
      </span>
      <span className="flex flex-1 flex-col justify-between rounded-sm bg-background p-1.5">
        <span className="h-1.5 w-1/2 rounded-full bg-foreground/80" />
        <span className="flex items-end justify-between">
          <span className="h-1 w-1/3 rounded-full bg-muted-foreground/50" />
          <span className="h-2.5 w-5 rounded-sm bg-primary" />
        </span>
      </span>
    </span>
  );
}

export function AppearanceControls({ wide = false }: { wide?: boolean }) {
  const { mode, palette, setMode, setPalette } = useAppearance();
  return (
    <div className="flex flex-col gap-4">
      <div role="group" aria-label="Mode" className="grid grid-cols-3 gap-0.5 rounded-lg bg-muted p-[3px]">
        {modes.map((item) => (
          <button
            key={item.id}
            type="button"
            aria-pressed={mode === item.id}
            onClick={(event) => setMode(item.id, originOf(event))}
            className="flex h-8 items-center justify-center gap-1.5 rounded-md text-sm font-medium text-muted-foreground transition-[background-color,color,box-shadow] outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/35 aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-xs dark:aria-pressed:bg-accent"
          >
            <item.icon className="size-4" weight={mode === item.id ? "fill" : "regular"} aria-hidden="true" />
            {item.label}
          </button>
        ))}
      </div>
      <div role="group" aria-label="Color theme" className={cn("grid grid-cols-2 gap-x-3 gap-y-2.5", wide && "sm:grid-cols-4")}>
        {palettes.map((item) => {
          const selected = palette === item.id;
          return (
            <button
              key={item.id}
              type="button"
              aria-pressed={selected}
              onClick={(event) => setPalette(item.id, originOf(event))}
              className="group/palette flex min-w-0 flex-col gap-1.5 rounded-lg text-left text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35"
            >
              <span className={cn("block w-full rounded-lg p-0.5 ring-2 ring-transparent transition-[box-shadow,scale] duration-200 group-hover/palette:ring-border group-active/palette:scale-[0.97]", selected && "ring-primary group-hover/palette:ring-primary")}>
                <PalettePreview id={item.id} />
              </span>
              <span className={cn("flex items-center gap-1 px-0.5 text-muted-foreground", selected && "font-medium text-foreground")}>
                {item.label}
                {selected && <Check weight="bold" className="animate-pop ml-auto size-3.5 text-primary" aria-hidden="true" />}
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}

export function AppearanceMenu({ className }: { className?: string }) {
  return (
    <Popover>
      <PopoverTrigger render={<Button type="button" variant="outline" size="icon" aria-label="Change appearance" title="Appearance" className={className} />}>
        <PaintBrushBroad aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 max-w-[calc(100vw-2rem)]">
        <PopoverHeader>
          <PopoverTitle>Appearance</PopoverTitle>
          <PopoverDescription>Saved in this browser.</PopoverDescription>
        </PopoverHeader>
        <AppearanceControls />
      </PopoverContent>
    </Popover>
  );
}
