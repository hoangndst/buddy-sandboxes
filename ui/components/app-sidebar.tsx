"use client"

import { Skeleton } from "@/components/ui/skeleton";
import { usePathname } from "next/navigation";
import type { NamespaceSummary } from "@/lib/session";
import type { ComponentProps } from "react";
import { Cube, Gear, House, Key, ListChecks, Robot, Scroll, Stack, Cpu } from "@phosphor-icons/react";
import { ConsoleUserMenu } from "@/app/console-nav";
import { NamespaceSwitcher } from "@/components/namespace-switcher";
import { NavMain } from "@/components/nav-main";
import { NavSecondary } from "@/components/nav-secondary";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarRail,
} from "@/components/ui/sidebar";

type SidebarIdentity = {
  role?: string;
  user: string;
  namespace: string;
  namespaceRole?: string;
  namespaceLabel: string;
  namespaces: NamespaceSummary[];
  ownedNamespaces?: number;
  effectiveMaxOwnedNamespaces?: number;
};

function IdentitySkeleton() {
  return (
    <div className="flex h-12 items-center gap-2 p-2">
      <Skeleton className="size-8 shrink-0" />
      <div className="grid flex-1 gap-1 group-data-[collapsible=icon]:hidden">
        <Skeleton className="h-4 w-24" />
        <Skeleton className="h-3 w-16" />
      </div>
    </div>
  );
}

export function AppSidebar({ identity, pending, ...props }: ComponentProps<typeof Sidebar> & { identity?: SidebarIdentity; pending?: boolean }) {
  const pathname = usePathname();
  const workspaceItems = [
    { title: "Overview", url: "/", icon: <House weight="regular" aria-hidden="true"/> },
    { title: "Sandboxes", url: "/sandboxes", icon: <Cube weight="regular" aria-hidden="true"/> },
    { title: "Tasks", url: "/tasks", icon: <ListChecks weight="regular" aria-hidden="true"/> },
    { title: "Credentials", url: "/credentials", icon: <Key weight="regular" aria-hidden="true"/> },
    { title: "Agents", url: "/agents", icon: <Robot weight="regular" aria-hidden="true"/> },
  ].map((item) => ({ ...item, isActive: pathname === item.url || (item.url !== "/" && pathname.startsWith(`${item.url}/`)) }));
  const canViewAudit = identity?.namespaceRole === "owner" || identity?.namespaceRole === "admin";
  const namespaceItems = [
    ...(canViewAudit ? [{ title: "Audit log", url: "/namespace/audit-log", icon: <Scroll weight="regular" aria-hidden="true"/>, isActive: pathname === "/namespace/audit-log" }] : []),
    { title: "Settings", url: "/namespace/settings", icon: <Gear weight="regular" aria-hidden="true"/>, isActive: pathname === "/namespace/settings" },
  ];
  const adminItems = identity?.role === "admin" ? [
    { title: "Platform resources", url: "/admin/resources", icon: <Stack aria-hidden="true"/>, isActive: pathname === "/admin/resources" },
    { title: "Runtimes", url: "/admin/runtimes", icon: <Cpu aria-hidden="true"/>, isActive: pathname === "/admin/runtimes" },
    { title: "Audit log", url: "/admin/audit-log", icon: <Scroll weight="regular" aria-hidden="true"/>, isActive: pathname === "/admin/audit-log" },
    { title: "Settings", url: "/admin/settings", icon: <Gear weight="regular" aria-hidden="true"/>, isActive: pathname === "/admin/settings" },
  ] : [];

  return (
    <Sidebar variant="inset" collapsible="icon" {...props}>
      <SidebarHeader>
        {identity ? (
          <NamespaceSwitcher key={identity.namespace} pending={pending} activeNamespace={identity.namespace} label={identity.namespaceLabel}
            activeRole={identity.namespaceRole} items={identity.namespaces}
            ownedCount={identity.ownedNamespaces} maxOwned={identity.effectiveMaxOwnedNamespaces} />
        ) : <IdentitySkeleton />}
      </SidebarHeader>
      <SidebarContent>
        <NavMain label="Workspace" items={workspaceItems}/>
        <NavSecondary label="Namespace" items={namespaceItems}/>
        {adminItems.length > 0 && <NavSecondary label="Administration" items={adminItems} className="mt-auto"/>}
      </SidebarContent>
      <SidebarFooter>
        {identity ? <ConsoleUserMenu user={identity.user} namespace={identity.namespaceLabel}/> : <IdentitySkeleton />}
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
