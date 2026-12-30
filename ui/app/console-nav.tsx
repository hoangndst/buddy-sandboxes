"use client";

import Link from "next/link";
import { CaretUpDown, Desktop, Gear, Key, Moon, SignOut, Sun, UserCircle } from "@phosphor-icons/react";
import { useAppearance, type Mode } from "@/hooks/use-appearance";
import { Skeleton } from "@/components/ui/skeleton";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";

export function ConsoleUserMenu({ user, namespace }: { user: string; namespace: string | null }) {
  const { isMobile, setOpenMobile } = useSidebar();
  const { mode, setMode } = useAppearance();
  async function logout() {
    try {
      const response = await fetch("/api/auth/logout", { method: "POST" });
      if (!response.ok) throw new Error(await readGatewayError(response));
      // Load the page again. Next.js keeps the state of earlier pages, and it belongs to this user.
      window.location.replace("/login");
    } catch (cause) {
      toast.add({ title: "Could not sign out", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    }
  }
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger render={<SidebarMenuButton size="lg" />}>
            <Avatar>
              <AvatarFallback>{user.slice(0, 1).toUpperCase()}</AvatarFallback>
            </Avatar>
            <div className="grid min-w-0 flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{user}</span>
              {namespace === null ? (
                <Skeleton className="h-4 w-20" />
              ) : (
                <span className="truncate text-xs text-muted-foreground">{namespace}</span>
              )}
            </div>
            <CaretUpDown className="ml-auto size-4" aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent side={isMobile ? "bottom" : "right"} align="end" className="min-w-56">
            <DropdownMenuGroup>
              <DropdownMenuLabel className="p-0 font-normal">
                <div className="flex items-center gap-2 px-2 py-1.5 text-left text-sm">
                  <Avatar>
                    <AvatarFallback>{user.slice(0, 1).toUpperCase()}</AvatarFallback>
                  </Avatar>
                  <div className="grid min-w-0">
                    <span className="truncate font-medium">{user}</span>
                    {namespace === null ? (
                      <Skeleton className="h-4 w-20" />
                    ) : (
                      <span className="truncate text-xs text-muted-foreground">{namespace}</span>
                    )}
                  </div>
                </div>
              </DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuRadioGroup value={mode} onValueChange={(value) => setMode(value as Mode, { x: 0, y: window.innerHeight })}>
              <DropdownMenuLabel>Appearance</DropdownMenuLabel>
              <DropdownMenuRadioItem value="light">
                <Sun weight="regular" aria-hidden="true" />
                Light
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="dark">
                <Moon weight="regular" aria-hidden="true" />
                Dark
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="system">
                <Desktop weight="regular" aria-hidden="true" />
                System
              </DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/account/settings" />}>
              <UserCircle aria-hidden="true" />
              Account settings
            </DropdownMenuItem>
            <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/namespace/settings" />}>
              <Gear aria-hidden="true" />
              Namespace settings
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/tokens" />}>
              <Key aria-hidden="true" />
              Tokens & sessions
            </DropdownMenuItem>
            <DropdownMenuItem onClick={logout}>
              <SignOut aria-hidden="true" />
              Sign out
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
