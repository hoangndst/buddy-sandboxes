"use client";

import { useRouter, useSearchParams } from "next/navigation";
import { queryHref, readQueryValue, updateQuery } from "@/lib/query-state";

type Options = {
  // "replace" suits filters and automatic corrections. Tabs push, so Back returns to the previous tab.
  history?: "push" | "replace";
  // Use "server" when the page loads data for the value on the server.
  navigate?: "shallow" | "server";
  // Keep the param when it equals the fallback. Use it when the fallback can change.
  alwaysWrite?: boolean;
};

// The value comes only from the URL. The fallback and unknown values leave the param out, unless alwaysWrite is set.
export function useQueryState<V extends string>(name: string, values: readonly V[], fallback: V, { history = "push", navigate = "shallow", alwaysWrite = false }: Options = {}) {
  const requested = useSearchParams().get(name);
  const value = readQueryValue(requested, values, fallback);
  const router = useRouter();
  const setValue = (next: string) => {
    if (!values.some((item) => item === next)) return;
    // Choosing the shown default pins it when the default can change. Otherwise an unchanged value does nothing.
    if (next === value && (!alwaysWrite || requested === next)) return;
    // The address may still be waiting on a server navigation, so compare with it directly.
    if (new URLSearchParams(window.location.search).get(name) === next) return;
    const changes = { [name]: next === fallback && !alwaysWrite ? null : next };
    if (navigate === "shallow") return updateQuery(changes, history);
    const { pathname, search, hash } = window.location;
    const href = queryHref(pathname, search, hash, changes);
    if (history === "replace") router.replace(href, { scroll: false });
    else router.push(href, { scroll: false });
  };
  return [value, setValue] as const;
}

// The open tab of a page, kept in ?tab=.
export function useTabState<V extends string>(values: readonly V[], fallback: V, options?: Options) {
  return useQueryState("tab", values, fallback, options);
}

// A list filter kept in ?status=. Changing it replaces the history entry.
export function useStatusState<V extends string>(values: readonly V[], fallback: V) {
  return useQueryState("status", values, fallback, { history: "replace" });
}
