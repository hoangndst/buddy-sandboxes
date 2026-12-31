"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Card, CardContent } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { toast } from "@/components/ui/toast";
import { LocalTime } from "@/components/local-time";
import { readGatewayError } from "@/lib/gateway-error";
import { invalidatePendingGetsForNamespaceChange } from "@/lib/gateway-client";

type Preview = {
  namespace: string;
  namespaceDisplayName?: string;
  invitedEmail: string;
  role: string;
  expiresAt: string;
};

export function AcceptInvitation({
  token,
  preview,
  signedIn,
  error,
}: {
  token: string;
  preview?: Preview;
  signedIn: boolean;
  error?: string;
}) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [accepted, setAccepted] = useState(false);
  const returnTo = `/invitations/accept?token=${encodeURIComponent(token)}`;

  useEffect(() => {
    if (error) toast.add({ title: "Invitation unavailable", description: error, type: "error" });
  }, [error]);

  async function accept() {
    setBusy(true);
    try {
      const response = await fetch("/api/auth/invitations/accept", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ token }),
      });
      if (!response.ok)
        throw new Error(await readGatewayError(response));
      const result = (await response.json()) as { namespace: string; switched?: boolean };
      setAccepted(true);
      if (!result.switched) {
        const switched = await fetch("/api/auth/namespace", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ namespace: result.namespace }),
        });
        if (!switched.ok) {
          toast.add({
            title: "Namespace joined",
            description: "Select it from the namespace menu.",
            type: "info",
          });
          return;
        }
      }
      invalidatePendingGetsForNamespaceChange();
      toast.add({ title: "Namespace joined", type: "success" });
      router.replace("/");
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not accept invitation",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto grid min-h-svh w-full max-w-md content-center gap-5 px-4 py-10">
      <header className="grid gap-3">
        <Breadcrumb>
          <BreadcrumbList>
            <BreadcrumbItem>
              <BreadcrumbLink render={<Link href="/" />}>Buddy Sandboxes</BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage>Invitation</BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>
        <h1 className="wrap-anywhere text-2xl font-medium tracking-tight">
          {accepted
            ? "Invitation accepted"
            : preview
              ? `Join ${preview.namespaceDisplayName || preview.namespace}`
              : "Invitation unavailable"}
        </h1>
      </header>
      <Card>
        <CardContent className="grid gap-5">
          {preview ? (
            <dl className="grid gap-3">
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <dt className="text-sm text-muted-foreground">Role</dt>
                <dd className="text-sm font-medium capitalize">{preview.role}</dd>
              </div>
              <Separator />
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <dt className="text-sm text-muted-foreground">Invited email</dt>
                <dd className="wrap-anywhere text-sm font-medium">{preview.invitedEmail}</dd>
              </div>
              <Separator />
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <dt className="text-sm text-muted-foreground">Expires</dt>
                <dd className="text-sm"><LocalTime value={preview.expiresAt} /></dd>
              </div>
            </dl>
          ) : (
            <p className="text-sm text-muted-foreground">This invitation is invalid or has expired.</p>
          )}
          {!accepted && preview && !signedIn && (
            <div className="grid gap-3">
              <p className="text-sm text-muted-foreground">
                Sign in with the invited email address to continue.
              </p>
              <Button
                nativeButton={false}
                render={<Link href={`/login?returnTo=${encodeURIComponent(returnTo)}`} />}
              >
                Sign in to accept
              </Button>
            </div>
          )}
          {!accepted && preview && signedIn && (
            <Button onClick={() => void accept()} disabled={busy}>
              {busy ? "Joining namespace…" : "Accept invitation"}
            </Button>
          )}
          {accepted && (
            <Button nativeButton={false} render={<Link href="/" />}>
              Go to overview
            </Button>
          )}
        </CardContent>
      </Card>
    </main>
  );
}
