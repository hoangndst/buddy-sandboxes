"use client";

import { useLayoutEffect, useRef, type ReactNode } from "react";

export function TypesetScroll({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const update = () => {
      el.dataset.overflow = el.scrollWidth > el.clientWidth + 1 ? "x" : "";
    };
    update();
    const frame = requestAnimationFrame(update);
    const later = window.setTimeout(update, 80);
    const settle = window.setTimeout(update, 400);
    void document.fonts?.ready.then(update).catch(() => undefined);
    const observer = new ResizeObserver(update);
    observer.observe(el);
    for (const child of el.children) observer.observe(child);
    const mutations = new MutationObserver(() => {
      for (const child of el.children) observer.observe(child);
      update();
    });
    mutations.observe(el, { childList: true, subtree: true, characterData: true });
    el.addEventListener("scroll", update, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      window.clearTimeout(later);
      window.clearTimeout(settle);
      observer.disconnect();
      mutations.disconnect();
      el.removeEventListener("scroll", update);
    };
  }, [children]);

  return (
    <div ref={ref} className="typeset-scroll max-w-full min-w-0">
      {children}
    </div>
  );
}
