"use client";

import { useEffect, useEffectEvent } from "react";

// Calls `poll` every `ms` while the tab is visible. Calls never overlap, and a hidden tab catches up once on return.
export function useVisiblePoll(poll: () => unknown, ms: number | null) {
  const run = useEffectEvent(poll);
  useEffect(() => {
    if (ms === null) return;
    let stopped = false;
    let busy = false;
    let last = Date.now();
    let timer: number | undefined;
    const schedule = () => {
      window.clearTimeout(timer);
      if (stopped || busy || document.hidden) return;
      timer = window.setTimeout(tick, Math.max(0, last + ms - Date.now()));
    };
    const tick = async () => {
      busy = true;
      try {
        await run();
      } catch {
        // The next tick tries again.
      }
      busy = false;
      last = Date.now();
      schedule();
    };
    schedule();
    document.addEventListener("visibilitychange", schedule);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", schedule);
    };
  }, [ms]);
}
