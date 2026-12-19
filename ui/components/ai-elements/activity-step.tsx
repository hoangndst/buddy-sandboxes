"use client";
import { Children, useState, type ComponentType, type ReactNode } from "react";
import type { IconProps } from "@phosphor-icons/react";
import { StatusIcon } from "@/components/status-badge";
import { traceStatus } from "@/lib/status";
import {
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceDescription,
} from "@/components/ui/trace";
export type ActivityStepProps = {
  title: string;
  status?: string;
  icon?: ComponentType<IconProps>;
  description?: ReactNode;
  children?: ReactNode;
  defaultOpen?: boolean;
};
export function ActivityStep({
  title,
  status,
  icon: Icon,
  description,
  children,
  defaultOpen,
}: ActivityStepProps) {
  const [open, setOpen] = useState<boolean>();
  const line = (
    <TraceLine status={traceStatus(status)}>
      <TraceIcon>{Icon ? <Icon /> : <StatusIcon status={status} />}</TraceIcon>
      <TraceTitle>{title}</TraceTitle>
      {description && <TraceDescription>{description}</TraceDescription>}
    </TraceLine>
  );
  if (Children.toArray(children).length === 0) return line;
  return (
    <TraceCollapsible
      open={open ?? defaultOpen ?? traceStatus(status) === "running"}
      onOpenChange={setOpen}
    >
      <TraceCollapsibleTrigger>{line}</TraceCollapsibleTrigger>
      <TraceCollapsibleContent keepMounted>{children}</TraceCollapsibleContent>
    </TraceCollapsible>
  );
}
