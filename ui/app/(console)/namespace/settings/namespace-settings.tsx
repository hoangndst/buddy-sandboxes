"use client";

import { useCallback, useEffect, useState } from "react";
import type { NamespaceSummary } from "@/lib/session";
import { useRouter } from "next/navigation";
import { gatewayClientFetch, invalidatePendingGetsForNamespaceChange } from "@/lib/gateway-client";
import { Copy, UserPlus, Trash, DotsThree, UserMinus, Crown, SignOut } from "@phosphor-icons/react";
import { CopyButton } from "@/components/copy-button";
import { formatRelativeTime } from "@/lib/relative-time";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
  DialogTrigger,
  DialogClose,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SettingsSkeleton } from "@/components/loading-content";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

const memberRoles = { member: "Member", admin: "Admin" };
const roleLabels = { ...memberRoles, owner: "Owner" };

type Member = { userId: string; email: string; displayName?: string; role: string; createdAt: string };
type Invitation = {
  id: string;
  invitedEmail: string;
  role: string;
  expiresAt: string;
  acceptedAt?: string | null;
  revokedAt?: string | null;
  createdAt: string;
};

async function responseError(response: Response) {
  const body = await response.text();
  if (!body) return `Request failed (${response.status})`;
  try {
    const parsed = JSON.parse(body) as { error?: unknown; message?: unknown; detail?: unknown };
    for (const value of [parsed.error, parsed.message, parsed.detail])
      if (typeof value === "string" && value.trim()) return value;
  } catch {}
  return body;
}

export function NamespaceSettings({
  namespace,
  namespaces,
  savedName,
  role,
  userId,
}: {
  namespace: string;
  namespaces: NamespaceSummary[];
  savedName: string;
  role: string;
  userId?: string;
}) {
  const router = useRouter();
  const canManage = role === "owner" || role === "admin";
  const isOwner = role === "owner";
  const [members, setMembers] = useState<Member[]>([]);
  const [invitations, setInvitations] = useState<Invitation[]>([]);
  const [displayName, setDisplayName] = useState(savedName);
  const [inviteEmail, setInviteEmail] = useState("");
  const [inviteRole, setInviteRole] = useState("member");
  const [inviteOpen, setInviteOpen] = useState(false);
  const [status, setStatus] = useState<"loading" | "ready" | "failed">("loading");
  const [attempt, setAttempt] = useState(0);
  const [createdInvite, setCreatedInvite] = useState("");
  const [busy, setBusy] = useState("");
  const [roleChange, setRoleChange] = useState<{ member: Member; role: keyof typeof memberRoles } | null>(
    null,
  );
  const [inviteToRevoke, setInviteToRevoke] = useState<Invitation | null>(null);
  const [removeTarget, setRemoveTarget] = useState<Member | null>(null);
  const [transferTarget, setTransferTarget] = useState<Member | null>(null);
  const [deleteOpen, setDeleteOpen] = useState(false);

  const load = useCallback(async () => {
    const responses = await Promise.all([
      gatewayClientFetch(`/api/gateway/namespaces/${encodeURIComponent(namespace)}/members`, {
        cache: "no-store",
      }),
      canManage
        ? gatewayClientFetch(`/api/gateway/namespaces/${encodeURIComponent(namespace)}/invitations`, {
            cache: "no-store",
          })
        : null,
    ]);
    if (!responses[0].ok) throw new Error(await responseError(responses[0]));
    if (responses[1] && !responses[1].ok) throw new Error(await responseError(responses[1]));
    const [memberData, invitationData] = await Promise.all([
      responses[0].json() as Promise<{ items?: Member[] }>,
      responses[1]?.ok
        ? (responses[1].json() as Promise<{ items?: Invitation[] }>)
        : Promise.resolve({ items: [] as Invitation[] }),
    ]);
    return {
      members: memberData.items ?? [],
      invitations: invitationData.items ?? [],
    };
  }, [canManage, namespace]);

  useEffect(() => {
    let current = true;
    load()
      .then((data) => {
        if (!current) return;
        setStatus("ready");
        setMembers(data.members);
        setInvitations(data.invitations);
      })
      .catch((cause: unknown) => {
        if (!current) return;
        setStatus("failed");
        toast.add({
          title: "Could not load namespace settings",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      });
    return () => {
      current = false;
    };
  }, [namespace, load, attempt]);

  async function mutate(key: string, path: string, method: string, body?: unknown) {
    setBusy(key);
    try {
      const response = await fetch(path, {
        method,
        ...(body === undefined
          ? {}
          : { headers: { "content-type": "application/json" }, body: JSON.stringify(body) }),
      });
      if (!response.ok) throw new Error(await responseError(response));

      return response;
    } catch (cause) {
      const message = cause instanceof Error ? cause.message : "Request failed.";
      toast.add({ title: "Could not update namespace", description: message, type: "error" });
      return null;
    } finally {
      setBusy("");
    }
  }

  async function rename(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const result = await mutate(
      "rename",
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}`,
      "PATCH",
      { displayName: displayName.trim() },
    );
    if (result) {
      const updated = (await result.json()) as NamespaceSummary;
      setDisplayName(updated.displayName ?? "");
      router.refresh();
      toast.add({ title: "Namespace name saved", type: "success" });
    }
  }

  async function invite(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const response = await mutate(
      "invite",
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/invitations`,
      "POST",
      { email: inviteEmail.trim(), role: inviteRole },
    );
    if (!response) return;
    const result = (await response.json()) as { token: string; invitation: Invitation };
    setInvitations((items) => [result.invitation, ...items]);
    if (result.token)
      setCreatedInvite(
        `${window.location.origin}/invitations/accept?token=${encodeURIComponent(result.token)}`,
      );

    toast.add({ title: "Invitation created", type: "success" });
  }

  async function removeMember(member: Member) {
    if (member.userId === userId) {
      setBusy(`remove:${member.userId}`);
      try {
        const response = await fetch(
          `/api/gateway/namespaces/${encodeURIComponent(namespace)}/members/${encodeURIComponent(member.userId)}`,
          { method: "DELETE" },
        );
        if (!response.ok) throw new Error(await responseError(response));
        const next =
          namespaces.find((item) => item.name !== namespace && item.isDefault) ??
          namespaces.find((item) => item.name !== namespace);
        if (next) {
          const switchResponse = await fetch("/api/auth/namespace", {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({ namespace: next.name }),
          });
          if (!switchResponse.ok) {
            throw new Error(await responseError(switchResponse));
          }
          invalidatePendingGetsForNamespaceChange();
        }
        toast.add({ title: "You left the namespace", type: "success" });
        router.replace("/");
        router.refresh();
      } catch (cause) {
        toast.add({
          title: "Could not leave namespace",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      } finally {
        setBusy("");
      }
      return;
    }
    const response = await mutate(
      `remove:${member.userId}`,
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/members/${encodeURIComponent(member.userId)}`,
      "DELETE",
    );
    if (response) {
      setRemoveTarget(null);
      setMembers((items) => items.filter((item) => item.userId !== member.userId));
      toast.add({ title: "Member removed", type: "success" });
    }
  }

  async function transferOwnership() {
    if (!transferTarget) return;
    const response = await mutate(
      `transfer:${transferTarget.userId}`,
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/members/${encodeURIComponent(transferTarget.userId)}`,
      "PATCH",
      { role: "owner" },
    );
    if (response) {
      setTransferTarget(null);
      await fetch("/api/auth/namespace", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ namespace }),
      });
      toast.add({ title: "Namespace ownership transferred", type: "success" });
      router.refresh();
    }
  }

  async function deleteNamespace() {
    setBusy("delete");
    try {
      const response = await fetch(`/api/gateway/namespaces/${encodeURIComponent(namespace)}`, {
        method: "DELETE",
      });
      if (!response.ok) throw new Error(await responseError(response));
      const next =
        namespaces.find((item) => item.name !== namespace && item.isDefault) ??
        namespaces.find((item) => item.name !== namespace);
      if (next) {
        const switchResponse = await fetch("/api/auth/namespace", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ namespace: next.name }),
        });
        if (switchResponse.ok) invalidatePendingGetsForNamespaceChange();
      }
      toast.add({ title: "Namespace deleted", type: "success" });
      setDeleteOpen(false);
      router.replace("/");
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not delete namespace",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy("");
    }
  }

  async function changeRole(member: Member, next: string | null) {
    if (!next || next === member.role) return;
    const response = await mutate(
      "role",
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/members/${encodeURIComponent(member.userId)}`,
      "PATCH",
      { role: next },
    );
    if (response) {
      setRoleChange(null);
      setMembers((items) =>
        items.map((item) => (item.userId === member.userId ? { ...item, role: next } : item)),
      );
      toast.add({ title: "Member role updated", type: "success" });
    }
  }

  async function revoke(id: string) {
    const response = await mutate(
      "revoke",
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/invitations/${encodeURIComponent(id)}`,
      "DELETE",
    );
    if (response) {
      setInviteToRevoke(null);
      setInvitations((items) => items.filter((item) => item.id !== id));
      toast.add({ title: "Invitation revoked", type: "success" });
    }
  }

  if (status === "loading") return <SettingsSkeleton />;
  if (status === "failed")
    return (
      <Empty className="border">
        <EmptyHeader>
          <EmptyTitle>Could not load namespace settings</EmptyTitle>
        </EmptyHeader>
        <Button
          variant="outline"
          onClick={() => {
            setStatus("loading");
            setAttempt((value) => value + 1);
          }}
        >
          Retry loading settings
        </Button>
      </Empty>
    );

  const pendingInvitations = invitations.filter((item) => !item.acceptedAt && !item.revokedAt);
  const canRemove = (member: Member) =>
    member.role !== "owner" &&
    (member.userId === userId || isOwner || (role === "admin" && member.role === "member"));
  const showActions = members.some(canRemove);
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>General</CardTitle>
          <CardDescription>Display name and namespace ID.</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {canManage ? (
            <form onSubmit={rename} className="flex flex-col gap-4">
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="namespace-name">Display name</FieldLabel>
                  <Input
                    id="namespace-name"
                    value={displayName}
                    placeholder={namespace}
                    onChange={(event) => setDisplayName(event.target.value)}
                    maxLength={80}
                    disabled={busy !== ""}
                  />
                </Field>
              </FieldGroup>
              <div>
                <Button
                  type="submit"
                  disabled={busy !== "" || !displayName.trim() || displayName.trim() === savedName}
                >
                  {busy === "rename" && <Spinner data-icon="inline-start" />}
                  Save changes
                </Button>
              </div>
            </form>
          ) : (
            <p className="text-sm font-medium wrap-anywhere">{savedName || namespace}</p>
          )}
          <div className="flex min-w-0 items-center gap-2">
            <span className="text-sm text-muted-foreground">Namespace ID</span>
            <code className="min-w-0 wrap-anywhere text-xs">{namespace}</code>
            <CopyButton value={namespace} label="Namespace ID" />
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>
            Members <span className="font-mono text-xs tabular-nums text-muted-foreground">{members.length}</span>
          </CardTitle>
          {canManage && (
            <Dialog
              open={inviteOpen}
              onOpenChange={(open) => {
                if (busy === "invite") return;
                setInviteOpen(open);
                if (!open) {
                  setCreatedInvite("");
                  setInviteEmail("");
                  setInviteRole("member");
                }
              }}
            >
              <DialogTrigger render={<Button disabled={busy !== ""} />}>
                <UserPlus data-icon="inline-start" aria-hidden="true" />
                Invite member
              </DialogTrigger>
              <DialogContent className="max-h-[min(90dvh,40rem)] overflow-y-auto sm:max-w-md" showCloseButton={busy !== "invite"}>
                <DialogHeader>
                  <DialogTitle>{createdInvite ? "Invitation link" : "Invite member"}</DialogTitle>
                  <DialogDescription className="wrap-anywhere">
                    {createdInvite
                      ? `Share this link with ${inviteEmail.trim()}. Copy it before closing this dialog.`
                      : "The recipient must sign in with the email address you enter."}
                  </DialogDescription>
                </DialogHeader>
                {createdInvite ? (
                  <>
                    <Input
                      readOnly
                      aria-label="Invitation link"
                      value={createdInvite}
                      onFocus={(event) => event.target.select()}
                    />
                    <DialogFooter>
                      <DialogClose render={<Button variant="outline" />}>Done</DialogClose>
                      <Button
                        onClick={async () => {
                          try {
                            await navigator.clipboard.writeText(createdInvite);
                            toast.add({ title: "Invite link copied", type: "success" });
                          } catch {
                            toast.add({ title: "Select and copy the link manually", type: "error" });
                          }
                        }}
                      >
                        <Copy data-icon="inline-start" aria-hidden="true" />
                        Copy link
                      </Button>
                    </DialogFooter>
                  </>
                ) : (
                  <form onSubmit={invite} className="flex flex-col gap-4">
                    <FieldGroup>
                      <Field>
                        <FieldLabel htmlFor="invite-email">Email address</FieldLabel>
                        <Input
                          id="invite-email"
                          type="email"
                          autoComplete="off"
                          required
                          disabled={!!busy}
                          value={inviteEmail}
                          onChange={(event) => setInviteEmail(event.target.value)}
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="invite-role">Role</FieldLabel>
                        {isOwner ? (
                          <Select
                            items={memberRoles}
                            value={inviteRole}
                            disabled={!!busy}
                            onValueChange={(value) => value && setInviteRole(value)}
                          >
                            <SelectTrigger id="invite-role" className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
                                <SelectItem value="member">{memberRoles.member}</SelectItem>
                                <SelectItem value="admin">{memberRoles.admin}</SelectItem>
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        ) : (
                          <Input id="invite-role" readOnly value="Member" />
                        )}
                      </Field>
                    </FieldGroup>
                    <DialogFooter>
                      <DialogClose render={<Button type="button" variant="outline" disabled={!!busy} />}>
                        Cancel
                      </DialogClose>
                      <Button type="submit" disabled={!!busy || !inviteEmail.trim()}>
                        {busy === "invite" && <Spinner data-icon="inline-start" />}
                        Create invite link
                      </Button>
                    </DialogFooter>
                  </form>
                )}
              </DialogContent>
            </Dialog>
          )}
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          {members.length ? (
            <div className="min-w-0 overflow-x-auto rounded-xl border bg-card">
            <Table aria-label="Members" className="table-fixed">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-full min-w-0">Member</TableHead>
                  <TableHead className="w-24 sm:w-32">Role</TableHead>
                  <TableHead className="hidden w-24 md:table-cell">Joined</TableHead>
                  {showActions && (
                    <TableHead className="w-10">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  )}
                </TableRow>
              </TableHeader>
              <TableBody>
                {members.map((member) => {
                  const self = member.userId === userId;
                  return (
                    <TableRow key={member.userId}>
                      <TableCell className="min-w-0 whitespace-normal">
                        <span className="block break-words font-medium" title={member.displayName || member.email}>{member.displayName || member.email}{self ? " (you)" : ""}</span>
                        {member.displayName && (
                          <span className="block min-w-0 text-muted-foreground" title={member.email}>{member.email.includes("@") ? <>{member.email.slice(0, member.email.lastIndexOf("@"))}<wbr />@{member.email.slice(member.email.lastIndexOf("@") + 1)}</> : member.email}</span>
                        )}
                      </TableCell>
                      <TableCell>
                        {isOwner && !self && member.role !== "owner" ? (
                          <Select
                            items={memberRoles}
                            value={member.role}
                            disabled={!!busy}
                            onValueChange={(role) => {
                              if ((role === "admin" || role === "member") && role !== member.role) {
                                setRoleChange({ member, role });
                              }
                            }}
                          >
                            <SelectTrigger size="sm" aria-label={`Role for ${member.email}`}>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
                                <SelectItem value="member">{memberRoles.member}</SelectItem>
                                <SelectItem value="admin">{memberRoles.admin}</SelectItem>
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        ) : (
                          roleLabels[member.role as keyof typeof roleLabels] ?? member.role
                        )}
                      </TableCell>
                      <TableCell className="hidden text-muted-foreground md:table-cell" title={new Date(member.createdAt).toLocaleString()}>
                        {formatRelativeTime(member.createdAt) || "-"}
                      </TableCell>
                      {showActions && (
                        <TableCell>
                          {canRemove(member) && (
                            <DropdownMenu>
                              <DropdownMenuTrigger
                                render={
                                  <Button
                                    variant="ghost"
                                    size="icon-sm"
                                    disabled={!!busy}
                                    aria-label={`Actions for ${member.email}`}
                                  />
                                }
                              >
                                <DotsThree aria-hidden="true" />
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end" className="w-max min-w-44">
                                <DropdownMenuGroup>
                                  {isOwner && !self && (
                                    <DropdownMenuItem onClick={() => setTransferTarget(member)}>
                                      <Crown aria-hidden="true" />
                                      Transfer ownership
                                    </DropdownMenuItem>
                                  )}
                                  <DropdownMenuItem
                                    variant="destructive"
                                    onClick={() => setRemoveTarget(member)}
                                  >
                                    {self ? (
                                      <>
                                        <SignOut aria-hidden="true" />
                                        Leave namespace
                                      </>
                                    ) : (
                                      <>
                                        <UserMinus aria-hidden="true" />
                                        Remove member
                                      </>
                                    )}
                                  </DropdownMenuItem>
                                </DropdownMenuGroup>
                              </DropdownMenuContent>
                            </DropdownMenu>
                          )}
                        </TableCell>
                      )}
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
            </div>
          ) : (
            <Empty className="border">
              <EmptyHeader>
                <EmptyTitle>No members</EmptyTitle>
              </EmptyHeader>
            </Empty>
          )}
          {canManage && pendingInvitations.length > 0 && (
            <section className="flex min-w-0 flex-col gap-2">
              <h2 className="text-sm font-medium">Pending invitations</h2>
              <div className="min-w-0 overflow-x-auto rounded-xl border bg-card">
              <Table aria-label="Pending invitations" className="table-fixed">
                <TableBody>
                  {pendingInvitations.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell className="min-w-0 w-full whitespace-normal">
                        <span className="block min-w-0" title={item.invitedEmail}>{item.invitedEmail.includes("@") ? <>{item.invitedEmail.slice(0, item.invitedEmail.lastIndexOf("@"))}<wbr />@{item.invitedEmail.slice(item.invitedEmail.lastIndexOf("@") + 1)}</> : item.invitedEmail}</span>
                        <span className="block text-muted-foreground" title={new Date(item.expiresAt).toLocaleString()}>
                          Expires {formatRelativeTime(item.expiresAt) || new Date(item.expiresAt).toLocaleString()}
                        </span>
                      </TableCell>
                      <TableCell>{roleLabels[item.role as keyof typeof roleLabels] ?? item.role}</TableCell>
                      <TableCell className="text-right">
                        {(isOwner || item.role === "member") && (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={!!busy}
                            onClick={() => setInviteToRevoke(item)}
                          >
                            Revoke
                          </Button>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              </div>
            </section>
          )}
        </CardContent>
      </Card>
      {isOwner && (
        <>
          <Card>
            <CardHeader>
              <CardTitle>Delete namespace</CardTitle>
              <CardDescription>
                Permanently remove all resources and memberships in this namespace.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Button variant="destructive" disabled={!!busy} onClick={() => setDeleteOpen(true)}>
                <Trash aria-hidden="true" data-icon="inline-start" />
                Delete namespace
              </Button>
            </CardContent>
          </Card>
          <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete {savedName || namespace}?</AlertDialogTitle>
                <AlertDialogDescription>
                  This permanently deletes the namespace and its resources.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel disabled={busy === "delete"}>Cancel</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  disabled={busy === "delete"}
                  onClick={(event) => {
                    event.preventDefault();
                    void deleteNamespace();
                  }}
                >
                  {busy === "delete" ? "Deleting…" : "Delete namespace"}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}

      <AlertDialog
        open={Boolean(roleChange)}
        onOpenChange={(open) => {
          if (!open && !busy) setRoleChange(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Change namespace role?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              {roleChange && (
                <>
                  {roleChange.member.email} will change from{" "}
                  {memberRoles[roleChange.member.role as keyof typeof memberRoles]} to{" "}
                  {memberRoles[roleChange.role]} in {savedName || namespace}.
                </>
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="default"
              disabled={!!busy}
              onClick={() => {
                if (roleChange) void changeRole(roleChange.member, roleChange.role);
              }}
            >
              Change role
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={Boolean(inviteToRevoke)}
        onOpenChange={(open) => {
          if (!open && !busy) setInviteToRevoke(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Revoke invitation?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              {inviteToRevoke?.invitedEmail} can no longer use this invitation to join{" "}
              {savedName || namespace}.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!!busy}
              onClick={() => {
                if (inviteToRevoke) void revoke(inviteToRevoke.id);
              }}
            >
              Revoke invitation
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={!!removeTarget}
        onOpenChange={(open) => {
          if (!open && !busy) setRemoveTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {removeTarget?.userId === userId ? "Leave namespace?" : "Remove member?"}
            </AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              {removeTarget?.userId === userId ? "You" : removeTarget?.email} will lose access to{" "}
              {savedName || namespace}.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!!busy}
              onClick={(event) => {
                event.preventDefault();
                if (removeTarget) void removeMember(removeTarget);
              }}
            >
              {removeTarget?.userId === userId ? "Leave namespace" : "Remove member"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={Boolean(transferTarget)}
        onOpenChange={(open) => {
          if (!open && busy === "") setTransferTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Transfer namespace ownership?</AlertDialogTitle>
            <AlertDialogDescription>
              {transferTarget?.displayName || transferTarget?.email} will become the owner. You will lose
              owner-only controls.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy !== ""}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              disabled={busy !== ""}
              onClick={(event) => {
                event.preventDefault();
                void transferOwnership();
              }}
            >
              {busy.startsWith("transfer:") ? "Transferring…" : "Transfer ownership"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
