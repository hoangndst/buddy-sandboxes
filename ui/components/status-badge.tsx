"use client";
import Link from "next/link";
import type { ComponentProps } from "react";
import {
  ArchiveIcon,
  CheckCircleIcon,
  ClockIcon,
  MinusCircleIcon,
  PauseCircleIcon,
  ProhibitIcon,
  QuestionIcon,
  SpinnerIcon,
  XCircleIcon,
} from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { statusPresentation } from "@/lib/status";

function statusKey(status?: string | null) {
  return (status?.trim() || "").toLowerCase().replace(/[\s_-]+/g, "");
}

export function StatusIcon({
  status,
  ...props
}: { status?: string | null } & ComponentProps<typeof CheckCircleIcon>) {
  const kind = statusPresentation(status).kind;
  const key = statusKey(status);
  if (key === "running" || key === "runningturn") {
    return (
      <span aria-hidden="true" data-icon="inline-start" className="relative mx-0.5 flex size-2 shrink-0">
        <span className="absolute inset-0 rounded-full bg-success opacity-60 motion-safe:animate-ping" />
        <span className="relative size-2 rounded-full bg-success" />
      </span>
    );
  }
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
              : key === "disabled"
                ? ProhibitIcon
                : key === "archived"
                  ? ArchiveIcon
                  : key === "skipped"
                    ? MinusCircleIcon
                    : QuestionIcon;
  return (
    <Icon
      aria-hidden="true"
      {...props}
      className={
        kind === "running"
          ? "animate-spin motion-reduce:animate-none"
          : undefined
      }
    />
  );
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
      className="max-w-full"
      render={href ? <Link href={href} /> : undefined}
    >
      <StatusIcon status={status} data-icon="inline-start" />
      <span className="truncate">{label ?? presentation.label}</span>
    </Badge>
  );
}
