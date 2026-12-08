"use client";

import { useState, type ReactNode } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { TerminalWindow, WarningCircle } from "@phosphor-icons/react";
import { Alert, AlertDescription } from "@/components/ui/alert";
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
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SandboxLogs } from "@/app/sandboxes/[name]/sandbox-logs";
import { readGatewayError } from "@/lib/gateway-error";

const sandboxTabs = ["overview", "runtime", "workspace", "sessions", "configuration"] as const;

export function SandboxDetail({
  name,
  phase,
  suspend,
  suspensionPhase,
  canSuspend,
  logsUrl,
  overview,
  workspace,
  sessions,
  configuration,
}: {
  name: string;
  phase?: string;
  suspend?: boolean;
  suspensionPhase?: string;
  canSuspend: boolean;
  logsUrl: string;
  overview: ReactNode;
  workspace: ReactNode;
  sessions: ReactNode;
  configuration: ReactNode;
}) {
  const [actionStatus, setActionStatus] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const tab = sandboxTabs.find((value) => value === searchParams.get("tab")) ?? "overview";
  const router = useRouter();

  function changeTab(value: string) {
    if (!sandboxTabs.some((tab) => tab === value)) return;
    const params = new URLSearchParams(searchParams.toString());
    if (value === "overview") params.delete("tab");
    else params.set("tab", value);
    const query = params.toString();
    window.history.pushState(null, "", query ? `${pathname}?${query}` : pathname);
  }

  async function action(kind: "suspend" | "resume" | "delete") {
    setBusy(true);
    setActionStatus("");
    setActionError("");
    try {
      const response = await fetch(
        `/api/gateway/sandboxes/${encodeURIComponent(name)}${kind === "delete" ? "" : `/${kind}`}`,
        { method: kind === "delete" ? "DELETE" : "POST" },
      );
      if (!response.ok) {
        throw new Error(await readGatewayError(response));
      }
      if (kind === "delete") {
        router.replace("/sandboxes");
      } else {
        setActionStatus(`Sandbox ${kind} requested.`);
        router.refresh();
      }
    } catch (error) {
      setActionError(error instanceof Error ? error.message : "Request failed");
    } finally {
      setBusy(false);
    }
  }

  const suspended = suspensionPhase?.toLowerCase() === "suspended";
  const suspending = suspend && !suspended;
  const resuming = suspensionPhase?.toLowerCase() === "resuming";

  return (
    <Tabs value={tab} onValueChange={changeTab}>
      <TabsList className="w-full justify-start overflow-x-auto">
        <TabsTrigger value="overview">Overview</TabsTrigger>
        <TabsTrigger value="runtime">Runtime</TabsTrigger>
        <TabsTrigger value="workspace">Workspace</TabsTrigger>
        <TabsTrigger value="sessions">Sessions</TabsTrigger>
        <TabsTrigger value="configuration">Configuration</TabsTrigger>
      </TabsList>
      <TabsContent value="overview" className="grid gap-6 pt-5">
        <Card>
          <CardHeader>
            <CardTitle>Sandbox operations</CardTitle>
            <CardDescription>Manage its lifecycle or open an interactive terminal.</CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3">
            <div className="flex flex-wrap gap-2">
              {suspended ? (
                <Button disabled={busy} onClick={() => void action("resume")}>
                  Resume
                </Button>
              ) : suspending ? (
                <Button variant="outline" disabled>
                  Suspending…
                </Button>
              ) : resuming ? (
                <Button variant="outline" disabled>
                  Resuming…
                </Button>
              ) : (
                <Button
                  variant="outline"
                  disabled={busy || !canSuspend || phase?.toLowerCase() !== "running"}
                  onClick={() => void action("suspend")}
                >
                  Suspend
                </Button>
              )}
              <Button
                nativeButton={false}
                variant="outline"
                render={<Link href={`/sandboxes/${encodeURIComponent(name)}/terminal`} />}
              >
                <TerminalWindow data-icon="inline-start" aria-hidden="true" />
                Terminal
              </Button>
              <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
                <AlertDialogTrigger render={<Button variant="destructive" disabled={busy} />}>
                  Delete
                </AlertDialogTrigger>
                <AlertDialogContent>
                  <AlertDialogHeader>
                    <AlertDialogTitle>Delete {name}?</AlertDialogTitle>
                    <AlertDialogDescription>
                      This permanently deletes the sandbox and its workspace.
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>Cancel</AlertDialogCancel>
                    <AlertDialogAction
                      onClick={() => {
                        setDeleteOpen(false);
                        void action("delete");
                      }}
                    >
                      Delete sandbox
                    </AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            </div>
            {!canSuspend && !suspended && !suspending && !resuming && (
              <p className="text-xs text-muted-foreground">
                Suspension requires a writable persistent PVC workspace.
              </p>
            )}
            {actionError && (
              <Alert variant="destructive">
                <WarningCircle aria-hidden="true" />
                <AlertDescription>{actionError}</AlertDescription>
              </Alert>
            )}
          </CardContent>
        </Card>
        {overview}
      </TabsContent>
      <TabsContent value="runtime" className="pt-5">
        <SandboxLogs name={name} logsUrl={logsUrl} active={tab === "runtime"} />
      </TabsContent>
      <TabsContent value="workspace" className="pt-5">
        {workspace}
      </TabsContent>
      <TabsContent value="sessions" className="grid gap-6 pt-5">
        {sessions}
      </TabsContent>
      <TabsContent value="configuration" className="pt-5">
        {configuration}
      </TabsContent>
      {actionStatus && (
        <p role="status" className="sr-only">
          {actionStatus}
        </p>
      )}
    </Tabs>
  );
}
