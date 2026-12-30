"use client";

import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { useTheme } from "@teispace/next-themes";
import { useMounted } from "@/hooks/use-mounted";
import { defaultPalette, paletteStorageKey, parsePalette, type PaletteId } from "@/lib/palettes";

export type Mode = "light" | "dark" | "system";

const changeEvent = "buddy-palette-change";

function subscribe(notify: () => void) {
  // Another tab saved a palette: follow it.
  const onStorage = (event: StorageEvent) => {
    if (event.key !== paletteStorageKey) return;
    document.documentElement.dataset.palette = parsePalette(event.newValue);
    notify();
  };
  window.addEventListener(changeEvent, notify);
  window.addEventListener("storage", onStorage);
  return () => {
    window.removeEventListener(changeEvent, notify);
    window.removeEventListener("storage", onStorage);
  };
}

const currentPalette = () => parsePalette(document.documentElement.dataset.palette);

export type RevealOrigin = { x: number; y: number };

// Spreads the new look out from the control that was pressed. Browsers without view transitions switch at once.
function reveal(apply: () => void, origin?: RevealOrigin) {
  const root = document.documentElement;
  const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (!origin || still || !document.startViewTransition) {
    apply();
    return;
  }
  root.style.setProperty("--reveal-x", `${origin.x}px`);
  root.style.setProperty("--reveal-y", `${origin.y}px`);
  root.classList.add("appearance-reveal");
  const done = () => root.classList.remove("appearance-reveal");
  document.startViewTransition(() => flushSync(apply)).finished.then(done, done);
}

export function useAppearance() {
  const { theme, setTheme } = useTheme();
  const mounted = useMounted();
  const palette = useSyncExternalStore(subscribe, currentPalette, () => defaultPalette);

  return {
    mode: (mounted ? (theme as Mode | undefined) : undefined) ?? "system",
    palette,
    setMode: (mode: Mode, origin?: RevealOrigin) => reveal(() => setTheme(mode), origin),
    setPalette: (id: PaletteId, origin?: RevealOrigin) =>
      reveal(() => {
        document.documentElement.dataset.palette = id;
        try {
          localStorage.setItem(paletteStorageKey, id);
        } catch {
          // Storage can be blocked. The palette still applies until the page closes.
        }
        window.dispatchEvent(new Event(changeEvent));
      }, origin),
  };
}
