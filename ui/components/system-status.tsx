"use client";

import Link from "next/link";
import { Buddy } from "@/components/buddy";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { useSystemOverview } from "@/hooks/use-system-status";
import { systemSnapshot, systemStatus } from "@/lib/buddy-mood";

export function SidebarStatus({ namespace }: { namespace: string }) {
  const { data, finished } = useSystemOverview(namespace);
  const { setOpenMobile } = useSidebar();
  const status = data === undefined ? undefined : systemStatus(data && systemSnapshot(data));
  const title = finished && status?.mood !== "worried" ? "All tasks finished" : status?.title;

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          size="lg"
          tooltip={title}
          render={<Link prefetch={false} href={status?.href ?? "/"} onNavigate={() => setOpenMobile(false)} />}
        >
          <Buddy
            mood={!status ? "idle" : finished && status.mood !== "worried" ? "happy" : status.mood}
            crop="head"
            className="size-8!"
          />
          <div className="grid min-w-0 flex-1 text-left leading-tight" aria-live="polite">
            {status ? (
              <>
                <span className="truncate font-medium" title={title}>{title}</span>
                <span className="truncate text-xs text-muted-foreground">{status.detail}</span>
              </>
            ) : (
              <Skeleton className="h-3.5 w-28" />
            )}
          </div>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
