"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { CaretUpDown, Cube, Desktop, House, Key, ListChecks, Moon, SignOut, SlidersHorizontal, Sun, UsersThree } from "@phosphor-icons/react";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { useTheme } from "@teispace/next-themes";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";

type NavItem = { href: string; label: string; icon: typeof House };

const platformLinks: NavItem[] = [
  { href: "/", label: "Overview", icon: House },
  { href: "/sandboxes", label: "Sandboxes", icon: Cube },
  { href: "/tasks", label: "Tasks", icon: ListChecks },
  { href: "/credentials", label: "Credentials", icon: Key },
  { href: "/profiles", label: "Agent profiles", icon: SlidersHorizontal },
];

const adminLinks: NavItem[] = [
  { href: "/admin/users", label: "Users", icon: UsersThree },
];

function NavGroup({ label, items, pathname }: { label: string; items: NavItem[]; pathname: string }) {
  return <SidebarGroup><SidebarGroupLabel>{label}</SidebarGroupLabel><SidebarGroupContent><SidebarMenu>{items.map(({ href, label: itemLabel, icon: Icon }) => {
    const active = pathname === href || (href !== "/" && pathname.startsWith(`${href}/`));
    return <SidebarMenuItem key={href}><SidebarMenuButton render={<Link href={href} aria-current={active ? "page" : undefined} />} isActive={active}><Icon size={16} weight="regular" aria-hidden="true"/><span>{itemLabel}</span></SidebarMenuButton></SidebarMenuItem>;
  })}</SidebarMenu></SidebarGroupContent></SidebarGroup>;
}

export function ConsoleNav({ role }: { role?: string }) {
  const pathname = usePathname();
  return <>
    <NavGroup label="Platform" items={platformLinks} pathname={pathname} />
    {role === "admin" && <NavGroup label="Administration" items={adminLinks} pathname={pathname} />}
  </>;
}

export function ConsoleUserMenu({ user, namespace }: { user: string; namespace: string }) {
  const router = useRouter();
  const { isMobile } = useSidebar();
  const { theme, setTheme } = useTheme();
  async function logout() {
    await fetch("/api/auth/logout", { method: "POST" });
    router.replace("/login");
    router.refresh();
  }
  return <SidebarMenu><SidebarMenuItem><DropdownMenu>
    <DropdownMenuTrigger render={<SidebarMenuButton size="lg" />}>
      <Avatar><AvatarFallback>{user.slice(0, 1).toUpperCase()}</AvatarFallback></Avatar>
      <span className="grid min-w-0 flex-1 text-left text-sm leading-tight"><span className="truncate font-medium">{user}</span><span className="truncate text-xs text-muted-foreground">{namespace}</span></span>
      <CaretUpDown className="ml-auto size-4" aria-hidden="true" />
    </DropdownMenuTrigger>
    <DropdownMenuContent side={isMobile ? "bottom" : "right"} align="end" className="min-w-56">
      <DropdownMenuGroup><DropdownMenuLabel className="p-0 font-normal"><div className="flex items-center gap-2 px-2 py-1.5 text-left text-sm"><Avatar><AvatarFallback>{user.slice(0, 1).toUpperCase()}</AvatarFallback></Avatar><span className="grid min-w-0"><span className="truncate font-medium">{user}</span><span className="truncate text-xs text-muted-foreground">{namespace}</span></span></div></DropdownMenuLabel></DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuRadioGroup value={theme} onValueChange={(value) => setTheme(value)}>
        <DropdownMenuLabel>Appearance</DropdownMenuLabel>
        <DropdownMenuRadioItem value="light"><Sun weight="regular" aria-hidden="true"/>Light</DropdownMenuRadioItem>
        <DropdownMenuRadioItem value="dark"><Moon weight="regular" aria-hidden="true"/>Dark</DropdownMenuRadioItem>
        <DropdownMenuRadioItem value="system"><Desktop weight="regular" aria-hidden="true"/>System</DropdownMenuRadioItem>
      </DropdownMenuRadioGroup>
      <DropdownMenuSeparator />
      <DropdownMenuItem render={<Link href="/tokens"/>}><Key aria-hidden="true" />Tokens & sessions</DropdownMenuItem>
      <DropdownMenuItem onClick={logout}><SignOut aria-hidden="true" />Sign out</DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu></SidebarMenuItem></SidebarMenu>;
}
