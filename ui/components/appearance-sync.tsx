"use client";

import { useLayoutEffect } from "react";
import { syncAppearance } from "@/hooks/use-appearance";

// Restores saved choices if React clears them on a development remount, and follows other tabs.
export function AppearanceSync() {
  useLayoutEffect(() => {
    syncAppearance();
    const onStorage = (event: StorageEvent) => syncAppearance(event.key);
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);
  return null;
}
