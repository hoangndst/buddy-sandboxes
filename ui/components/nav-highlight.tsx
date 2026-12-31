"use client";

import { useLayoutEffect, useRef } from "react";
import { motionAllowed } from "@/hooks/use-motion";

// Where the highlight sat before the current link changed.
let previousTop: number | undefined;

// The marker behind the current sidebar link. It slides over from the previous link.
export function NavHighlight() {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const top = element.getBoundingClientRect().top;
    if (previousTop !== undefined && previousTop !== top && motionAllowed()) {
      element.animate([{ translate: `0 ${previousTop - top}px` }, { translate: "0 0" }], { duration: 220, easing: "cubic-bezier(0.2, 0, 0, 1)" });
    }
    previousTop = undefined;
    return () => {
      previousTop = element.isConnected ? element.getBoundingClientRect().top : undefined;
    };
  }, []);
  return <span ref={ref} aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-md bg-sidebar-accent before:absolute before:inset-y-1.5 before:left-0 before:w-0.5 before:bg-primary-text before:[display:var(--nav-indicator)] group-data-[collapsible=icon]:size-8" />;
}
