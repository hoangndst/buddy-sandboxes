"use client";

import Link from "next/link";
import { CaretUpDown, Desktop, Gear, Key, Moon, Palette, Shapes, SignOut, Sun, UserCircle } from "@phosphor-icons/react";
import { readGatewayError } from "@/lib/gateway-error";
import { toast } from "@/components/ui/toast";
import { Skeleton } from "@/components/ui/skeleton";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { useTheme } from "@teispace/next-themes";
import type { ComponentType } from "react";
import { setAppearance, useAppearance } from "@/hooks/use-appearance";
import { allPreferences, preferences, type PreferenceName } from "@/lib/appearance";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";

const appearanceMenus: Record<PreferenceName, { Icon: ComponentType<{ "aria-hidden": boolean }>; swatch: string }> = {
  theme: { Icon: Palette, swatch: "rounded-(--radius-pill) bg-primary-text" },
  style: { Icon: Shapes, swatch: "rounded-(--preview-radius) border-[1.5px] border-current" },
};

function AppearanceMenu({ name }: { name: PreferenceName }) {
  const preference = preferences[name];
  const active = useAppearance(preference);
  const { Icon, swatch } = appearanceMenus[name];
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger className="[&>svg:last-child]:ml-0">
        <Icon aria-hidden />
        {preference.label}
        <span className="ml-auto text-muted-foreground">{active.label}</span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="min-w-36">
        <DropdownMenuRadioGroup value={active.id} onValueChange={(value) => setAppearance(preference, value)}>
          {preference.options.map((option) => (
            <DropdownMenuRadioItem key={option.id} value={option.id} closeOnClick={false}>
              <span {...preference.scope(option.id)} aria-hidden="true" className={`size-3.5 shrink-0 ${swatch}`} />
              {option.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  );
}

export function ConsoleUserMenu({ user, namespace }: { user: string; namespace: string | null }) {
  const { isMobile, setOpenMobile } = useSidebar();
  const { theme, setTheme } = useTheme();
  const colorTheme = useAppearance(preferences.theme);
  async function logout() {
    try {
      const response = await fetch("/api/auth/logout", { method: "POST" });
      if (!response.ok) throw new Error(await readGatewayError(response));
      // A full load drops the signed-in pages that Next keeps in memory.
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
            <DropdownMenuRadioGroup value={theme} onValueChange={(value) => setTheme(value)}>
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
            {isMobile ? (
              // A submenu would cover this menu on a phone.
              <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/account/settings#appearance" />}>
                <Palette aria-hidden="true" />
                Theme and style
                <span className="ml-auto text-muted-foreground">{colorTheme.label}</span>
              </DropdownMenuItem>
            ) : (
              allPreferences.map((preference) => <AppearanceMenu key={preference.name} name={preference.name} />)
            )}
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
