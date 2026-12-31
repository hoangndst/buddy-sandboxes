"use client";

import { useCallback, useState } from "react";
import { useRouter } from "next/navigation";
import { useVisiblePoll } from "@/hooks/use-visible-poll";

// Gaps between checks while a status is changing: about three minutes in total.
const delays = [4_000, 6_000, 9_000, 13_000, 20_000, 30_000, 30_000, 30_000, 40_000];
const slowDelay = 60_000;

// Refreshes the page from the server while `active`, backing off and then stopping.
// `paused` turns true once it stops. `resume` refreshes now and starts over.
// With `hasChanged`, each tick runs that cheaper check, refreshes only on a change, and never stops.
export function useRefreshWhile(active: boolean, hasChanged?: () => Promise<boolean>) {
  const router = useRouter();
  const [done, setDone] = useState(0);
  if (!active && done !== 0) setDone(0);
  const delay = active ? delays[done] ?? (hasChanged ? slowDelay : null) : null;
  useVisiblePoll(async () => {
    setDone((count) => Math.min(count + 1, delays.length));
    if (!hasChanged || (await hasChanged())) router.refresh();
  }, delay);
  const resume = useCallback(() => {
    setDone(0);
    router.refresh();
  }, [router]);
  return { paused: active && delay === null, resume };
}
