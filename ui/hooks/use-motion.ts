import { useSyncExternalStore } from "react";

const query = "(prefers-reduced-motion: reduce)";

function subscribeMotion(notify: () => void) {
  const media = window.matchMedia(query);
  media.addEventListener("change", notify);
  return () => media.removeEventListener("change", notify);
}

export function motionAllowed() {
  return !window.matchMedia(query).matches;
}

// False during server rendering, so nothing animates before the preference is known.
export function useMotionAllowed() {
  return useSyncExternalStore(subscribeMotion, motionAllowed, () => false);
}

const subscribeNever = () => () => undefined;

export function useHydrated() {
  return useSyncExternalStore(subscribeNever, () => true, () => false);
}
