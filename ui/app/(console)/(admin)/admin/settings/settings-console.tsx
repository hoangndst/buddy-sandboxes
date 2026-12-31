"use client";

import { useTabState } from "@/hooks/use-query-state";
import { adminSettingsTabs } from "@/lib/query-state";
import {
  flexRender,
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
  type ColumnDef,
} from "@tanstack/react-table";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { UsersIcon, Copy, DotsThree, EyeIcon, EyeSlashIcon, MagnifyingGlassIcon, UserPlus, ShieldCheck, Key, Cube, Gauge } from "@phosphor-icons/react";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Skeleton } from "@/components/ui/skeleton";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { LoadError } from "@/components/load-error";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import type { TenantPolicy } from "@/lib/tenant-policy";
import { DefaultTenantPolicyCard } from "./default-tenant-policy-card";
import { PlatformInstructionsTab } from "./platform-instructions-tab";
import { TenantQuotasTab } from "./tenant-quotas-tab";

const accountRoles: Record<string, string> = { user: "User", admin: "Admin" };

const userColumnVisibility: Record<string, string> = {
  displayName: "w-full min-w-0 whitespace-normal",
  email: "hidden min-w-0 lg:table-cell lg:w-64",
  namespace: "hidden w-44 xl:table-cell",
  quota: "hidden w-28 xl:table-cell",
  disabled: "w-24",
  role: "hidden w-20 sm:table-cell",
  created: "hidden w-24 min-[1440px]:table-cell",
  actions: "w-12",
};

function userColumnClass(id: string) {
  return userColumnVisibility[id];
}

const actions = {
  account: "Account access",
  quota: "Namespace quota",
  sandboxes: "Sandboxes",
  tokens: "API tokens",
} as const;

const actionIcons = { account: ShieldCheck, quota: Gauge, sandboxes: Cube, tokens: Key };

type User = {
  id: string;
  email: string;
  displayName?: string;
  namespace: string;
  role: string;
  disabled: boolean;
  created: string;
  ownedNamespaces?: number;
  maxOwnedNamespaces?: number | null;
  effectiveMaxOwnedNamespaces?: number;
};
type SystemSettings = {
  defaultMaxOwnedNamespaces: number;
  provisioningEnabled: boolean;
  provisioningTenantLimit: number;
  provisioningConcurrentLimit: number;
  defaultTenantPolicy?: TenantPolicy | null;
};
type UserSandbox = { name: string; phase?: string };

export function AdminSettingsConsole({ viewer }: { viewer?: { id: string; name: string } }) {
  "use no memo"; // TanStack Table v8 reads mutable table state during render.
  const [tab, changeTab] = useTabState(adminSettingsTabs, "platform");

  const [users, setUsers] = useState<User[] | null>();
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [namespace, setNamespace] = useState("default");
  const [busy, setBusy] = useState("");
  const [issued, setIssued] = useState<{ id: string; token: string } | null>(null);
  const [showIssuedToken, setShowIssuedToken] = useState(false);
  const [sandboxUser, setSandboxUser] = useState("");
  const [sandboxes, setSandboxes] = useState<UserSandbox[]>([]);
  const [revokeTokenID, setRevokeTokenID] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [settings, setSettings] = useState<SystemSettings | null>();
  const [defaultQuota, setDefaultQuota] = useState("3");
  const [provEnabled, setProvEnabled] = useState(true);
  const [provTenantLimit, setProvTenantLimit] = useState("0");
  const [provConcurrentLimit, setProvConcurrentLimit] = useState("0");
  const [action, setAction] = useState<keyof typeof actions>("account");
  const [selectedId, setSelectedId] = useState("");
  const selected = users?.find((user) => user.id === selectedId);
  const userPath = `admin/users/${encodeURIComponent(selectedId)}`;
  const [search, setSearch] = useState("");
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 10 });
  const { pageIndex, pageSize } = pagination;
  const [confirmation, setConfirmation] = useState<"access" | "issue" | "revoke" | null>(null);
  const [role, setRole] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [disableProvisioning, setDisableProvisioning] = useState(false);
  const roleChanged = selected && role !== selected.role;
  const statusChanged = selected && enabled === !!selected.disabled;
  const [quotaValue, setQuotaValue] = useState("");

  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/admin/users", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load users (${response.status})`);
    const data = (await response.json()) as { items?: User[] };
    setUsers(data.items ?? []);
  }, []);
  // Users load the first time a tab that lists them opens.
  const needsUsers = (tab === "users" || tab === "quotas") && users === undefined;
  useEffect(() => {
    if (!needsUsers) return;
    let current = true;
    gatewayClientFetch("/api/gateway/admin/users", { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(`Could not load users (${response.status})`);
        return response.json() as Promise<{ items?: User[] }>;
      })
      .then((data) => {
        if (current) setUsers(data.items ?? []);
      })
      .catch((cause: unknown) => {
        if (!current) return;
        setUsers(null);
        toast.add({
          title: "Could not load users",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      });
    return () => {
      current = false;
    };
  }, [needsUsers]);
  const needsSettings = tab !== "instructions" && settings === undefined;
  useEffect(() => {
    if (!needsSettings) return;
    let current = true;
    gatewayClientFetch("/api/gateway/admin/settings", { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) return null;
        return response.json() as Promise<SystemSettings>;
      })
      .then((data) => {
        if (!current) return;
        if (!data) return setSettings(null);
        setSettings(data);
        setDefaultQuota(String(data.defaultMaxOwnedNamespaces));
        setProvEnabled(data.provisioningEnabled);
        setProvTenantLimit(String(data.provisioningTenantLimit));
        setProvConcurrentLimit(String(data.provisioningConcurrentLimit));
      })
      .catch(() => {
        if (current) setSettings(null);
      });
    return () => {
      current = false;
    };
  }, [needsSettings]);

  async function mutate(path: string, method: string, body?: unknown, success = "User updated") {
    setBusy(path);
    try {
      const response = await gatewayClientFetch(`/api/gateway/${path}`, {
        method,
        ...(body === undefined
          ? {}
          : { headers: { "content-type": "application/json" }, body: JSON.stringify(body) }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      const data = response.status === 204 ? null : await response.json().catch(() => null);
      if (data?.token) {
        setIssued({ id: data.id, token: data.token });
        setShowIssuedToken(false);
        setRevokeTokenID("");
      }
      await refresh();
      toast.add({ title: data?.token ? "API token issued" : success, type: "success" });
      return true;
    } catch (cause) {
      toast.add({
        title: "Request failed",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
      return false;
    } finally {
      setBusy("");
    }
  }

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (
      await mutate(
        "admin/users",
        "POST",
        {
          email: email.trim(),
          ...(displayName.trim() ? { displayName: displayName.trim() } : {}),
          namespace,
        },
        "User created",
      )
    ) {
      setEmail("");
      setDisplayName("");
      setCreateOpen(false);
    }
  }

  async function showSandboxes(user: User) {
    setBusy(user.id);
    setSandboxUser(user.id);
    try {
      const response = await gatewayClientFetch(
        `/api/gateway/admin/users/${encodeURIComponent(user.id)}/sandboxes`,
        { cache: "no-store" },
      );
      if (!response.ok)
        throw new Error(await readGatewayError(response));
      const data = (await response.json()) as { items?: UserSandbox[]; sandboxes?: UserSandbox[] };
      setSandboxes(data.items ?? data.sandboxes ?? []);
    } catch (cause) {
      setSandboxUser("");
      toast.add({
        title: "Could not load user sandboxes",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy("");
    }
  }

  async function revokeToken() {
    const id = revokeTokenID.trim();
    if (await mutate(userPath + "/tokens/" + encodeURIComponent(id), "DELETE", undefined, "Token revoked")) {
      if (issued?.id === id) {
        setIssued(null);
        setShowIssuedToken(false);
      }
      setRevokeTokenID("");
    }
  }

  async function copyIssuedToken() {
    if (!issued) return;
    try {
      await navigator.clipboard.writeText(issued.token);
      toast.add({ title: "API token copied", type: "success" });
    } catch {
      toast.add({ title: "Could not copy API token", type: "error" });
    }
  }

  async function saveAccess() {
    if (!selected) return;
    // Disable before granting privileges, and change privileges before enabling.
    const updateStatus = () =>
      mutate(userPath, "PATCH", { disabled: !enabled }, enabled ? "Account enabled" : "Account disabled");
    try {
      if (statusChanged && !enabled && !(await updateStatus())) return;
      if (
        roleChanged &&
        !(await mutate(userPath + "/role", "PATCH", { role }, "Role changed to " + accountRoles[role]))
      )
        return;
      if (statusChanged && enabled && !(await updateStatus())) return;
      setSelectedId("");
    } finally {
      setConfirmation(null);
    }
  }

  async function saveSettings() {
    setDisableProvisioning(false);
    setBusy("admin/settings");
    try {
      const response = await gatewayClientFetch("/api/gateway/admin/settings", {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          defaultMaxOwnedNamespaces: Number(defaultQuota),
          provisioningEnabled: provEnabled,
          provisioningTenantLimit: Number(provTenantLimit),
          provisioningConcurrentLimit: Number(provConcurrentLimit),
        }),
      });
      if (!response.ok)
        throw new Error(await readGatewayError(response));
      const updated = (await response.json()) as SystemSettings;
      setSettings(updated);
      await refresh();
      toast.add({ title: "Platform settings updated", type: "success" });
    } catch (cause) {
      toast.add({
        title: "Could not update settings",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy("");
    }
  }

  function manage(user: User, next: keyof typeof actions) {
    setAction(next);
    setSelectedId(user.id);
    setQuotaValue(user.maxOwnedNamespaces?.toString() ?? "");
    setSandboxUser("");
    setSandboxes([]);
    if (next === "sandboxes") void showSandboxes(user);
    setConfirmation(null);
    setRole(user.role);
    setEnabled(!user.disabled);
    setIssued(null);
    setShowIssuedToken(false);
    setRevokeTokenID("");
  }

  const columns: ColumnDef<User>[] = [
    {
      accessorKey: "displayName",
      header: "Name",
      cell: ({ row }) => {
        const email = row.original.email;
        const at = email.lastIndexOf("@");
        return (
          <span className="block min-w-0">
            <span className="block truncate" title={row.original.displayName || undefined}>
              {row.original.displayName || "-"}
            </span>
            <span className="mt-0.5 block min-w-0 wrap-anywhere text-muted-foreground lg:hidden" title={email}>
              {at > 0 ? <>{email.slice(0, at)}<wbr />@{email.slice(at + 1)}</> : email}
            </span>
            <span className="mt-0.5 block text-muted-foreground sm:hidden">
              {accountRoles[row.original.role] ?? row.original.role}
            </span>
            <span className="mt-0.5 flex flex-wrap items-center gap-1 text-muted-foreground xl:hidden">
              {`${row.original.ownedNamespaces ?? 0}/${row.original.effectiveMaxOwnedNamespaces ?? "-"}`}
              {row.original.maxOwnedNamespaces != null ? <Badge variant="outline">Override</Badge> : null}
            </span>
            <span className="mt-0.5 hidden text-muted-foreground min-[1280px]:max-[1439px]:block">
              {new Date(row.original.created).toLocaleDateString()}
            </span>
          </span>
        );
      },
    },
    {
      accessorKey: "email",
      header: "Email",
      cell: ({ row }) => (
        <span className="block truncate" title={row.original.email}>{row.original.email}</span>
      ),
    },
    {
      accessorKey: "namespace",
      header: "Namespace",
      cell: ({ row }) => (
        <code className="block truncate" title={row.original.namespace || undefined}>
          {row.original.namespace || "-"}
        </code>
      ),
    },
    {
      id: "quota",
      header: "Quota",
      cell: ({ row: { original: user } }) => (
        <span className="inline-flex flex-wrap items-center gap-1">
          {`${user.ownedNamespaces ?? 0}/${user.effectiveMaxOwnedNamespaces ?? "-"}`}
          {user.maxOwnedNamespaces != null ? <Badge variant="outline">Override</Badge> : null}
        </span>
      ),
    },
    {
      accessorKey: "disabled",
      header: "Status",
      cell: ({ row: { original: user } }) => (
        <StatusBadge
          status={user.disabled ? "disabled" : "enabled"}
          label={user.disabled ? "Disabled" : "Enabled"}
        />
      ),
    },
    {
      accessorKey: "role",
      header: "Role",
      cell: ({ row }) => accountRoles[row.original.role] ?? row.original.role,
    },
    {
      accessorKey: "created",
      header: "Created",
      cell: ({ row }) => <span className="whitespace-nowrap">{new Date(row.original.created).toLocaleDateString()}</span>,
    },
    {
      id: "actions",
      header: () => <span className="sr-only">Actions</span>,
      cell: ({ row }) => (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Manage ${row.original.email}`}
                disabled={!!busy}
              />
            }
          >
            <DotsThree weight="bold" aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuGroup>
              {(Object.keys(actions) as (keyof typeof actions)[]).map((key) => {
                const Icon = actionIcons[key];
                return (
                  <DropdownMenuItem key={key} onClick={() => manage(row.original, key)}>
                    <Icon aria-hidden="true" />
                    {actions[key]}
                  </DropdownMenuItem>
                );
              })}
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ];
  const term = search.trim().toLowerCase();
  const table = useReactTable({
    data:
      users?.filter((user) =>
        [user.displayName, user.email, user.id, user.namespace].join(" ").toLowerCase().includes(term),
      ) ?? [],
    columns,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    getRowId: (user) => user.id,
    state: { pagination },
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
  });
  return (
    <Tabs value={tab} onValueChange={changeTab} className="min-w-0 gap-6">
      <TabsList variant="page" aria-label="Administration settings">
        <TabsTrigger value="platform">Platform settings</TabsTrigger>
        <TabsTrigger value="instructions">Instructions</TabsTrigger>
        <TabsTrigger value="users">Users</TabsTrigger>
        <TabsTrigger value="quotas">Tenant quotas</TabsTrigger>
      </TabsList>
      <TabsContent value="platform">
        {settings === undefined ? (
          <Skeleton className="h-48 rounded-lg w-full" aria-label="Loading platform settings" />
        ) : settings === null ? (
          <LoadError title="Could not load platform settings" onRetry={() => window.location.reload()} />
        ) : (
          <div className="flex flex-col gap-6">
          <Card>
            <CardHeader>
              <CardTitle>Platform settings</CardTitle>
            </CardHeader>
            <CardContent>
              <form
                onSubmit={(event) => {
                  event.preventDefault();
                  if (settings.provisioningEnabled && !provEnabled) setDisableProvisioning(true);
                  else void saveSettings();
                }}
                className="flex flex-col gap-4"
              >
                <FieldGroup className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                  <Field>
                    <FieldLabel htmlFor="sys-default-quota">Default namespace quota</FieldLabel>
                    <Input
                      id="sys-default-quota"
                      type="number"
                      min="0"
                      value={defaultQuota}
                      onChange={(event) => setDefaultQuota(event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="sys-tenant-limit">Tenant provisioning limit</FieldLabel>
                    <Input
                      id="sys-tenant-limit"
                      type="number"
                      min="0"
                      value={provTenantLimit}
                      onChange={(event) => setProvTenantLimit(event.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="sys-concurrent-limit">Concurrent provisioning</FieldLabel>
                    <Input
                      id="sys-concurrent-limit"
                      type="number"
                      min="0"
                      value={provConcurrentLimit}
                      onChange={(event) => setProvConcurrentLimit(event.target.value)}
                    />
                  </Field>
                  <Field orientation="horizontal" className="items-center justify-between self-end pb-2">
                    <FieldLabel htmlFor="sys-prov-enabled">Provisioning enabled</FieldLabel>
                    <Switch id="sys-prov-enabled" checked={provEnabled} onCheckedChange={setProvEnabled} />
                  </Field>
                </FieldGroup>
                <div className="flex justify-end">
                  <Button type="submit" disabled={busy !== ""}>
                    {busy === "admin/settings" && <Spinner data-icon="inline-start" />}
                    {busy === "admin/settings" ? "Saving" : "Save settings"}
                  </Button>
                </div>
              </form>
              <AlertDialog
                open={Boolean(disableProvisioning)}
                onOpenChange={(open) => {
                  if (!open && !busy) setDisableProvisioning(false);
                }}
              >
                <AlertDialogContent>
                  <AlertDialogHeader>
                    <AlertDialogTitle className="wrap-anywhere">Disable provisioning?</AlertDialogTitle>
                    <AlertDialogDescription className="wrap-anywhere">
                      This blocks new provisioning requests across all namespaces. Other settings in this form
                      will also be saved.
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
                    <AlertDialogAction
                      variant="destructive"
                      disabled={!!busy}
                      onClick={() => {
                        void saveSettings();
                      }}
                    >
                      Disable and save
                    </AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            </CardContent>
          </Card>
          <DefaultTenantPolicyCard
            policy={settings.defaultTenantPolicy}
            onSaved={(next) => setSettings((current) => (current ? { ...current, defaultTenantPolicy: next } : current))}
          />
          </div>
        )}
      </TabsContent>
      <TabsContent retain value="instructions" className="min-w-0">
        {/* Only the viewer is named, so this tab makes one request and reads the same on every visit. */}
        <PlatformInstructionsTab viewer={viewer} />
      </TabsContent>
      <TabsContent value="users" className="grid min-w-0 gap-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <InputGroup className="w-full sm:max-w-xs">
            <InputGroupAddon>
              <MagnifyingGlassIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              value={search}
              aria-label="Search users"
              placeholder="Search users"
              onChange={(e) => {
                setSearch(e.target.value);
                table.setPageIndex(0);
              }}
            />
          </InputGroup>
          <Button onClick={() => setCreateOpen(true)}>
            <UserPlus data-icon="inline-start" aria-hidden="true" />
            Create user
          </Button>
        </div>
        <Dialog open={createOpen} onOpenChange={setCreateOpen}>
          <DialogContent className="max-h-[min(90dvh,40rem)] overflow-y-auto sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Create user</DialogTitle>
              <DialogDescription>Choose an existing namespace.</DialogDescription>
            </DialogHeader>
            <form onSubmit={create}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="user-email">Email</FieldLabel>
                  <Input
                    id="user-email"
                    type="email"
                    autoComplete="email"
                    value={email}
                    onChange={(event) => setEmail(event.target.value)}
                    required
                  />
                </Field>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="user-display-name">Display name (optional)</FieldLabel>
                    <Input
                      id="user-display-name"
                      value={displayName}
                      onChange={(event) => setDisplayName(event.target.value)}
                      maxLength={80}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="user-namespace">Namespace</FieldLabel>
                    <Input
                      id="user-namespace"
                      value={namespace}
                      onChange={(event) => setNamespace(event.target.value)}
                      required
                    />
                  </Field>
                </div>
                <Button type="submit" disabled={busy !== "" || !email.trim()}>
                  {busy ? "Working…" : "Create user"}
                </Button>
              </FieldGroup>
            </form>
          </DialogContent>
        </Dialog>

        {users === undefined ? (
          <TableSkeleton label="Loading users" />
        ) : users === null ? (
          <LoadError title="Could not load users" onRetry={() => window.location.reload()} />
        ) : !table.getRowModel().rows.length ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><UsersIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>{term ? "No matching users" : "No users"}</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : (
          <>
            <div className="min-w-0 overflow-x-auto rounded-lg border">
              <Table aria-label="Tenant users" className="table-fixed">
                <TableHeader>
                  {table.getHeaderGroups().map((group) => (
                    <TableRow key={group.id}>
                      {group.headers.map((header) => (
                        <TableHead key={header.id} className={userColumnClass(header.column.id)}>
                          {flexRender(header.column.columnDef.header, header.getContext())}
                        </TableHead>
                      ))}
                    </TableRow>
                  ))}
                </TableHeader>
                <TableBody>
                  {table.getRowModel().rows.map((row) => (
                    <TableRow key={row.id}>
                      {row.getVisibleCells().map((cell) => (
                        <TableCell key={cell.id} className={userColumnClass(cell.column.id)}>
                          {flexRender(cell.column.columnDef.cell, cell.getContext())}
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <span className="text-sm">Rows per page</span>
                <Select
                  value={String(pageSize)}
                  onValueChange={(value) => {
                    if (value) setPagination({ pageSize: Number(value), pageIndex: 0 });
                  }}
                >
                  <SelectTrigger aria-label="Rows per page" size="sm">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {[10, 25, 50, 100].map((size) => (
                        <SelectItem key={size} value={String(size)}>
                          {size}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              <div className="flex items-center gap-2">
                <span aria-live="polite" className="mr-2 text-sm text-muted-foreground">
                  Page {pageIndex + 1} of {table.getPageCount()}
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!table.getCanPreviousPage()}
                  onClick={() => table.previousPage()}
                >
                  Previous
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={!table.getCanNextPage()}
                  onClick={() => table.nextPage()}
                >
                  Next
                </Button>
              </div>
            </div>
          </>
        )}
        <Dialog
          open={Boolean(selected)}
          onOpenChange={(open) => {
            if (!open && !busy) {
              setSelectedId("");
              setIssued(null);
              setShowIssuedToken(false);
              setRevokeTokenID("");
            }
          }}
        >
          {selected && (
            <DialogContent className="max-h-[85dvh] overflow-y-auto sm:max-w-md">
              <DialogHeader>
                <DialogTitle>{actions[action]}</DialogTitle>
                <DialogDescription className="wrap-anywhere">
                  {selected.displayName || selected.email}
                </DialogDescription>
              </DialogHeader>
              {action === "account" && (
                <FieldGroup>
                  <Field orientation="horizontal">
                    <FieldLabel htmlFor="user-role">Role</FieldLabel>
                    <Select
                      items={accountRoles}
                      value={role}
                      disabled={!!busy}
                      onValueChange={(role) => {
                        if (role) setRole(role);
                      }}
                    >
                      <SelectTrigger id="user-role" className="w-32">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="user">{accountRoles.user}</SelectItem>
                          <SelectItem value="admin">{accountRoles.admin}</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                  <Field orientation="horizontal">
                    <FieldLabel htmlFor="user-enabled">Account enabled</FieldLabel>
                    <Switch
                      id="user-enabled"
                      disabled={!!busy}
                      checked={enabled}
                      onCheckedChange={setEnabled}
                    />
                  </Field>
                  <DialogFooter>
                    <Button variant="outline" disabled={!!busy} onClick={() => setSelectedId("")}>
                      Cancel
                    </Button>
                    <Button
                      disabled={!!busy || (!roleChanged && !statusChanged)}
                      onClick={() => setConfirmation("access")}
                    >
                      Save changes
                    </Button>
                  </DialogFooter>
                  <AlertDialog
                    open={confirmation === "access"}
                    onOpenChange={(open) => {
                      if (!open && !busy) setConfirmation(null);
                    }}
                  >
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle className="wrap-anywhere">Update account access?</AlertDialogTitle>
                        <AlertDialogDescription className="wrap-anywhere">
                          {selected.email}
                          {roleChanged && (
                            <span className="block">
                              {role === "admin"
                                ? "Grant platform admin access."
                                : "Remove platform admin access."}
                            </span>
                          )}
                          {statusChanged && (
                            <span className="block">{enabled ? "Allow sign-in." : "Block sign-in."}</span>
                          )}
                        </AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel disabled={!!busy}>Back</AlertDialogCancel>
                        <AlertDialogAction
                          variant={statusChanged && !enabled ? "destructive" : "default"}
                          disabled={!!busy}
                          onClick={() => {
                            void saveAccess();
                          }}
                        >
                          {busy ? "Saving…" : "Confirm changes"}
                        </AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                </FieldGroup>
              )}
              {action === "quota" && (
                <form
                  onSubmit={(event) => {
                    event.preventDefault();
                    void mutate(userPath + "/quota", "PATCH", {
                      maxOwnedNamespaces: quotaValue.trim() === "" ? null : Number(quotaValue),
                    });
                  }}
                >
                  <Field>
                    <FieldLabel htmlFor="user-quota">Max owned namespaces</FieldLabel>
                    <div className="flex gap-2">
                      <Input
                        id="user-quota"
                        type="number"
                        min="0"
                        value={quotaValue}
                        onChange={(event) => setQuotaValue(event.target.value)}
                        placeholder="Platform default"
                      />
                      <Button
                        type="submit"
                        disabled={!!busy || quotaValue === (selected.maxOwnedNamespaces?.toString() ?? "")}
                      >
                        Save quota
                      </Button>
                    </div>
                    <FieldDescription>Leave blank to use the platform default.</FieldDescription>
                  </Field>
                </form>
              )}
              {action === "sandboxes" && (
                <div className="grid gap-3">
                  {busy === selected.id ? (
                    <TableSkeleton label="Loading sandboxes" />
                  ) : !sandboxUser ? (
                    <Button variant="outline" disabled={!!busy} onClick={() => void showSandboxes(selected)}>
                      Retry loading sandboxes
                    </Button>
                  ) : sandboxes.length ? (
                    sandboxes.map((item) => (
                      <div key={item.name} className="flex flex-wrap items-center justify-between gap-2">
                        <span className="wrap-anywhere">
                          {item.name} <StatusBadge status={item.phase} />
                        </span>
                        <AlertDialog>
                          <AlertDialogTrigger
                            render={<Button variant="outline" size="sm" disabled={!!busy} />}
                          >
                            Delete
                          </AlertDialogTrigger>
                          <AlertDialogContent>
                            <AlertDialogHeader>
                              <AlertDialogTitle className="wrap-anywhere">
                                Delete {item.name}?
                              </AlertDialogTitle>
                              <AlertDialogDescription>
                                This permanently deletes the sandbox and its workspace.
                              </AlertDialogDescription>
                            </AlertDialogHeader>
                            <AlertDialogFooter>
                              <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
                              <AlertDialogAction
                                variant="destructive"
                                disabled={!!busy}
                                onClick={async () => {
                                  if (
                                    await mutate(
                                      userPath + "/sandboxes/" + encodeURIComponent(item.name),
                                      "DELETE",
                                      undefined,
                                      "Sandbox deleted",
                                    )
                                  ) {
                                    setSandboxes((current) => current.filter((s) => s.name !== item.name));
                                  }
                                }}
                              >
                                Delete sandbox
                              </AlertDialogAction>
                            </AlertDialogFooter>
                          </AlertDialogContent>
                        </AlertDialog>
                      </div>
                    ))
                  ) : (
                    <Empty>
                      <EmptyHeader>
                        <EmptyTitle>No sandboxes</EmptyTitle>
                      </EmptyHeader>
                    </Empty>
                  )}
                </div>
              )}
              {action === "tokens" && (
                <FieldGroup>
                  {issued ? (
                    <Field>
                      <FieldLabel htmlFor="issued-token">New API token</FieldLabel>
                      <InputGroup className="min-w-0">
                        <InputGroupInput
                          id="issued-token"
                          className="min-w-0"
                          readOnly
                          type={showIssuedToken ? "text" : "password"}
                          autoComplete="off"
                          spellCheck={false}
                          value={issued.token}
                          onFocus={(e) => e.target.select()}
                        />
                        <InputGroupAddon align="inline-end">
                          <InputGroupButton
                            size="icon-xs"
                            aria-label={showIssuedToken ? "Hide API token" : "Show API token"}
                            onClick={() => setShowIssuedToken((current) => !current)}
                          >
                            {showIssuedToken ? <EyeSlashIcon aria-hidden="true" /> : <EyeIcon aria-hidden="true" />}
                          </InputGroupButton>
                          <InputGroupButton
                            size="icon-xs"
                            aria-label="Copy API token"
                            onClick={() => void copyIssuedToken()}
                          >
                            <Copy aria-hidden="true" />
                          </InputGroupButton>
                        </InputGroupAddon>
                      </InputGroup>
                      <FieldDescription>Copy this token now. It appears only once.</FieldDescription>
                    </Field>
                  ) : (
                    <Button disabled={!!busy} onClick={() => setConfirmation("issue")}>
                      Issue token
                    </Button>
                  )}
                  <Field>
                    <FieldLabel htmlFor="revoke-token-id">Token ID</FieldLabel>
                    <Input
                      id="revoke-token-id"
                      value={revokeTokenID}
                      onChange={(e) => setRevokeTokenID(e.target.value)}
                    />
                    <Button
                      variant="destructive"
                      disabled={!!busy || !revokeTokenID.trim()}
                      onClick={() => setConfirmation("revoke")}
                    >
                      Revoke token
                    </Button>
                  </Field>
                  <AlertDialog
                    open={confirmation === "issue"}
                    onOpenChange={(open) => {
                      if (!open && !busy) setConfirmation(null);
                    }}
                  >
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle className="wrap-anywhere">Issue API token?</AlertDialogTitle>
                        <AlertDialogDescription className="wrap-anywhere">
                          Anyone with this token can make requests as {selected.email}.
                        </AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
                        <AlertDialogAction
                          variant="default"
                          disabled={!!busy}
                          onClick={() => {
                            setConfirmation(null);
                            void mutate(userPath + "/tokens", "POST");
                          }}
                        >
                          Issue token
                        </AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                  <AlertDialog
                    open={confirmation === "revoke"}
                    onOpenChange={(open) => {
                      if (!open && !busy) setConfirmation(null);
                    }}
                  >
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle className="wrap-anywhere">
                          Revoke token {revokeTokenID.trim()}?
                        </AlertDialogTitle>
                        <AlertDialogDescription className="wrap-anywhere">
                          Clients using this token for {selected.email} will lose access.
                        </AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
                        <AlertDialogAction
                          variant="destructive"
                          disabled={!!busy}
                          onClick={() => {
                            setConfirmation(null);
                            void revokeToken();
                          }}
                        >
                          Revoke token
                        </AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                </FieldGroup>
              )}
            </DialogContent>
          )}
        </Dialog>
      </TabsContent>
      <TabsContent retain value="quotas">
        {users === undefined ? (
          <Skeleton className="h-48 rounded-lg w-full" aria-label="Loading tenant quotas" />
        ) : (
          <TenantQuotasTab
            namespaces={Array.from(new Set((users ?? []).map((user) => user.namespace).filter(Boolean))).sort()}
            defaultConfigured={Boolean(settings?.defaultTenantPolicy)}
          />
        )}
      </TabsContent>
    </Tabs>
  );
}
