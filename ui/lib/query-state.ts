// View state kept in the URL, such as the open tab or a status filter.
// Tab lists live here so each page, its breadcrumb, and its links agree.

export const executionTabs = ["activity", "response", "logs", "verification"] as const;
export type ExecutionTab = (typeof executionTabs)[number];
export const sandboxTabs = ["overview", "runtime", "workspace", "sessions", "configuration"] as const;
export const connectorTabs = ["catalog", "connected", "audit"] as const;
export const connectorDetailTabs = ["policy", "bindings", "skills", "audit"] as const;
export const credentialTabs = ["keys", "connectors"] as const;
export const agentTabs = ["overview", "connectors", "skills", "memories"] as const;
export const adminResourceTabs = ["sandboxes", "agents", "tasks"] as const;
export const adminSettingsTabs = ["platform", "instructions", "users", "quotas"] as const;

export const sandboxStatuses = ["all", "running", "sleeping", "failed"] as const;
export const scheduleStatuses = ["all", "active", "paused"] as const;
export const skillStatuses = ["all", "enabled", "disabled"] as const;

// A value outside the list, including a missing one, reads as the fallback.
export function readQueryValue<V extends string>(value: string | null | undefined, values: readonly V[], fallback: V): V {
  return values.find((item) => item === value) ?? fallback;
}

// A null value removes its param. Other params keep their place.
export function queryHref(pathname: string, search: string, hash: string, changes: Record<string, string | null>) {
  const params = new URLSearchParams(search);
  for (const [name, value] of Object.entries(changes)) {
    if (value === null) params.delete(name);
    else params.set(name, value);
  }
  const query = params.toString();
  return `${pathname}${query ? `?${query}` : ""}${hash}`;
}

// Updates the address without a server round trip. Passing null lets Next.js copy its history state and update useSearchParams.
export function updateQuery(changes: Record<string, string | null>, history: "push" | "replace" = "push") {
  const { pathname, search, hash } = window.location;
  const href = queryHref(pathname, search, hash, changes);
  if (href === `${pathname}${search}${hash}`) return;
  if (history === "replace") window.history.replaceState(null, "", href);
  else window.history.pushState(null, "", href);
}
