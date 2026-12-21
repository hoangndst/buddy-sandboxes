"use client";
import Link from "next/link";
import type { ComponentProps } from "react";
import {
  CheckCircleIcon,
  ClockIcon,
  SpinnerIcon,
  XCircleIcon,
  PauseCircleIcon,
} from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { statusPresentation } from "@/lib/status";
export function StatusIcon({
  status,
  ...props
}: { status?: string | null } & ComponentProps<typeof CheckCircleIcon>) {
  const kind = statusPresentation(status).kind;
  const Icon =
    kind === "running"
      ? SpinnerIcon
      : kind === "success"
        ? CheckCircleIcon
        : kind === "waiting"
          ? ClockIcon
          : kind === "error"
            ? XCircleIcon
            : kind === "paused"
              ? PauseCircleIcon
              : null;
  return Icon ? (
    <Icon
      aria-hidden="true"
      {...props}
      className={
        kind === "running"
          ? "animate-spin motion-reduce:animate-none"
          : undefined
      }
    />
  ) : null;
}
export function StatusBadge({
  status,
  label,
  href,
  title,
}: {
  status?: string | null;
  label?: string;
  href?: string;
  title?: string;
}) {
  const presentation = statusPresentation(status);
  return (
    <Badge
      variant={presentation.tone}
      title={title}
      render={href ? <Link href={href} /> : undefined}
    >
      <StatusIcon status={status} data-icon="inline-start" />
      {label ?? presentation.label}
    </Badge>
  );
}
