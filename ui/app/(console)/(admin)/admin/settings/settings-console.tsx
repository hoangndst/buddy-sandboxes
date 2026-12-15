"use client";

import { usePathname, useSearchParams } from "next/navigation";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Skeleton } from "@/components/ui/skeleton";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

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
};
type UserSandbox = { name: string; phase?: string };

export function AdminSettingsConsole() {
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const tab = searchParams.get("tab") === "users" ? "users" : "platform";

  function changeTab(value: string) {
    const params = new URLSearchParams(searchParams.toString());
    if (value === "platform") params.delete("tab");
    else params.set("tab", value);
    const query = params.toString();
    window.history.pushState(null, "", query ? `${pathname}?${query}` : pathname);
  }

  const [users, setUsers] = useState<User[] | null>();
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [namespace, setNamespace] = useState("default");
  const [busy, setBusy] = useState("");
  const [issued, setIssued] = useState<{ id: string; token: string; userID: string } | null>(null);
  const [sandboxUser, setSandboxUser] = useState("");
  const [sandboxes, setSandboxes] = useState<UserSandbox[]>([]);
  const [revokeTokenID, setRevokeTokenID] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [settings, setSettings] = useState<SystemSettings | null>();
  const [defaultQuota, setDefaultQuota] = useState("3");
  const [provEnabled, setProvEnabled] = useState(true);
  const [provTenantLimit, setProvTenantLimit] = useState("0");
  const [provConcurrentLimit, setProvConcurrentLimit] = useState("0");
  const [quotaUser, setQuotaUser] = useState<User | null>(null);
  const [quotaValue, setQuotaValue] = useState("");

  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/admin/users", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load users (${response.status})`);
    const data = await response.json() as { items?: User[] };
    setUsers(data.items ?? []);
  }, []);
  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/admin/users", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load users (${response.status})`);
      return response.json() as Promise<{ items?: User[] }>;
    }).then((data) => { if (current) setUsers(data.items ?? []); }).catch((cause: unknown) => { if (!current) return; setUsers(null); toast.add({ title: "Could not load users", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    gatewayClientFetch("/api/gateway/admin/settings", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) return null;
      return response.json() as Promise<SystemSettings>;
    }).then((data) => {
      if (!current) return;
      if (!data) return setSettings(null);
      setSettings(data);
      setDefaultQuota(String(data.defaultMaxOwnedNamespaces));
      setProvEnabled(data.provisioningEnabled);
      setProvTenantLimit(String(data.provisioningTenantLimit));
      setProvConcurrentLimit(String(data.provisioningConcurrentLimit));
    }).catch(() => { if (current) setSettings(null); });
    return () => { current = false; };
  }, []);

  async function mutate(path: string, method: string, body?: unknown) {
    setBusy(path);
    try {
      const response = await gatewayClientFetch(`/api/gateway/${path}`, { method, ...(body === undefined ? {} : { headers: { "content-type": "application/json" }, body: JSON.stringify(body) }) });
      if (!response.ok) throw new Error((await response.text()) || `Request failed (${response.status})`);
      const data = response.status === 204 ? null : await response.json().catch(() => null);
      if (data?.token) { setIssued({ id: data.id, token: data.token, userID: path.split("/")[2] }); setRevokeTokenID(data.id); }
      await refresh();
      toast.add({ title: data?.token ? "API token issued" : "User updated", type: "success" });
      return true;
    } catch (cause) { toast.add({ title: "Request failed", description: cause instanceof Error ? cause.message : undefined, type: "error" }); return false; }
    finally { setBusy(""); }
  }

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (await mutate("admin/users", "POST", { email: email.trim(), ...(displayName.trim() ? { displayName: displayName.trim() } : {}), namespace })) { setEmail(""); setDisplayName(""); setCreateOpen(false); }
  }

  async function showSandboxes(user: User) {
    setBusy(user.id); setSandboxUser(user.id);
    try {
      const response = await gatewayClientFetch(`/api/gateway/admin/users/${encodeURIComponent(user.id)}/sandboxes`, { cache: "no-store" });
      if (!response.ok) throw new Error((await response.text()) || `Could not list sandboxes (${response.status})`);
      const data = await response.json() as { items?: UserSandbox[]; sandboxes?: UserSandbox[] };
      setSandboxes(data.items ?? data.sandboxes ?? []);
    } catch (cause) { setSandboxUser(""); toast.add({ title: "Could not load user sandboxes", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(""); }
  }

  async function saveSettings(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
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
      if (!response.ok) throw new Error((await response.text()) || `Could not save settings (${response.status})`);
      const updated = (await response.json()) as SystemSettings;
      setSettings(updated);
      await refresh();
      toast.add({ title: "Platform settings updated", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not update settings", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusy("");
    }
  }

  async function saveQuota(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!quotaUser) return;
    const trimmed = quotaValue.trim();
    const maxOwnedNamespaces = trimmed === "" ? null : Number(trimmed);
    if (await mutate(`admin/users/${encodeURIComponent(quotaUser.id)}/quota`, "PATCH", { maxOwnedNamespaces })) {
      setQuotaUser(null);
      setQuotaValue("");
    }
  }

  return <Tabs value={tab} onValueChange={changeTab} className="min-w-0 gap-6">
    <TabsList variant="line" aria-label="Administration settings">
      <TabsTrigger value="platform">Platform settings</TabsTrigger>
      <TabsTrigger value="users">Users</TabsTrigger>
    </TabsList>
    <TabsContent value="platform">
    {settings === undefined ? (
      <Skeleton className="h-48 w-full" aria-label="Loading platform settings" />
    ) : settings === null ? (
      <Button variant="outline" onClick={() => window.location.reload()}>Retry loading platform settings</Button>
    ) : (
      <Card>
        <CardHeader>
          <CardTitle>Platform settings</CardTitle>
          <CardDescription>Runtime namespace quotas and provisioning admission limits.</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={saveSettings} className="grid gap-4">
            <div className="grid gap-4 sm:grid-cols-4">
              <Field>
                <FieldLabel htmlFor="sys-default-quota">Default namespace quota</FieldLabel>
                <Input id="sys-default-quota" type="number" min="0" value={defaultQuota} onChange={(event) => setDefaultQuota(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="sys-tenant-limit">Provisioning tenant limit</FieldLabel>
                <Input id="sys-tenant-limit" type="number" min="0" value={provTenantLimit} onChange={(event) => setProvTenantLimit(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="sys-concurrent-limit">Concurrent provisioning</FieldLabel>
                <Input id="sys-concurrent-limit" type="number" min="0" value={provConcurrentLimit} onChange={(event) => setProvConcurrentLimit(event.target.value)} />
              </Field>
              <Field orientation="horizontal" className="items-center justify-between self-end pb-2">
                <FieldLabel htmlFor="sys-prov-enabled">Provisioning enabled</FieldLabel>
                <Switch id="sys-prov-enabled" checked={provEnabled} onCheckedChange={setProvEnabled} />
              </Field>
            </div>
            <div className="flex justify-end">
              <Button type="submit" disabled={busy !== ""}>{busy === "admin/settings" ? "Saving…" : "Save settings"}</Button>
            </div>
          </form>
        </CardContent>
      </Card>
    )}
    </TabsContent>
    <TabsContent value="users" className="grid min-w-0 gap-6">
    <div className="flex justify-end"><Button onClick={() => setCreateOpen(true)}>Create user</Button></div>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent><DialogHeader><DialogTitle>Create user</DialogTitle><DialogDescription>The namespace must already be enabled for this tenant.</DialogDescription></DialogHeader><form onSubmit={create}><FieldGroup><Field><FieldLabel htmlFor="user-email">Email</FieldLabel><Input id="user-email" type="email" autoComplete="email" value={email} onChange={(event) => setEmail(event.target.value)} required/></Field><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="user-display-name">Display name (optional)</FieldLabel><Input id="user-display-name" value={displayName} onChange={(event) => setDisplayName(event.target.value)} maxLength={80}/></Field><Field><FieldLabel htmlFor="user-namespace">Namespace</FieldLabel><Input id="user-namespace" value={namespace} onChange={(event) => setNamespace(event.target.value)} required/></Field></div><Button type="submit" disabled={busy !== "" || !email.trim()}>{busy ? "Working…" : "Create user"}</Button></FieldGroup></form></DialogContent></Dialog>
    <Dialog open={Boolean(quotaUser)} onOpenChange={(open) => { if (!open) setQuotaUser(null); }}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Namespace quota</DialogTitle>
          <DialogDescription>Set a custom owned-namespace limit for {quotaUser?.displayName || quotaUser?.email}, or leave blank to use the platform default.</DialogDescription>
        </DialogHeader>
        <form onSubmit={saveQuota}>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="user-quota-input">Max owned namespaces</FieldLabel>
              <Input id="user-quota-input" type="number" min="0" value={quotaValue} onChange={(event) => setQuotaValue(event.target.value)} placeholder="Use platform default" />
              <FieldDescription>Currently owns {quotaUser?.ownedNamespaces ?? 0} namespace(s).</FieldDescription>
            </Field>
          </FieldGroup>
          <DialogFooter className="mt-6">
            <Button type="button" variant="outline" onClick={() => setQuotaUser(null)}>Cancel</Button>
            <Button type="submit" disabled={busy !== ""}>{busy ? "Saving…" : "Save quota"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
    <Card><CardHeader><CardTitle>Tenant users</CardTitle><CardDescription>Manage roles, quotas, account status, sandbox ownership, and API tokens.</CardDescription></CardHeader><CardContent>{users === undefined ? <TableSkeleton label="Loading users" /> : users === null ? <Button variant="outline" onClick={() => window.location.reload()}>Retry loading users</Button> : <div className="overflow-x-auto"><Table className="min-w-[960px]"><TableHeader><TableRow><TableHead>User</TableHead><TableHead>Email</TableHead><TableHead>Namespace</TableHead><TableHead>Quota</TableHead><TableHead>Status</TableHead><TableHead>Role</TableHead><TableHead>Created</TableHead><TableHead>Actions</TableHead></TableRow></TableHeader><TableBody>{users.map((user) => <TableRow key={user.id}><TableCell><span className="font-medium">{user.displayName || user.email}</span><span className="block font-mono text-xs text-muted-foreground">{user.id}</span></TableCell><TableCell>{user.email}</TableCell><TableCell>{user.namespace || "-"}</TableCell><TableCell className="font-mono text-xs">{user.ownedNamespaces ?? 0}/{user.effectiveMaxOwnedNamespaces ?? "-"}</TableCell><TableCell><StatusBadge status={user.disabled ? "disabled" : "enabled"} label={user.disabled ? "Disabled" : "Enabled"}/></TableCell><TableCell><Select value={user.role} onValueChange={(role) => { if (role) void mutate(`admin/users/${encodeURIComponent(user.id)}/role`, "PATCH", { role }); }}><SelectTrigger className="w-32" aria-label={`Role for ${user.displayName || user.email}`}><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="user">User</SelectItem><SelectItem value="admin">Admin</SelectItem></SelectGroup></SelectContent></Select></TableCell><TableCell>{new Date(user.created).toLocaleDateString()}</TableCell><TableCell><div className="flex flex-wrap gap-2"><Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => { setQuotaUser(user); setQuotaValue(user.maxOwnedNamespaces != null ? String(user.maxOwnedNamespaces) : ""); }}>Quota</Button><Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => void mutate(`admin/users/${encodeURIComponent(user.id)}`, "PATCH", { disabled: !user.disabled })}>{user.disabled ? "Enable" : "Disable"}</Button><Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => void showSandboxes(user)}>Sandboxes</Button><Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => void mutate(`admin/users/${encodeURIComponent(user.id)}/tokens`, "POST")}>Issue token</Button></div></TableCell></TableRow>)}</TableBody></Table></div>}</CardContent></Card>
    {sandboxUser && <Card><CardHeader><CardTitle>User sandboxes</CardTitle><CardDescription>{sandboxUser}</CardDescription></CardHeader><CardContent>{busy === sandboxUser ? <TableSkeleton label="Loading user sandboxes" /> : sandboxes.length ? <div className="grid gap-2">{sandboxes.map((item) => <div className="flex items-center justify-between gap-4 border-b py-2" key={item.name}><span>{item.name} <StatusBadge status={item.phase}/></span><Button variant="destructive" size="sm" disabled={busy !== ""} onClick={() => void mutate(`admin/users/${encodeURIComponent(sandboxUser)}/sandboxes/${encodeURIComponent(item.name)}`, "DELETE")}>Delete sandbox</Button></div>)}</div> : <p className="text-sm text-muted-foreground">No sandboxes for this user.</p>}</CardContent></Card>}
    {issued && <Card><CardHeader><CardTitle>New API token</CardTitle><CardDescription>This token is shown once. Copy it now and store it securely.</CardDescription></CardHeader><CardContent><p className="break-all font-mono text-sm">{issued.token}</p><p className="mt-2 text-xs text-muted-foreground">Token ID: {issued.id}</p><Field className="mt-4"><FieldLabel htmlFor="revoke-token-id">Token ID to revoke</FieldLabel><Input id="revoke-token-id" value={revokeTokenID} onChange={(event) => setRevokeTokenID(event.target.value)} placeholder={issued.id}/><Button variant="outline" disabled={busy !== "" || !revokeTokenID.trim()} onClick={() => { void mutate(`admin/users/${encodeURIComponent(issued.userID)}/tokens/${encodeURIComponent(revokeTokenID.trim())}`, "DELETE"); setIssued(null); setRevokeTokenID(""); }}>Revoke token</Button></Field></CardContent></Card>}
    </TabsContent>
  </Tabs>;
}
