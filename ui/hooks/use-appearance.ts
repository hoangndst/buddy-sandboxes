"use client";

import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { useTheme } from "@teispace/next-themes";
import { useMounted } from "@/hooks/use-mounted";
import { motionKey, paletteKey, parseMotion, parsePalette, type MotionId, type PaletteId } from "@/lib/appearance";

export type Mode = "light" | "dark" | "system";
export type RevealOrigin = { x: number; y: number };

const changeEvent = "buddy-appearance";
const prefersReduced = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;

function subscribe(notify: () => void) {
  // Another tab saved a setting: follow it.
  const onStorage = (event: StorageEvent) => {
    const root = document.documentElement.dataset;
    if (event.key === paletteKey) root.palette = parsePalette(event.newValue);
    else if (event.key === motionKey) root.motion = parseMotion(event.newValue, prefersReduced());
    else return;
    notify();
  };
  window.addEventListener(changeEvent, notify);
  window.addEventListener("storage", onStorage);
  return () => {
    window.removeEventListener(changeEvent, notify);
    window.removeEventListener("storage", onStorage);
  };
}

function save(attribute: "palette" | "motion", key: string, value: string) {
  document.documentElement.dataset[attribute] = value;
  try {
    localStorage.setItem(key, value);
  } catch {
    // Storage can be blocked. The setting still applies until the page closes.
  }
  window.dispatchEvent(new Event(changeEvent));
}

// Full motion spreads the new look out from the pressed control. Reduced motion fades it in.
function transition(apply: () => void, origin?: RevealOrigin) {
  const root = document.documentElement;
  if (root.dataset.motion === "off" || !document.startViewTransition) {
    apply();
    return;
  }
  if (origin) {
    root.style.setProperty("--reveal-x", `${origin.x}px`);
    root.style.setProperty("--reveal-y", `${origin.y}px`);
  }
  root.classList.add("appearance-change");
  const done = () => root.classList.remove("appearance-change");
  document.startViewTransition(() => flushSync(apply)).finished.then(done, done);
}

export function useMotion(): MotionId {
  return useSyncExternalStore(
    subscribe,
    () => parseMotion(document.documentElement.dataset.motion, false),
    () => "full",
  );
}

export function useAppearance() {
  const { theme, setTheme } = useTheme();
  const mounted = useMounted();
  const motion = useMotion();
  const palette = useSyncExternalStore(
    subscribe,
    () => parsePalette(document.documentElement.dataset.palette),
    () => "default" as const,
  );

  return {
    mode: (mounted ? (theme as Mode | undefined) : undefined) ?? "system",
    palette,
    motion,
    setMode: (mode: Mode, origin?: RevealOrigin) => transition(() => setTheme(mode), origin),
    setPalette: (id: PaletteId, origin?: RevealOrigin) => transition(() => save("palette", paletteKey, id), origin),
    setMotion: (id: MotionId) => save("motion", motionKey, id),
  };
}
