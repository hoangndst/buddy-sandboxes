"use client";

import Link from "next/link";
import type { MouseEvent, ReactNode } from "react";
import { Desktop, Moon, SlidersHorizontal, Sun } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { useAppearance, type Mode, type RevealOrigin } from "@/hooks/use-appearance";
import { motions, palettes, type PaletteId } from "@/lib/appearance";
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

function Setting({ label, note, children }: { label: string; note?: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      {children}
      {note && <span className="text-xs text-muted-foreground">{note}</span>}
    </div>
  );
}

function Segments<T extends string>({ label, value, items, onSelect }: {
  label: string;
  value: T;
  items: readonly { id: T; label: string; icon?: typeof Sun }[];
  onSelect: (id: T, event: MouseEvent<HTMLElement>) => void;
}) {
  return (
    <div role="group" aria-label={label} className="grid auto-cols-fr grid-flow-col rounded-md bg-muted p-0.5">
      {items.map((item) => (
        <button
          key={item.id}
          type="button"
          aria-pressed={value === item.id}
          onClick={(event) => onSelect(item.id, event)}
          className="flex h-7 items-center justify-center gap-1.5 rounded-[calc(var(--radius)*0.6)] border border-transparent text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 aria-pressed:border-border aria-pressed:bg-card aria-pressed:text-foreground dark:aria-pressed:bg-accent"
        >
          {item.icon && <item.icon className="size-3.5" aria-hidden="true" />}
          {item.label}
        </button>
      ))}
    </div>
  );
}

// The wrapper sets data-palette, so the regular color utilities paint this sample in that theme.
function PalettePreview({ id }: { id: PaletteId }) {
  return (
    <span data-palette={id} aria-hidden="true" className="flex h-9 w-full overflow-hidden rounded-sm border bg-background">
      <span className="w-1/4 border-r bg-sidebar" />
      <span className="flex flex-1 items-end justify-between p-1.5">
        <span className="flex w-1/2 flex-col gap-1">
          <span className="h-1 w-full bg-foreground/80" />
          <span className="h-1 w-2/3 bg-muted-foreground/50" />
        </span>
        <span className="flex gap-1">
          <span className="size-2 rounded-full bg-success" />
          <span className="size-2 rounded-full bg-destructive" />
          <span className="h-2 w-4 rounded-[2px] bg-primary" />
        </span>
      </span>
    </span>
  );
}

export function AppearanceControls({ wide = false }: { wide?: boolean }) {
  const { mode, palette, motion, setMode, setPalette, setMotion } = useAppearance();
  return (
    <div className={cn("flex flex-col gap-4", wide && "gap-5")}>
      <Setting label="Mode">
        <Segments label="Mode" value={mode} items={modes} onSelect={(id, event) => setMode(id, originOf(event))} />
      </Setting>
      <Setting label="Theme">
        <div role="group" aria-label="Theme" className={cn("grid grid-cols-2 gap-2", wide && "sm:grid-cols-3")}>
          {palettes.map((item) => (
            <button
              key={item.id}
              type="button"
              aria-pressed={palette === item.id}
              onClick={(event) => setPalette(item.id, originOf(event))}
              className="flex min-w-0 flex-col gap-1 rounded-md border p-1.5 text-left text-xs text-muted-foreground outline-none hover:border-input hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40 aria-pressed:border-primary aria-pressed:text-foreground aria-pressed:ring-1 aria-pressed:ring-primary"
            >
              <PalettePreview id={item.id} />
              <span className="truncate px-0.5">{item.label}</span>
            </button>
          ))}
        </div>
      </Setting>
      <Setting label="Motion" note={motions.find((item) => item.id === motion)?.description}>
        <Segments label="Motion" value={motion} items={motions} onSelect={setMotion} />
      </Setting>
    </div>
  );
}

export function AppearanceMenu() {
  return (
    <Popover>
      <PopoverTrigger render={<Button type="button" variant="ghost" size="icon" aria-label="Appearance settings" title="Appearance" />}>
        <SlidersHorizontal aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-72 max-w-[calc(100vw-2rem)]">
        <div className="flex items-center justify-between">
          <PopoverTitle className="font-semibold">Appearance</PopoverTitle>
          <Link href="/account/settings" className="text-xs text-muted-foreground hover:underline">All settings</Link>
        </div>
        <AppearanceControls />
      </PopoverContent>
    </Popover>
  );
}
