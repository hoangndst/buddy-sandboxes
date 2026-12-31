"use client"

import Link from "next/link";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { usePathname } from "next/navigation";
import { useLiveOverview } from "@/hooks/use-live-overview";
import { workspaceStatus } from "@/lib/buddy-mood";
import type { NamespaceSummary } from "@/lib/session";
import type { ComponentProps } from "react";
import { CaretRight, Chats, Clock, Cube, Gear, House, Key, ListChecks, Plugs, Robot, Scroll, ShieldCheck } from "@phosphor-icons/react";
import { ConsoleUserMenu } from "@/app/console-nav";
import { NamespaceSwitcher } from "@/components/namespace-switcher";
import { NavMain } from "@/components/nav-main";
import { NavSecondary } from "@/components/nav-secondary";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarGroup,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  SidebarRail,
  useSidebar,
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

const workspaceLinks = [
  { title: "Overview", url: "/", icon: <House weight="regular" aria-hidden="true"/> },
  { title: "Sandboxes", url: "/sandboxes", icon: <Cube weight="regular" aria-hidden="true"/> },
  { title: "Agents", url: "/agents", icon: <Robot weight="regular" aria-hidden="true"/> },
  { title: "Threads", url: "/threads", icon: <Chats aria-hidden="true"/> },
  { title: "Skills", url: "/skills", icon: <Scroll aria-hidden="true"/> },
  { title: "Tasks", url: "/tasks", icon: <ListChecks weight="regular" aria-hidden="true"/> },
  { title: "Schedules", url: "/schedules", icon: <Clock weight="regular" aria-hidden="true"/> },
  { title: "Credentials", url: "/credentials", icon: <Key weight="regular" aria-hidden="true"/> },
  { title: "Connectors", url: "/connectors", icon: <Plugs weight="regular" aria-hidden="true"/> },
];

const adminItems = [
  { title: "Platform resources", url: "/admin/resources" },
  { title: "Runtimes", url: "/admin/runtimes" },
  { title: "Audit log", url: "/admin/audit-log" },
  { title: "Settings", url: "/admin/settings" },
];

function namespaceLinks(identity?: SidebarIdentity) {
  const canViewAudit = identity?.namespaceRole === "owner" || identity?.namespaceRole === "admin";
  return [
    { title: "Settings", url: "/namespace/settings", icon: <Gear weight="regular" aria-hidden="true"/> },
    ...(canViewAudit ? [{ title: "Audit log", url: "/namespace/audit-log", icon: <Scroll weight="regular" aria-hidden="true"/> }] : []),
  ];
}

// Prerender fallback for routes whose pathname is only known at request time.
export function AppSidebarFallback({ identity, pending, ...props }: ComponentProps<typeof Sidebar> & { identity?: SidebarIdentity; pending?: boolean }) {
  return (
    <Sidebar variant="inset" collapsible="icon" {...props}>
      <SidebarHeader>
        {identity ? (
          <NamespaceSwitcher key={identity.namespace} pending={pending} mood="idle" activeNamespace={identity.namespace} label={identity.namespaceLabel}
            activeRole={identity.namespaceRole} items={identity.namespaces}
            ownedCount={identity.ownedNamespaces} maxOwned={identity.effectiveMaxOwnedNamespaces} />
        ) : <IdentitySkeleton />}
      </SidebarHeader>
      <SidebarContent>
        <NavMain label="Workspace" items={workspaceLinks}/>
        <NavSecondary label="Namespace" items={namespaceLinks(identity)}/>
      </SidebarContent>
      <SidebarFooter>
        {identity ? <ConsoleUserMenu user={identity.user} namespace={identity.namespaceLabel}/> : <IdentitySkeleton />}
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}

export function AppSidebar({ identity, pending, ...props }: ComponentProps<typeof Sidebar> & { identity?: SidebarIdentity; pending?: boolean }) {
  const pathname = usePathname();
  const { state, isMobile, setOpenMobile } = useSidebar();
  const inAdmin = pathname.startsWith("/admin/");
  // The overview page brings its own data, so wait for it there.
  const live = useLiveOverview(pending ? undefined : identity?.namespace, pathname === "/");
  const status = live.data === undefined ? undefined : workspaceStatus(live.data);
  const workspaceItems = workspaceLinks.map((item) => ({ ...item, isActive: pathname === item.url || (item.url !== "/" && pathname.startsWith(`${item.url}/`)) }));
  const namespaceItems = namespaceLinks(identity).map((item) => ({ ...item, isActive: pathname === item.url }));

  return (
    <Sidebar variant="inset" collapsible="icon" {...props}>
      <SidebarHeader>
        {identity ? (
          <NamespaceSwitcher key={identity.namespace} pending={pending} mood={status?.mood ?? "idle"} status={status?.title} activeNamespace={identity.namespace} label={identity.namespaceLabel}
            activeRole={identity.namespaceRole} items={identity.namespaces}
            ownedCount={identity.ownedNamespaces} maxOwned={identity.effectiveMaxOwnedNamespaces} />
        ) : <IdentitySkeleton />}
      </SidebarHeader>
      <SidebarContent>
        <NavMain label="Workspace" items={workspaceItems}/>
        <NavSecondary label="Namespace" items={namespaceItems}/>
        {identity?.role === "admin" && (
          <SidebarGroup className="mt-auto">
            <SidebarMenu>
              <SidebarMenuItem>
                {!isMobile && state === "collapsed" ? (
                  <DropdownMenu>
                    <DropdownMenuTrigger render={<SidebarMenuButton aria-label="Administration" isActive={inAdmin} />}>
                      <ShieldCheck aria-hidden="true" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent side="right" align="end">
                      <DropdownMenuGroup>
                        <DropdownMenuLabel>Administration</DropdownMenuLabel>
                        {adminItems.map(({ title, url }) => (
                          <DropdownMenuItem key={url} render={<Link prefetch={false} href={url} aria-current={pathname === url ? "page" : undefined} />}>
                            {title}
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenuGroup>
                    </DropdownMenuContent>
                  </DropdownMenu>
                ) : (
                  <Collapsible key={inAdmin ? "admin" : "workspace"} defaultOpen={inAdmin}>
                    <CollapsibleTrigger render={<SidebarMenuButton className="group/admin" />}>
                      <ShieldCheck aria-hidden="true" />
                      <span>Administration</span>
                      <CaretRight aria-hidden="true" className="ml-auto transition-transform duration-200 group-aria-expanded/admin:rotate-90" />
                    </CollapsibleTrigger>
                    <CollapsibleContent>
                      <SidebarMenuSub>
                        {adminItems.map(({ title, url }) => (
                          <SidebarMenuSubItem key={url}>
                            <SidebarMenuSubButton
                              isActive={pathname === url}
                              render={<Link prefetch={false} href={url} aria-current={pathname === url ? "page" : undefined} onNavigate={() => setOpenMobile(false)} />}
                            >
                              <span>{title}</span>
                            </SidebarMenuSubButton>
                          </SidebarMenuSubItem>
                        ))}
                      </SidebarMenuSub>
                    </CollapsibleContent>
                  </Collapsible>
                )}
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroup>
        )}
      </SidebarContent>
      <SidebarFooter>
        {identity ? <ConsoleUserMenu user={identity.user} namespace={identity.namespaceLabel}/> : <IdentitySkeleton />}
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
