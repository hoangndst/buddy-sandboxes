"use client";

import { useEffect, useState } from "react";
import Image from "next/image";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { CaretUpDown, Check, Gear } from "@phosphor-icons/react";
import { Skeleton } from "@/components/ui/skeleton";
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

type Namespace = { name: string; displayName?: string; role: string; isDefault: boolean };

export function NamespaceSwitcher({
  activeNamespace,
  label,
  activeRole,
  onNamespaceLabelChange,
}: {
  activeNamespace: string;
  label: string | null;
  activeRole?: string;
  onNamespaceLabelChange: (label: string) => void;
}) {
  const router = useRouter();
  const { isMobile } = useSidebar();
  const [items, setItems] = useState<Namespace[]>([]);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/namespaces", { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        return response.json() as Promise<{ items?: Namespace[] }>;
      })
      .then((data) => {
        if (!current) return;
        const namespaces = data.items ?? [];
        setItems(namespaces);
        const selected = namespaces.find((item) => item.name === activeNamespace);
        onNamespaceLabelChange(selected ? selected.displayName?.trim() || selected.name : "Namespace");
      })
      .catch((cause: unknown) => {
        if (!current) return;
        onNamespaceLabelChange("Namespace");
        toast.add({
          title: "Could not load namespaces",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      });
    return () => {
      current = false;
    };
  }, [activeNamespace, activeRole, onNamespaceLabelChange]);

  useEffect(() => {
    const onNamespaceLabel = (event: Event) => {
      const detail = (event as CustomEvent<{ namespace?: string; label?: string }>).detail;
      if (detail?.namespace !== activeNamespace || !detail.label) return;
      setItems((current) =>
        current.map((item) =>
          item.name === activeNamespace ? { ...item, displayName: detail.label } : item,
        ),
      );
      onNamespaceLabelChange(detail.label);
    };
    window.addEventListener("buddy:namespace-label", onNamespaceLabel);
    return () => window.removeEventListener("buddy:namespace-label", onNamespaceLabel);
  }, [activeNamespace, onNamespaceLabelChange]);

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
      const selected = items.find((item) => item.name === namespace);
      toast.add({
        title: `Switched to ${selected?.displayName || selected?.name || namespace}`,
        type: "success",
      });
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
            disabled={busy}
            render={
              <SidebarMenuButton
                size="lg"
                tooltip={label ?? "Namespace"}
                aria-label={label ? `Namespace: ${label}${role ? `, ${role}` : ""}` : "Loading namespace"}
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
              {label === null ? (
                <Skeleton className="h-4 w-24" />
              ) : (
                <span className="truncate font-medium">{label}</span>
              )}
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
            <DropdownMenuItem render={<Link href="/settings/namespace" />}>
              <Gear aria-hidden="true" />
              Namespace settings
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
