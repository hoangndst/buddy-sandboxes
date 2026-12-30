"use client";

import { useEffect, useId } from "react";
import { InlineScript } from "@/components/inline-script";
import { formatRelativeTime } from "@/lib/relative-time";

function parsedTime(value: string) {
  const time = Date.parse(value);
  return Number.isFinite(time) ? time : null;
}

function stableDate(value: string) {
  const time = parsedTime(value);
  return time === null ? value : new Date(time).toISOString().slice(0, 10);
}

const formats = {
  date: { dateStyle: "medium" },
  datetime: { dateStyle: "medium", timeStyle: "short" },
} as const;

function localLabel(value: string, variant: "date" | "datetime") {
  const date = new Date(value);
  return date.toLocaleString(undefined, formats[variant]);
}

export function LocalTime({
  value,
  variant = "datetime",
  fallback = "-",
  className,
}: {
  value?: string | null;
  variant?: "date" | "datetime";
  fallback?: string;
  className?: string;
}) {
  const id = useId();
  if (!value || parsedTime(value) === null) return fallback;
  return (
    <>
      <time id={id} dateTime={value} className={className} suppressHydrationWarning>
        {localLabel(value, variant)}
      </time>
      <InlineScript
        html={`{var n=document.getElementById(${JSON.stringify(id)});if(n){var d=new Date(${JSON.stringify(value)});n.textContent=d.toLocaleString(undefined,${JSON.stringify(formats[variant])});n.title=d.toLocaleString()}}`}
      />
    </>
  );
}

export function RelativeTime({
  value,
  fallback = "-",
  className,
}: {
  value?: string | null;
  fallback?: string;
  className?: string;
}) {
  const id = useId();
  const iso = value && parsedTime(value) !== null ? value : null;

  useEffect(() => {
    if (!iso) return;
    const node = document.getElementById(id);
    if (!(node instanceof HTMLTimeElement)) return;
    const render = () => {
      node.textContent = formatRelativeTime(iso) || fallback;
      node.title = new Date(iso).toLocaleString();
    };
    render();
    const timer = window.setInterval(render, 30_000);
    return () => window.clearInterval(timer);
  }, [fallback, id, iso]);

  if (!iso) return fallback;

  const client = typeof window !== "undefined";
  return (
    <>
      <time
        id={id}
        dateTime={iso}
        className={className}
        title={client ? new Date(iso).toLocaleString() : undefined}
        suppressHydrationWarning
      >
        {client ? formatRelativeTime(iso) || fallback : stableDate(iso)}
      </time>
      <InlineScript
        html={`{var n=document.getElementById(${JSON.stringify(id)});if(n){var iso=${JSON.stringify(iso)};var time=Date.parse(iso);if(isFinite(time)){var diff=time-Date.now();var abs=Math.abs(diff);var minute=60000;var label="just now";if(abs>=minute){var units=[["y",365*24*60*minute],["mo",30*24*60*minute],["w",7*24*60*minute],["d",24*60*minute],["h",60*minute],["m",minute]];for(var i=0;i<units.length;i++){if(abs>=units[i][1]){var count=Math.floor(abs/units[i][1]);label=diff<0?count+units[i][0]+" ago":"in "+count+units[i][0];break;}}}n.textContent=label;n.title=new Date(iso).toLocaleString();}}}`}
      />
    </>
  );
}
