"use client";

import { useEffect, useSyncExternalStore } from "react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import type { ActivityPoint } from "@/components/activity-chart";

export type OverviewSandbox = { name: string; phase?: string; suspensionPhase?: string; suspend?: boolean; image?: string; createdAt?: string };
export type OverviewData = {
  sandboxesTotal?: number;
  sandboxesRunning?: number;
  tasksTotal?: number;
  tasksActive?: number;
  agentsTotal?: number;
  credentialsTotal?: number;
  series24h?: ActivityPoint[];
  recentSandboxes?: OverviewSandbox[];
};

// undefined: not loaded yet. null: the API did not answer.
type State = { namespace: string; data: OverviewData | null | undefined; finished: boolean };

const refreshEvery = 30_000;
const celebrateFor = 6_000;
const empty: State = { namespace: "", data: undefined, finished: false };

let state = empty;
let users = 0;
let timer: number | undefined;
let party: number | undefined;
const listeners = new Set<() => void>();

function publish(next: Partial<State>) {
  state = { ...state, ...next };
  listeners.forEach((notify) => notify());
}

async function refresh() {
  if (document.hidden) return;
  const { namespace } = state;
  let data: OverviewData | null;
  try {
    const response = await gatewayClientFetch("/api/gateway/overview", { cache: "no-store" });
    // An ended session is handled by the next navigation, so keep the last known state.
    if (response.status === 401) return;
    data = response.ok ? ((await response.json()) as OverviewData) : null;
  } catch {
    data = null;
  }
  if (state.namespace !== namespace) return;
  const finished = Boolean(state.data?.tasksActive && data && !data.tasksActive);
  publish({ data, ...(finished ? { finished } : {}) });
  if (finished) {
    window.clearTimeout(party);
    party = window.setTimeout(() => publish({ finished: false }), celebrateFor);
  }
}

// One function for every reader, so the last one to leave removes the listener that the first one added.
function wake() {
  void refresh();
}

function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => listeners.delete(notify);
}

// One poller serves every reader. It rests while the tab is hidden.
export function useSystemOverview(namespace: string) {
  const current = useSyncExternalStore(subscribe, () => state, () => empty);

  useEffect(() => {
    if (state.namespace !== namespace) publish({ ...empty, namespace });
    void refresh();
  }, [namespace]);

  useEffect(() => {
    if (++users === 1) {
      timer = window.setInterval(wake, refreshEvery);
      document.addEventListener("visibilitychange", wake);
    }
    return () => {
      if (--users > 0) return;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", wake);
    };
  }, []);

  return current.namespace === namespace ? current : empty;
}
