"use client";

import { useEffect, useSyncExternalStore } from "react";
import { overviewPollInterval, type OverviewData } from "@/lib/buddy-mood";
import { gatewayClientFetch, onClientCacheReset } from "@/lib/gateway-client";

// data is undefined before the first answer and null when no read has succeeded yet.
type LiveOverview = { namespace: string; data: OverviewData | null | undefined };

const initial: LiveOverview = { namespace: "", data: undefined };

let state = initial;
let fetchedAt = 0;
let failures = 0;
let readers = 0;
let generation = 0;
let inFlight = false;
let poll: number | undefined;
const listeners = new Set<() => void>();

function publish(next: LiveOverview) {
  state = next;
  listeners.forEach((notify) => notify());
}

function reset(namespace: string) {
  generation++;
  inFlight = false;
  fetchedAt = 0;
  failures = 0;
  window.clearTimeout(poll);
  publish({ ...initial, namespace });
}

function schedule() {
  window.clearTimeout(poll);
  poll = undefined;
  if (!readers || document.hidden) return;
  const wait = fetchedAt + overviewPollInterval(state.data, failures) - Date.now();
  poll = window.setTimeout(() => void refreshLiveOverview(), Math.max(0, wait));
}

function enter(namespace: string) {
  if (state.namespace !== namespace) reset(namespace);
}

export async function refreshLiveOverview() {
  if (inFlight || !state.namespace) return;
  inFlight = true;
  const current = generation;
  let data: OverviewData | undefined;
  let signedOut = false;
  try {
    const response = await gatewayClientFetch("/api/gateway/overview", { cache: "no-store" });
    signedOut = response.status === 401;
    if (response.ok) data = (await response.json()) as OverviewData;
  } catch {
    data = undefined;
  }
  if (current !== generation) return;
  inFlight = false;
  fetchedAt = Date.now();
  failures = data ? 0 : failures + 1;
  // A failed read keeps the last known state. The next navigation handles an ended session.
  publish({ namespace: state.namespace, data: data ?? (signedOut ? state.data : state.data ?? null) });
  schedule();
}

// Reuses the server-rendered overview, so opening the page costs no second request.
const seeded = new WeakSet<OverviewData>();
export function seedLiveOverview(namespace: string, data: OverviewData | null) {
  enter(namespace);
  // A page restored from history hands back the same object, which may be stale by now.
  if (data && !seeded.has(data)) {
    seeded.add(data);
    fetchedAt = Date.now();
    failures = 0;
    publish({ namespace, data });
    schedule();
  } else if (state.data === undefined) void refreshLiveOverview();
  else schedule();
}

onClientCacheReset(() => {
  // Mounted readers keep their namespace until the refreshed page names another.
  reset(state.namespace);
  if (readers && state.namespace) poll = window.setTimeout(() => { if (state.data === undefined) void refreshLiveOverview(); }, 2_000);
});

function onVisibility() {
  if (fetchedAt) schedule();
}

function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => listeners.delete(notify);
}

// One poller for every reader. It slows down when the workspace is quiet and stops while the tab is hidden.
export function useLiveOverview(namespace: string | undefined, awaitSeed = false) {
  const current = useSyncExternalStore(subscribe, () => state, () => initial);

  useEffect(() => {
    if (!namespace) return;
    enter(namespace);
    if (++readers === 1) document.addEventListener("visibilitychange", onVisibility);
    if (state.data !== undefined) schedule();
    else if (!awaitSeed) {
      window.clearTimeout(poll);
      poll = window.setTimeout(() => { if (state.data === undefined) void refreshLiveOverview(); }, 400);
    }
    return () => {
      if (--readers > 0) return;
      window.clearTimeout(poll);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [namespace, awaitSeed]);

  return namespace && current.namespace === namespace ? current : initial;
}
