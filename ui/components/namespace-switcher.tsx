"use client";

import { useEffect, useRef, useState } from "react";
import { Buddy } from "@/components/buddy";
import type { BuddyMood } from "@/lib/buddy-mood";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { NamespaceSummary } from "@/lib/session";
import { CaretUpDown, Check, Gear, Plus } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { gatewayClientFetch } from "@/lib/gateway-client";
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
  mood = "idle",
  status,
  activeNamespace,
  label,
  activeRole,
  items,
  ownedCount,
  maxOwned,
}: {
  pending?: boolean;
  mood?: BuddyMood;
  status?: string;
  activeNamespace: string;
  label: string;
  activeRole?: string;
  items: NamespaceSummary[];
  ownedCount?: number;
  maxOwned?: number;
}) {
  const router = useRouter();
  const { isMobile, setOpenMobile } = useSidebar();
  const [busy, setBusy] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [displayName, setDisplayName] = useState("");
  const [creating, setCreating] = useState(false);
  const recoveredNamespaceRef = useRef("");
  const pendingCreateRef = useRef<{ displayName: string; idempotencyKey: string; operationId?: string } | null>(null);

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
        throw new Error(await readGatewayError(response));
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

const POLL_INTERVAL_MS = 1500;
const MAX_POLL_ATTEMPTS = 40;
const STORAGE_PREFIX = "buddy-ns-create:";

type PendingCreate = { displayName: string; idempotencyKey: string; operationId?: string };

function readPendingCreate(name: string): PendingCreate | null {
  try {
    const raw = window.sessionStorage.getItem(`${STORAGE_PREFIX}${name}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<PendingCreate>;
    if (parsed.displayName === name && typeof parsed.idempotencyKey === "string") {
      return { displayName: parsed.displayName, idempotencyKey: parsed.idempotencyKey, operationId: parsed.operationId };
    }
  } catch {
    // Ignore storage unavailability.
  }
  return null;
}

function writePendingCreate(value: PendingCreate) {
  try {
    window.sessionStorage.setItem(`${STORAGE_PREFIX}${value.displayName}`, JSON.stringify(value));
  } catch {
    // Ignore storage unavailability.
  }
}

function clearPendingCreate(name: string) {
  try {
    window.sessionStorage.removeItem(`${STORAGE_PREFIX}${name}`);
  } catch {
    // Ignore storage unavailability.
  }
}

  const current = items.find((item) => item.name === activeNamespace);
  const role = current?.role || activeRole;
  const atQuota = typeof ownedCount === "number" && typeof maxOwned === "number" && maxOwned >= 0 && ownedCount >= maxOwned;

  async function createNamespace(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = displayName.trim();
    if (!trimmed) return;
    setCreating(true);
    try {
      if (!pendingCreateRef.current || pendingCreateRef.current.displayName !== trimmed) {
        pendingCreateRef.current = readPendingCreate(trimmed) ?? { displayName: trimmed, idempotencyKey: crypto.randomUUID() };
        writePendingCreate(pendingCreateRef.current);
      }
      const submission = pendingCreateRef.current;
      let op: { operationId: string; namespace: string; status: string; failureCode?: string };
      if (submission.operationId) {
        const resumeRes = await gatewayClientFetch(`/api/gateway/namespaces/provisioning/${encodeURIComponent(submission.operationId)}`, { cache: "no-store" });
        if (!resumeRes.ok) {
          if (resumeRes.status >= 400 && resumeRes.status < 500) {
            pendingCreateRef.current = null;
            clearPendingCreate(trimmed);
          }
          throw new Error(await readGatewayError(resumeRes));
        }
        op = await resumeRes.json() as typeof op;
      } else {
        const response = await gatewayClientFetch("/api/gateway/namespaces", {
          method: "POST",
          headers: { "content-type": "application/json", "idempotency-key": submission.idempotencyKey },
          body: JSON.stringify({ displayName: trimmed }),
        });
        if (!response.ok) {
          if (response.status >= 400 && response.status < 500) {
            pendingCreateRef.current = null;
            clearPendingCreate(trimmed);
          }
          throw new Error(await readGatewayError(response));
        }
        op = await response.json() as typeof op;
        submission.operationId = op.operationId;
        writePendingCreate(submission);
      }
      for (let i = 0; i < MAX_POLL_ATTEMPTS && op.status !== "ready"; i++) {
        if (op.status === "conflict" || op.status === "repair_required" || op.status === "cancelled") {
          pendingCreateRef.current = null;
          clearPendingCreate(trimmed);
          throw new Error(op.failureCode || `Namespace provisioning ${op.status}`);
        }
        await new Promise((resolve) => setTimeout(resolve, POLL_INTERVAL_MS));
        const pollRes = await gatewayClientFetch(`/api/gateway/namespaces/provisioning/${encodeURIComponent(op.operationId)}`, { cache: "no-store" });
        if (!pollRes.ok) throw new Error(await readGatewayError(pollRes));
        op = await pollRes.json() as typeof op;
      }
      if (op.status !== "ready") throw new Error("Namespace provisioning timed out; submit again to resume checking.");
      pendingCreateRef.current = null;
      clearPendingCreate(trimmed);
      const switchRes = await fetch("/api/auth/namespace", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ namespace: op.namespace }),
      });
      invalidatePendingGetsForNamespaceChange();
      setDisplayName("");
      setCreateOpen(false);
      setOpenMobile(false);
      if (!switchRes.ok) {
        const reason = await readGatewayError(switchRes).catch(() => `Could not switch namespace (${switchRes.status})`);
        toast.add({
          title: `Created ${trimmed}, but could not switch to it`,
          description: `${reason}. Select it from the namespace switcher.`,
          type: "error",
        });
        router.refresh();
        return;
      }
      toast.add({ title: `Created ${trimmed}`, type: "success" });
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not create namespace",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setCreating(false);
    }
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            disabled={busy || pending}
            render={
              <SidebarMenuButton
                size="lg"
                data-buddy-host
                tooltip={status ? `${label} (${status})` : label}
                aria-label={undefined}
                className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
          >
            <span className="flex size-8 shrink-0 items-center justify-center" title={status}>
              <Buddy mood={busy ? "waiting" : mood} crop="head" className="size-8!" />
            </span>
            <div className="grid min-w-0 flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{label}</span>
              {role && <span className="truncate text-xs capitalize text-muted-foreground">{role}</span>}
              <span className="sr-only">Switch namespace{status ? `. ${status}` : ""}</span>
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
                        {item.isDefault ? " (default)" : ""}
                      </span>
                    </div>
                    {selected && <Check className="size-4" aria-label="Current namespace" />}
                  </DropdownMenuItem>
                );
              })}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => setCreateOpen(true)} disabled={atQuota}>
              <Plus aria-hidden="true" />
              Create namespace
              {typeof ownedCount === "number" && typeof maxOwned === "number" && (
                <span className="ml-auto font-mono text-xs text-muted-foreground">{ownedCount}/{maxOwned}</span>
              )}
            </DropdownMenuItem>
            <DropdownMenuItem render={<Link onNavigate={() => setOpenMobile(false)} href="/namespace/settings" />}>
              <Gear aria-hidden="true" />
              Namespace settings
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
      <Dialog open={createOpen} onOpenChange={(open) => { if (!creating) { setCreateOpen(open); if (!open) pendingCreateRef.current = null; } }}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Create namespace</DialogTitle>
            <DialogDescription>Provision an isolated workspace namespace owned by your account.</DialogDescription>
          </DialogHeader>
          <form onSubmit={createNamespace}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="new-namespace-name">Display name</FieldLabel>
                <Input
                  id="new-namespace-name"
                  value={displayName}
                  onChange={(event) => setDisplayName(event.target.value)}
                  placeholder="Team Alpha"
                  maxLength={64}
                  required
                  disabled={creating}
                />
                {typeof ownedCount === "number" && typeof maxOwned === "number" && (
                  <FieldDescription>Owned namespaces: {ownedCount} of {maxOwned}</FieldDescription>
                )}
              </Field>
            </FieldGroup>
            <DialogFooter className="mt-6">
              <Button type="button" variant="outline" disabled={creating} onClick={() => { if (displayName.trim()) clearPendingCreate(displayName.trim()); pendingCreateRef.current = null; setCreateOpen(false); }}>Cancel</Button>
              <Button type="submit" disabled={creating || !displayName.trim() || atQuota}>{creating ? "Provisioning…" : "Create namespace"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </SidebarMenu>
  );
}
