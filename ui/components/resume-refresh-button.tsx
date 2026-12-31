"use client";

import { ArrowClockwise } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";

export function ResumeRefreshButton({ onClick }: { onClick: () => void }) {
  return (
    <div className="flex items-center gap-2">
      <span role="status" className="text-sm whitespace-nowrap text-muted-foreground">Updates paused</span>
      <Button type="button" variant="outline" onClick={onClick}>
        <ArrowClockwise data-icon="inline-start" aria-hidden="true" />
        Refresh
      </Button>
    </div>
  );
}
