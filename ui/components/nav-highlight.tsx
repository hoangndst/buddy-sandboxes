"use client";

import { useLayoutEffect, useRef } from "react";

// Viewport position of the previous highlight. The sidebar is fixed, so page scroll does not affect it.
let previousTop: number | undefined;

// The highlight behind the current page's link. It slides over from the link that was current before.
export function NavHighlight() {
  const ref = useRef<HTMLSpanElement>(null);

  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const top = element.getBoundingClientRect().top;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (previousTop !== undefined && previousTop !== top && !still) {
      element.animate(
        [{ translate: `0 ${previousTop - top}px` }, { translate: "0 0" }],
        { duration: 340, easing: "cubic-bezier(0.3, 1.15, 0.4, 1)" },
      );
    }
    return () => {
      previousTop = element.getBoundingClientRect().top;
    };
  }, []);

  return (
    <span
      ref={ref}
      aria-hidden="true"
      className="absolute inset-0 rounded-lg bg-sidebar-accent group-data-[collapsible=icon]:size-9"
    />
  );
}
