"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { GithubMark } from "@/components/icons/github-mark";
import { UserCircle, ArrowRight, Trash, Copy } from "@phosphor-icons/react";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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
import { toast } from "@/components/ui/toast";
import type { UserIdentity } from "@/lib/session";

async function responseError(response: Response) {
  const body = await response.text();
  if (!body) return `Could not delete account (${response.status})`;
  try {
    const parsed = JSON.parse(body) as { error?: unknown; message?: unknown; detail?: unknown };
    for (const value of [parsed.error, parsed.message, parsed.detail])
      if (typeof value === "string" && value.trim()) return value;
  } catch {}
  return body;
}

export function AccountSettings({ identity }: { identity: UserIdentity }) {
  const router = useRouter();
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [confirmation, setConfirmation] = useState("");
  const [busy, setBusy] = useState(false);
  const isAdmin = identity.role === "admin" || identity.roles?.includes("admin");
  const linked = identity.externalIdentities ?? [];

  async function deleteAccount() {
    setBusy(true);
    try {
      const response = await fetch("/api/auth/me", { method: "DELETE" });
      if (!response.ok) throw new Error(await responseError(response));
      toast.add({ title: "Account deleted", type: "success" });
      router.replace("/login");
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not delete account",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  const name = identity.user || identity.email;
  const accountId = identity.id;
  return (
    <div className="grid grid-cols-1 gap-5">
      <Card>
        <CardHeader className="flex items-center gap-3">
          <Avatar size="lg">
            <AvatarFallback>{name.slice(0, 1).toUpperCase()}</AvatarFallback>
          </Avatar>
          <div className="grid min-w-0 gap-0.5 wrap-anywhere">
            <CardTitle>{name}</CardTitle>
            {name !== identity.email && <CardDescription>{identity.email}</CardDescription>}
          </div>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-3 border-t pt-3">
            {accountId && (
              <div className="grid gap-1 sm:grid-cols-[9rem_1fr] sm:items-center">
                <dt className="text-muted-foreground">Account ID</dt>
                <dd className="flex min-w-0 items-center gap-2">
                  <code className="wrap-anywhere">{accountId}</code>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label="Copy account ID"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(accountId);
                        toast.add({ title: "Account ID copied", type: "success" });
                      } catch {
                        toast.add({ title: "Select and copy the account ID manually", type: "error" });
                      }
                    }}
                  >
                    <Copy aria-hidden="true" />
                  </Button>
                </dd>
              </div>
            )}
            {identity.authMode && (
              <div className="grid gap-1 sm:grid-cols-[9rem_1fr]">
                <dt className="text-muted-foreground">Session type</dt>
                <dd>{identity.authMode === "bearer-token" ? "Bearer token" : identity.authMode}</dd>
              </div>
            )}
          </dl>
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle>Connected accounts</CardTitle>
          <Button size="sm" variant="outline" nativeButton={false} render={<Link href="/tokens" />}>
            Tokens &amp; sessions
            <ArrowRight data-icon="inline-end" aria-hidden="true" />
          </Button>
        </CardHeader>
        <CardContent className="grid gap-3">
          {linked.length ? (
            linked.map((item, index) => {
              const github = item.provider.toLowerCase() === "github";
              const Icon = github ? GithubMark : UserCircle;
              return (
                <div
                  key={`${item.provider}:${item.login ?? index}`}
                  className="flex flex-wrap items-center gap-2"
                >
                  <Icon className="size-5" aria-hidden="true" />
                  <span className="font-medium">{github ? "GitHub" : item.provider}</span>
                  {item.login && (
                    <span className="wrap-anywhere text-muted-foreground">
                      {github ? `@${item.login}` : item.login}
                    </span>
                  )}
                </div>
              );
            })
          ) : (
            <Empty className="py-3">
              <EmptyTitle>No accounts linked</EmptyTitle>
            </Empty>
          )}
        </CardContent>
      </Card>
      {!isAdmin && (
        <Card>
          <CardContent className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="grid gap-1">
              <CardTitle>Delete account</CardTitle>
              <CardDescription>
                Permanently remove your account, tokens, linked identities, and namespaces where you are the
                only member.
              </CardDescription>
            </div>
            <Button
              variant="destructive"
              onClick={() => {
                setConfirmation("");
                setDeleteOpen(true);
              }}
            >
              <Trash data-icon="inline-start" aria-hidden="true" />
              Delete account
            </Button>
          </CardContent>
          <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
            <AlertDialogContent className="sm:max-w-md">
              <AlertDialogHeader>
                <AlertDialogTitle>Delete your account?</AlertDialogTitle>
                <AlertDialogDescription>
                  This cannot be undone. Transfer shared namespace ownership and finish active tasks first.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="delete-account-confirm">Type DELETE to confirm</FieldLabel>
                  <Input
                    id="delete-account-confirm"
                    value={confirmation}
                    onChange={(event) => setConfirmation(event.target.value)}
                    autoComplete="off"
                  />
                </Field>
              </FieldGroup>
              <AlertDialogFooter>
                <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  disabled={busy || confirmation !== "DELETE"}
                  onClick={(event) => {
                    event.preventDefault();
                    void deleteAccount();
                  }}
                >
                  {busy ? "Deleting…" : "Delete account"}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </Card>
      )}
    </div>
  );
}
