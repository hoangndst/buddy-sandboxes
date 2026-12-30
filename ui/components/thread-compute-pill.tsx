"use client";

import { useEffect, useState } from "react";

import { StatusBadge } from "@/components/status-badge";
import { useMounted } from "@/hooks/use-mounted";

function formatRemaining(ms: number) {
  if (ms <= 0) return "0m";
  const totalSeconds = Math.ceil(ms / 1000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  if (minutes <= 0) return `${seconds}s`;
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours}h ${rest}m` : `${hours}h`;
}

function useCountdown(expiresAt?: string | null) {
  const target = expiresAt ? new Date(expiresAt).getTime() : null;
  const valid = target !== null && !Number.isNaN(target);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!valid || target === null) return;
    let timer: number | undefined;
    const schedule = () => {
      const remaining = target - Date.now();
      if (remaining <= 0) {
        setNow(Date.now());
        return;
      }
      const delay = remaining <= 60_000 ? 1000 : 15_000;
      timer = window.setTimeout(() => {
        setNow(Date.now());
        schedule();
      }, delay);
    };
    schedule();
    return () => {
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [valid, target]);

  if (!valid || target === null) return null;
  return Math.max(0, target - now);
}

function computePresentation(
  state: string,
  remaining: number | null,
  workspaceName?: string | null,
): {
  status: string;
  label?: string;
  href?: string;
  title?: string;
} | null {
  const sandboxHref = workspaceName
    ? `/sandboxes/${encodeURIComponent(workspaceName)}`
    : undefined;
  const terminalHref = workspaceName
    ? `/sandboxes/${encodeURIComponent(workspaceName)}/terminal`
    : undefined;

  switch (state) {
    case "none":
      return null;
    case "waking":
      return { status: "waking" };
    case "running_turn":
      return { status: "running" };
    case "idle_warm":
      return {
        status: "ready",
        label:
          remaining === null ? "Warm" : `Warm ${formatRemaining(remaining)}`,
        href: terminalHref,
        title: terminalHref ? "Open sandbox terminal" : undefined,
      };
    case "suspending":
      return { status: "suspending" };
    case "waiting_for_input_detached":
      return {
        status: "waiting_for_input_detached",
        href: sandboxHref,
        title: "Wakes when you reply",
      };
    case "idle_cold":
    case "sleeping":
      return {
        status: "sleeping",
        href: sandboxHref,
        title: sandboxHref ? "Open sandbox" : undefined,
      };
    default:
      return { status: "ready" };
  }
}

export function ThreadComputePill({
  warmState,
  idleExpiresAt,
  workspaceName,
}: {
  warmState?: string | null;
  idleExpiresAt?: string | null;
  workspaceName?: string | null;
}) {
  const state = warmState?.trim().toLowerCase() || "none";
  // The server clock differs from the browser clock, so the countdown starts after hydration.
  const mounted = useMounted();
  const remaining = useCountdown(mounted && state === "idle_warm" ? idleExpiresAt : null);
  const presentation = computePresentation(state, remaining, workspaceName);

  if (!presentation) return null;

  return (
    <StatusBadge
      status={presentation.status}
      label={presentation.label}
      href={presentation.href}
      title={presentation.title}
    />
  );
}
