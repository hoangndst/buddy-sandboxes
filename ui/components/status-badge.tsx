"use client";

import { Badge } from "@/components/ui/badge";
import {
  CheckCircleIcon,
  ClockIcon,
  SpinnerIcon,
  XCircleIcon,
} from "@phosphor-icons/react";

const statusIcon = (status: string) => {
  const props = { "data-icon": "inline-start" as const, "aria-hidden": true };
  switch (status.trim().toLowerCase()) {
    case "succeeded":
    case "success":
    case "completed":
    case "connected":
    case "ready":
    case "enabled":
      return <CheckCircleIcon {...props} />;
    case "failed":
    case "error":
    case "canceled":
    case "cancelled":
    case "terminated":
    case "disconnected":
    case "budgetexceeded":
    case "testtamperingdetected":
      return <XCircleIcon {...props} />;
    case "waking":
    case "resuming":
    case "running":
    case "verifying":
      return <SpinnerIcon {...props} className="animate-spin" />;
    case "pending":
    case "queued":
    case "starting":
    case "scheduled":
    case "creating":
    case "connecting":
      return <ClockIcon {...props} />;
    default:
      return null;
  }
};

export function StatusBadge({
  status,
  label,
}: {
  status?: string | null;
  label?: string;
}) {
  const value = status?.trim() || "Unknown";
  const formatted = value
    .replace(/[_-]+/g, " ")
    .replace(/\b\w/g, (letter) => letter.toUpperCase());
  const display = label?.toLowerCase().startsWith(value.toLowerCase())
    ? formatted + label.slice(value.length)
    : (label ?? formatted);
  return (
    <Badge
      variant={
        ["failed", "error", "budgetexceeded", "testtamperingdetected"].includes(
          value.toLowerCase(),
        )
          ? "destructive"
          : [
                "running",
                "waking",
                "suspended",
                "completed",
                "ready",
                "enabled",
              ].includes(value.toLowerCase())
            ? "secondary"
            : "outline"
      }
    >
      {statusIcon(value)}
      {display}
    </Badge>
  );
}
