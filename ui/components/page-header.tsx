import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

export function PageHeader({
  title,
  description,
  actions,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <header
      className={cn(
        "mb-6 flex flex-col justify-between gap-4 sm:flex-row sm:items-center",
        className,
      )}
    >
      <div className="min-w-0 grid gap-1">
        <h1 className="text-2xl font-medium tracking-tight wrap-anywhere">{title}</h1>
        {description ? (
          <p className="max-w-prose text-sm text-muted-foreground">
            {description}
          </p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex w-full shrink-0 flex-wrap items-center gap-2 *:grow sm:w-auto sm:*:grow-0">
          {actions}
        </div>
      ) : null}
    </header>
  );
}
