"use client";

import { useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import {
  ClockIcon,
  ListBulletsIcon,
  ShieldCheckIcon,
  UserIcon,
  XIcon,
} from "@phosphor-icons/react";
import { ApprovalsPanel } from "@/components/approvals-panel";
import { Buddy } from "@/components/buddy";
import { Button } from "@/components/ui/button";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { HarnessIcon, hasHarnessLogo } from "@/app/(console)/agents/harness-icon";
import { ThreadState, type Thread } from "@/app/(console)/threads/thread-state";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { describeCron, type Schedule } from "@/lib/schedule";
import { formatRelativeTime } from "@/lib/relative-time";
import { cn } from "@/lib/utils";

const panelTabs = [
  { value: "activity", label: "Activity", icon: ListBulletsIcon },
  { value: "approvals", label: "Approvals", icon: ShieldCheckIcon },
  { value: "identity", label: "Identity", icon: UserIcon },
] as const;

export function ThreadSidePanel({
  thread,
  agentId,
  agentName,
  agentHarnessId,
  threadId,
  namespace,
  canRevoke,
  pendingCount = 0,
  identity,
  onClose,
  onChanged,
}: {
  thread: Thread;
  agentId?: string;
  agentName?: string | null;
  agentHarnessId?: string;
  threadId: string;
  namespace?: string;
  canRevoke: boolean;
  pendingCount?: number;
  identity: ReactNode;
  onClose: () => void;
  onChanged?: () => void;
}) {
  const [tab, setTab] = useState("activity");
  const name = agentName?.trim() || "Buddy";
  const runtimeLogo = hasHarnessLogo(agentHarnessId) ? agentHarnessId : undefined;

  return (
    <section data-thread-side-panel="" className="flex h-full min-h-0 min-w-0 flex-col overflow-hidden bg-background">
      <header className="relative flex shrink-0 flex-col items-center gap-0.5 bg-background px-3 pt-7 pb-2">
        <Button type="button" variant="ghost" size="icon-sm" className="absolute top-2 right-2 max-sm:size-8" aria-label="Close panel" onClick={onClose}>
          <XIcon aria-hidden="true" />
        </Button>
        {runtimeLogo ? (
          <span className="flex size-20 items-center justify-center" data-thread-runtime-logo={runtimeLogo}>
            <HarnessIcon id={runtimeLogo} className="size-12" size={48} />
          </span>
        ) : (
          <Buddy mood="idle" crop="full" className="size-20" label={name} />
        )}
        <p className="max-w-full truncate text-base font-semibold">{name}</p>
        <ThreadState thread={thread} quiet />
      </header>
      <Tabs value={tab} onValueChange={setTab} className="flex min-h-0 flex-1 flex-col gap-0">
        <div className="flex shrink-0 justify-center px-3 pb-1.5">
          <TabsList className="h-8 w-full max-w-xs max-sm:h-10">
            {panelTabs.map((item) => {
              const Icon = item.icon;
              return (
                <TabsTrigger key={item.value} value={item.value} aria-label={pendingCount > 0 && item.value === "approvals" ? `Approvals, ${pendingCount} waiting` : item.label} title={item.label} className="px-0">
                  <Icon aria-hidden="true" />
                </TabsTrigger>
              );
            })}
          </TabsList>
        </div>
        <TabsContent value="activity" className="flex min-h-0 flex-1 flex-col overflow-y-auto">
          <ThreadSchedules agentId={agentId} threadId={threadId} />
        </TabsContent>
        <TabsContent value="approvals" className="min-h-0 flex-1 overflow-y-auto">
          <ApprovalsPanel namespace={namespace} canRevoke={canRevoke} stacked onChanged={onChanged} />
        </TabsContent>
        <TabsContent value="identity" className="min-h-0 flex-1 overflow-y-auto px-3 py-2">
          {identity}
        </TabsContent>
      </Tabs>
    </section>
  );
}

function ThreadSchedules({ agentId, threadId }: { agentId?: string; threadId: string }) {
  const [schedules, setSchedules] = useState<Schedule[] | null>(null);
  const [error, setError] = useState("");
  const visibleSchedules = agentId ? schedules : [];

  useEffect(() => {
    if (!agentId) return;
    const controller = new AbortController();
    void gatewayClientFetch("/api/gateway/schedules", { cache: "no-store", signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        const body = (await response.json()) as { schedules?: Schedule[] | null };
        const rows = (body.schedules ?? []).filter((schedule) => schedule.agentId === agentId);
        const forThread = rows.filter((schedule) => schedule.threadId === threadId);
        setSchedules(forThread.length ? forThread : rows);
        setError("");
      })
      .catch((cause) => {
        if (!controller.signal.aborted) {
          setSchedules([]);
          setError(cause instanceof Error ? cause.message : "Could not load schedules");
        }
      });
    return () => controller.abort();
  }, [agentId, threadId]);

  const count = visibleSchedules?.length ?? 0;
  const heading = visibleSchedules === null ? "Scheduled tasks" : count === 1 ? "1 scheduled task" : `${count} scheduled tasks`;
  const empty = Boolean(visibleSchedules && visibleSchedules.length === 0 && !error);

  return (
    <div
      className={cn(
        "flex flex-col gap-1 px-3 py-2",
        empty && "items-center text-center",
      )}
      data-thread-schedules=""
      data-schedules-empty={empty ? "" : undefined}
    >
      <h3 className="text-sm font-medium">{heading}</h3>
      {error ? <p className="text-xs text-muted-foreground wrap-anywhere">{error}</p> : null}
      {visibleSchedules === null ? <p className="text-xs text-muted-foreground">Loading schedules</p> : null}
      {empty ? (
        <Empty className="w-full flex-none border-0 p-0">
          <EmptyHeader>
            <EmptyTitle>No scheduled tasks</EmptyTitle>
          </EmptyHeader>
        </Empty>
      ) : null}
      {visibleSchedules?.map((schedule) => (
        <Link
          key={schedule.id}
          prefetch={false}
          href={`/schedules/${encodeURIComponent(schedule.id)}`}
          className="flex min-w-0 items-start gap-2.5 rounded-md px-1 py-2 hover:bg-muted/40"
        >
          <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full bg-muted">
            <ClockIcon aria-hidden="true" className="size-3.5" />
          </span>
          <span className="min-w-0">
            <span className="block truncate text-sm font-medium">{schedule.name}</span>
            <span className="block truncate text-xs text-muted-foreground">
              {schedule.suspended ? "Paused" : formatRelativeTime(schedule.nextRunAt) || "Scheduled"}
            </span>
            <span className="block truncate text-xs text-muted-foreground">{describeCron(schedule.cronExpr)}</span>
          </span>
        </Link>
      ))}
      {agentId ? (
        <Button variant="link" size="sm" className={cn("h-auto px-1", empty ? "justify-center" : "justify-start")} nativeButton={false} render={<Link href="/schedules" />}>
          See all scheduled tasks
        </Button>
      ) : null}
    </div>
  );
}
