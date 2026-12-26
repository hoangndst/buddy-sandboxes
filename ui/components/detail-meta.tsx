import type { ComponentType, ReactNode } from "react";
import { cn } from "@/lib/utils";

type MetaIcon = ComponentType<{ className?: string; "aria-hidden"?: boolean | "true" }>;

export function DetailMeta({
  items,
  className,
}: {
  items: Array<{
    label: string;
    value: ReactNode;
    icon: MetaIcon;
    valueClassName?: string;
  }>;
  className?: string;
}) {
  const visible = items.filter((item) => item.value !== null && item.value !== undefined && item.value !== "");
  if (!visible.length) return null;
  return (
    <dl className={cn("flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs text-muted-foreground", className)}>
      {visible.map((item) => (
        <div key={item.label} className="flex min-w-0 items-center gap-1.5">
          <dt className="flex shrink-0 items-center">
            <item.icon className="size-3.5" aria-hidden="true" />
            <span className="sr-only">{item.label}</span>
          </dt>
          <dd className={cn("min-w-0", item.valueClassName ?? "truncate")}>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
