"use client";

import { useEffect, useRef, useState } from "react";
import Image from "next/image";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { NamespaceSummary } from "@/lib/session";
import { CaretUpDown, Check, Gear } from "@phosphor-icons/react";
import { toast } from "@/components/ui/toast";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import { invalidatePendingGetsForNamespaceChange } from "@/lib/gateway-client";

export function NamespaceSwitcher({
  pending,
  activeNamespace,
  label,
  activeRole,
  items,
}: {
  pending?: boolean;
  activeNamespace: string;
  label: string;
  activeRole?: string;
  items: NamespaceSummary[];
}) {
  const router = useRouter();
  const { isMobile, setOpenMobile } = useSidebar();
  const [busy, setBusy] = useState(false);
  const recoveredNamespaceRef = useRef("");

  useEffect(() => {
    if (pending || !items.length || !activeNamespace) return;
    if (items.some((item) => item.name === activeNamespace)) {
      recoveredNamespaceRef.current = "";
      return;
    }
    if (recoveredNamespaceRef.current === activeNamespace) return;
    recoveredNamespaceRef.current = activeNamespace;
    const fallback = items.find((item) => item.isDefault)?.name ?? items[0]?.name;
    if (!fallback) return;
    let active = true;
    void fetch("/api/auth/namespace", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ namespace: fallback }),
    })
      .then((response) => {
        if (!active || !response.ok) return;
        invalidatePendingGetsForNamespaceChange();
        router.refresh();
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [activeNamespace, items, pending, router]);

  async function switchNamespace(namespace: string) {
    if (!namespace || namespace === activeNamespace) return;
    setBusy(true);
    try {
      const response = await fetch("/api/auth/namespace", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ namespace }),
      });
      if (!response.ok)
        throw new Error((await response.text()) || `Could not switch namespace (${response.status})`);
      invalidatePendingGetsForNamespaceChange();
      const selected = items.find((item) => item.name === namespace);
      toast.add({
        title: `Switched to ${selected?.displayName || selected?.name || namespace}`,
        type: "success",
      });
      setOpenMobile(false);
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not switch namespace",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
      setBusy(false);
    }
  }

  const current = items.find((item) => item.name === activeNamespace);
  const role = current?.role || activeRole;

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            disabled={busy || pending}
            render={
              <SidebarMenuButton
                size="lg"
                tooltip={label}
                aria-label={`Namespace: ${label}${role ? `, ${role}` : ""}`}
                className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
          >
            <span className="flex size-8 shrink-0 items-center justify-center">
              <Image
                src="/buddy.svg"
                width={28}
                height={28}
                alt=""
                aria-hidden="true"
                className="object-contain"
              />
            </span>
            <div className="grid min-w-0 flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{label}</span>
              {role && <span className="truncate text-xs capitalize text-muted-foreground">{role}</span>}
            </div>
            <CaretUpDown className="ml-auto shrink-0 text-muted-foreground" aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="start"
            side={isMobile ? "bottom" : "right"}
            sideOffset={4}
            className="w-64 max-w-[calc(100vw-2rem)]"
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel>Namespaces</DropdownMenuLabel>
              {items.map((item) => {
                const selected = item.name === activeNamespace;
                return (
                  <DropdownMenuItem
                    key={item.name}
                    onClick={() => void switchNamespace(item.name)}
                    disabled={busy}
                    className="gap-2 py-2"
                  >
                    <div className="grid min-w-0 flex-1 leading-tight">
                      <span className="wrap-anywhere">{item.displayName?.trim() || item.name}</span>
                      <span className="truncate text-xs capitalize text-muted-foreground">
                        {item.role}
                        {item.isDefault ? " · default" : ""}
                      </span>
                    </div>
                    {selected && <Check className="size-4" aria-label="Current namespace" />}
                  </DropdownMenuItem>
                );
              })}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/settings/namespace" />}>
              <Gear aria-hidden="true" />
              Namespace settings
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
