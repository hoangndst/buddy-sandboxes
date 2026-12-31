"use client";

import { useEffect, useEffectEvent, useRef } from "react";

const staleAfter = 30_000;

// Reloads data in a retained tab when the reader comes back after it has gone stale.
export function useRefreshOnReturn(active: boolean, refresh: () => unknown) {
  const loadedAt = useRef(0);
  const run = useEffectEvent(refresh);
  useEffect(() => {
    if (!active) return;
    const now = Date.now();
    if (loadedAt.current && now - loadedAt.current > staleAfter) void run();
    else if (loadedAt.current) return;
    loadedAt.current = now;
  }, [active]);
}
