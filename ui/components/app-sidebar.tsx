"use client"

import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import type { ComponentProps } from "react";
import { Cube, House, Key, ListChecks, Robot, UsersThree } from "@phosphor-icons/react";
import { ConsoleUserMenu } from "@/app/console-nav";
import { NavMain } from "@/components/nav-main";
import { NavSecondary } from "@/components/nav-secondary";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar";

export function AppSidebar({ role, user, namespace, ...props }: ComponentProps<typeof Sidebar> & { role?: string; user: string; namespace: string }) {
  const pathname = usePathname();
  const platformItems = [
    { title: "Overview", url: "/", icon: <House weight="regular" aria-hidden="true"/> },
    { title: "Sandboxes", url: "/sandboxes", icon: <Cube weight="regular" aria-hidden="true"/> },
    { title: "Tasks", url: "/tasks", icon: <ListChecks weight="regular" aria-hidden="true"/> },
    { title: "Credentials", url: "/credentials", icon: <Key weight="regular" aria-hidden="true"/> },
    { title: "Agents", url: "/agents", icon: <Robot weight="regular" aria-hidden="true"/> },
  ].map((item) => ({ ...item, isActive: pathname === item.url || (item.url !== "/" && pathname.startsWith(`${item.url}/`)) }));
  const adminItems = role === "admin" ? [
    { title: "Users", url: "/admin/users", icon: <UsersThree weight="regular" aria-hidden="true"/>, isActive: pathname === "/admin/users" },
  ] : [];

  return (
    <Sidebar variant="inset" {...props}>
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link href="/" aria-label="Buddy Sandboxes home" />}>
              <Image src="/buddy.svg" width={32} height={32} alt="" aria-hidden="true" className="shrink-0 object-contain" />
              <div className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">Buddy Sandboxes</span>
              </div>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={platformItems}/>
        {adminItems.length > 0 && <NavSecondary label="Administration" items={adminItems} className="mt-auto"/>}
      </SidebarContent>
      <SidebarFooter>
        <ConsoleUserMenu user={user} namespace={namespace}/>
      </SidebarFooter>
    </Sidebar>
  );
}
