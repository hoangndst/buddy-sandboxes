import { useSyncExternalStore } from "react";

const subscribe = () => () => undefined;

// True after hydration. Use it for output that depends on the browser, such as the saved theme.
export function useMounted() {
  return useSyncExternalStore(subscribe, () => true, () => false);
}
