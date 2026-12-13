"use client"

import { usePathname } from "next/navigation";
import type { NamespaceSummary } from "@/lib/session";
import type { ComponentProps } from "react";
import { Cube, Gear, House, Key, ListChecks, Robot, UsersThree } from "@phosphor-icons/react";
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

export function AppSidebar({ role, user, namespace, namespaceRole, namespaceLabel, namespaces, ...props }: ComponentProps<typeof Sidebar> & { role?: string; user: string; namespace: string; namespaceRole?: string; namespaceLabel: string; namespaces: NamespaceSummary[] }) {
  const pathname = usePathname();
  const platformItems = [
    { title: "Overview", url: "/", icon: <House weight="regular" aria-hidden="true"/> },
    { title: "Sandboxes", url: "/sandboxes", icon: <Cube weight="regular" aria-hidden="true"/> },
    { title: "Tasks", url: "/tasks", icon: <ListChecks weight="regular" aria-hidden="true"/> },
    { title: "Credentials", url: "/credentials", icon: <Key weight="regular" aria-hidden="true"/> },
    { title: "Agents", url: "/agents", icon: <Robot weight="regular" aria-hidden="true"/> },
  ].map((item) => ({ ...item, isActive: pathname === item.url || (item.url !== "/" && pathname.startsWith(`${item.url}/`)) }));
  const namespaceItems = [
    { title: "Settings", url: "/settings/namespace", icon: <Gear weight="regular" aria-hidden="true"/>, isActive: pathname === "/settings/namespace" },
  ];
  const adminItems = role === "admin" ? [
    { title: "Users", url: "/admin/users", icon: <UsersThree weight="regular" aria-hidden="true"/>, isActive: pathname === "/admin/users" },
  ] : [];

  return (
    <Sidebar variant="inset" collapsible="icon" {...props}>
      <SidebarHeader>
        <NamespaceSwitcher activeNamespace={namespace} label={namespaceLabel} activeRole={namespaceRole} items={namespaces}/>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={platformItems}/>
        <NavSecondary label="Namespace" items={namespaceItems}/>
        {adminItems.length > 0 && <NavSecondary label="Administration" items={adminItems} className="mt-auto"/>}
      </SidebarContent>
      <SidebarFooter>
        <ConsoleUserMenu user={user} namespace={namespaceLabel}/>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
