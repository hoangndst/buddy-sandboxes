"use client";

import { StatusBadge } from "@/components/status-badge";

export type Thread = {
  id: string;
  title: string;
  agentName?: string;
  agentId?: string;
  status: string;
  warmState?: string;
  updatedAt: string;
  namespace?: string;
  workspaceName?: string;
  warmSandboxName?: string;
  idleExpiresAt?: string;
};

export function ThreadState({ thread, quiet }: { thread: Thread; quiet?: boolean }) {
  return (
    <StatusBadge
      quiet={quiet}
      status={
        thread.status === "archived"
          ? "archived"
          : thread.warmState?.trim().toLowerCase() === "none"
            ? "ready"
            : thread.warmState || thread.status
      }
    />
  );
}
