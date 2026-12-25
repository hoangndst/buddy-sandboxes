"use client";

import { useState, type ReactNode } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import {
  Copy,
  Cube,
  DotsThree,
  FolderSimple,
  Pause,
  Play,
  TerminalWindow,
  Trash,
} from "@phosphor-icons/react";
import { StatusBadge } from "@/components/status-badge";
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
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SandboxLogs } from "@/app/(console)/sandboxes/[name]/sandbox-logs";
import { readGatewayError } from "@/lib/gateway-error";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { toast } from "@/components/ui/toast";

const sandboxTabs = ["overview", "runtime", "workspace", "sessions", "configuration"] as const;

function shortImage(image?: string) {
  if (!image) return undefined;
  const last = image.split("/").pop() || image;
  return last.replace(/^buddy-sandboxes-/, "");
}

export function SandboxDetail({
  name,
  namespace,
  image,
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
  namespace?: string;
  image?: string;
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
  const [busy, setBusy] = useState(false);
  const [suspendOpen, setSuspendOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const tab = sandboxTabs.find((value) => value === searchParams.get("tab")) ?? "overview";
  const router = useRouter();

  function changeTab(value: string) {
    if (!sandboxTabs.some((t) => t === value)) return;
    const params = new URLSearchParams(searchParams.toString());
    if (value === "overview") params.delete("tab");
    else params.set("tab", value);
    const query = params.toString();
    window.history.pushState(null, "", query ? `${pathname}?${query}` : pathname);
  }

  async function copyName() {
    try {
      await navigator.clipboard.writeText(name);
      toast.add({ title: "Copied sandbox name", type: "success" });
    } catch {
      toast.add({ title: "Could not copy sandbox name", type: "error" });
    }
  }

  async function action(kind: "suspend" | "resume" | "delete") {
    setBusy(true);
    try {
      const response = await fetch(
        `/api/gateway/sandboxes/${encodeURIComponent(name)}${kind === "delete" ? "" : `/${kind}`}`,
        { method: kind === "delete" ? "DELETE" : "POST" },
      );
      if (!response.ok) {
        throw new Error(await readGatewayError(response));
      }
      if (kind === "delete") {
        toast.add({ title: "Sandbox deleted", type: "success" });
        router.replace("/sandboxes");
      } else {
        toast.add({ title: `Sandbox ${kind} requested`, type: "success" });
        router.refresh();
      }
    } catch (error) {
      toast.add({
        title: `Could not ${kind} sandbox`,
        description: error instanceof Error ? error.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  const displayStatus = sandboxDisplayStatus({ phase, suspensionPhase, suspend });
  const suspended = suspensionPhase?.toLowerCase() === "suspended" || phase?.toLowerCase() === "suspended";
  const suspending = Boolean(suspend && !suspended);
  const resuming = [suspensionPhase, phase].some((v) => ["resuming", "waking"].includes(v?.toLowerCase() ?? ""));
  const running = phase?.toLowerCase() === "running" && !suspended && !suspending;
  const imageLabel = shortImage(image);
  const subtitleParts = [
    { icon: Cube, label: "Image", value: imageLabel },
    { icon: FolderSimple, label: "Namespace", value: namespace },
  ].filter((part): part is { icon: typeof Cube; label: string; value: string } => Boolean(part.value));

  return (
    <div className="flex flex-col gap-6">
      <header className="flex flex-col justify-between gap-4 lg:flex-row lg:items-start">
        <div className="flex min-w-0 flex-col gap-1.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h1 className="max-w-full wrap-anywhere font-mono text-xl font-medium tracking-tight sm:text-2xl" title={name}>
              {name}
            </h1>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label="Copy sandbox name"
              onClick={() => void copyName()}
            >
              <Copy aria-hidden="true" />
            </Button>
            <StatusBadge status={displayStatus} />
          </div>
          <dl className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs text-muted-foreground">
            {subtitleParts.map((part) => (
              <div key={part.label} className="flex min-w-0 items-center gap-1.5">
                <dt className="flex shrink-0 items-center">
                  <part.icon className="size-3.5" aria-hidden="true" />
                  <span className="sr-only">{part.label}</span>
                </dt>
                <dd className="truncate">{part.value}</dd>
              </div>
            ))}
          </dl>
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {suspended ? (
            <Button disabled={busy} onClick={() => void action("resume")}>
              {busy ? <Spinner data-icon="inline-start" /> : <Play data-icon="inline-start" aria-hidden="true" />}
              {busy ? "Waking…" : "Wake"}
            </Button>
          ) : suspending ? (
            <Button variant="outline" disabled>
              <Spinner data-icon="inline-start" />
              Suspending…
            </Button>
          ) : resuming ? (
            <Button variant="outline" disabled>
              <Spinner data-icon="inline-start" />
              Waking…
            </Button>
          ) : (
            <Button
              nativeButton={false}
              render={<Link href={`/sandboxes/${encodeURIComponent(name)}/terminal`} />}
            >
              <TerminalWindow data-icon="inline-start" aria-hidden="true" />
              Terminal
            </Button>
          )}

          {(suspended || suspending) && (
            <Button
              variant="outline"
              disabled
              title={suspended ? "Resume the sandbox before opening a terminal." : "Sandbox is suspending."}
            >
              <TerminalWindow data-icon="inline-start" aria-hidden="true" />
              Terminal
            </Button>
          )}

          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label="More sandbox actions"
                  disabled={busy}
                />
              }
            >
              <DotsThree weight="bold" aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuGroup>
                <DropdownMenuItem onClick={() => void copyName()}>
                  <Copy aria-hidden="true" />
                  Copy name
                </DropdownMenuItem>
                {!suspended && !suspending && !resuming && (
                  <DropdownMenuItem
                    disabled={!canSuspend || !running}
                    onClick={() => setSuspendOpen(true)}
                  >
                    <Pause aria-hidden="true" />
                    {canSuspend ? "Suspend" : "Suspend (needs persistent workspace)"}
                  </DropdownMenuItem>
                )}
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem
                  variant="destructive"
                  onClick={() => setDeleteOpen(true)}
                >
                  <Trash aria-hidden="true" />
                  Delete
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>

      <AlertDialog
        open={suspendOpen}
        onOpenChange={(open) => {
          if (!open && !busy) setSuspendOpen(false);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Suspend {name}?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              Suspending the sandbox can interrupt running processes.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="default"
              disabled={busy}
              onClick={() => {
                setSuspendOpen(false);
                void action("suspend");
              }}
            >
              Suspend sandbox
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Delete {name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This permanently deletes the sandbox and its workspace.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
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

      <Tabs value={tab} onValueChange={changeTab}>
        <TabsList variant="line" className="no-scrollbar w-full max-w-full justify-start overflow-x-auto">
          <TabsTrigger className="flex-none shrink-0" value="overview">Overview</TabsTrigger>
          <TabsTrigger className="flex-none shrink-0" value="runtime">Runtime</TabsTrigger>
          <TabsTrigger className="flex-none shrink-0" value="workspace">Workspace</TabsTrigger>
          <TabsTrigger className="flex-none shrink-0" value="sessions">Sessions</TabsTrigger>
          <TabsTrigger aria-label="Configuration" className="flex-none shrink-0" value="configuration"><span aria-hidden="true" className="sm:hidden">Config</span><span aria-hidden="true" className="hidden sm:inline">Configuration</span></TabsTrigger>
        </TabsList>
        <TabsContent value="overview" className="pt-5">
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
      </Tabs>
    </div>
  );
}
