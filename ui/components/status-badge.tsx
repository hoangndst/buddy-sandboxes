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
import { statusPresentation, type StatusKind } from "@/lib/status";
import { cn } from "@/lib/utils";

const quietTones: Record<StatusKind, string> = {
  success: "text-success-foreground",
  running: "text-success-foreground",
  waiting: "text-warning-foreground",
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
  quiet = false,
  iconOnly = false,
  className: extra,
}: {
  status?: string | null;
  label?: string;
  href?: string;
  title?: string;
  // Icon and text without a filled badge.
  quiet?: boolean;
  // Only the icon. The label stays available to screen readers and on hover.
  iconOnly?: boolean;
  className?: string;
}) {
  const presentation = statusPresentation(status);
  if (quiet || iconOnly) {
    const text = label ?? presentation.label;
    const icon = <span className={cn("flex size-3.5 shrink-0 items-center justify-center [&_svg]:size-3.5", quietTones[presentation.kind])}><StatusIcon status={status} /></span>;
    if (iconOnly) {
      return (
        <span title={title ?? text} className="inline-flex shrink-0 items-center">
          {icon}
          <span className="sr-only">{text}</span>
        </span>
      );
    }
    const content = <>{icon}<span className="truncate">{text}</span></>;
    const className = cn("inline-flex max-w-full items-center gap-1.5 text-sm font-normal whitespace-nowrap text-foreground", extra);
    return href ? (
      <Link href={href} title={title} className={cn(className, "hover:underline")}>{content}</Link>
    ) : (
      <span title={title} className={className}>{content}</span>
    );
  }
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
