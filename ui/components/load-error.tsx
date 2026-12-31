"use client";

import { useRouter } from "next/navigation";
import { WarningCircleIcon } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export function LoadError({
  title,
  message,
  onRetry,
  refreshOnRetry = false,
  className,
}: {
  title: string;
  message?: string;
  onRetry?: () => void;
  // Lets server components offer a retry that reloads the route.
  refreshOnRetry?: boolean;
  className?: string;
}) {
  const router = useRouter();
  const retry = onRetry ?? (refreshOnRetry ? () => router.refresh() : undefined);
  return (
    <div
      role="alert"
      data-load-error
      className={cn(
        "flex flex-col items-start gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 sm:flex-row sm:items-center sm:justify-between",
        className,
      )}
    >
      <div className="flex min-w-0 items-start gap-2.5">
        <WarningCircleIcon
          aria-hidden="true"
          className="mt-0.5 size-4 shrink-0 text-destructive"
        />
        <div className="min-w-0 grid gap-0.5">
          <p className="text-sm font-medium text-foreground">{title}</p>
          {message ? (
            <p className="text-xs text-muted-foreground">{message}</p>
          ) : null}
        </div>
      </div>
      {retry ? (
        <Button type="button" size="sm" variant="outline" className="w-full sm:w-auto" onClick={retry}>
          Retry
        </Button>
      ) : null}
    </div>
  );
}
