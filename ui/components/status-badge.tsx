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
import { statusPresentation, type StatusKind } from "@/lib/status";
import { cn } from "@/lib/utils";

const tones: Record<StatusKind, string> = {
  success: "text-success",
  running: "text-success",
  waiting: "text-warning",
  error: "text-destructive",
  paused: "text-muted-foreground",
  neutral: "text-muted-foreground",
};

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
      <span aria-hidden="true" className="flex size-3.5 shrink-0 items-center justify-center">
        <span className="status-pulse relative size-2 rounded-full bg-success" />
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
      className={cn("size-3.5 shrink-0", tones[kind], kind === "running" && "animate-spin")}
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
  const content = (
    <>
      <StatusIcon status={status} />
      <span className="truncate">{label ?? presentation.label}</span>
    </>
  );
  const className = "inline-flex max-w-full items-center gap-1.5 text-sm font-normal whitespace-nowrap text-foreground";
  return href ? (
    <Link href={href} title={title} className={cn(className, "hover:underline")}>{content}</Link>
  ) : (
    <span title={title} className={className}>{content}</span>
  );
}
