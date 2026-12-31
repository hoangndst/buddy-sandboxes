"use client";

import { useEffect, useState } from "react";
import { motionAllowed, useMotionAllowed } from "@/hooks/use-motion";
import { createTextPacer, revealTickMs } from "@/lib/smooth-text";

// Reveals live text word by word. Text that was already there when `live` was false shows at once.
export function useSmoothText(text: string, { live, finishing }: { live: boolean; finishing: boolean }) {
  const allowed = useMotionAllowed();
  const [pacer] = useState(() => createTextPacer(live && motionAllowed() && !document.hidden ? "" : text));
  const [view, setView] = useState(() => ({ shown: pacer.text, source: text, paced: pacer.pending }));

  useEffect(() => {
    let timer: number | undefined;
    const publish = (paced: boolean) => {
      const shown = pacer.text;
      setView((current) => (current.shown === shown && current.source === text && current.paced === paced ? current : { shown, source: text, paced }));
    };
    const snap = () => {
      window.clearTimeout(timer);
      pacer.snap(text);
      publish(false);
    };
    const tick = () => {
      pacer.step(performance.now());
      publish(true);
      if (pacer.pending) timer = window.setTimeout(tick, revealTickMs);
    };
    const onVisibility = () => { if (document.hidden && pacer.pending) snap(); };
    if (!live || !allowed || document.hidden || !pacer.push(text, performance.now(), finishing)) {
      pacer.snap(text);
      timer = window.setTimeout(() => publish(false), 0);
    } else if (pacer.pending) {
      timer = window.setTimeout(tick, 0);
      document.addEventListener("visibilitychange", onVisibility);
    } else {
      timer = window.setTimeout(() => publish(true), 0);
    }
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [pacer, text, live, finishing, allowed]);

  const instant = !live || !allowed || !text.startsWith(view.source);
  return { text: instant ? text : view.shown, pacing: !instant && view.paced };
}
