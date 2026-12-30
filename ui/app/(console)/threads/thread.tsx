"use client";
import { useEffect, useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { FolderOpenIcon, PlusIcon } from "@phosphor-icons/react";
import { ThreadChat } from "@/components/thread-chat";
import { ThreadComputePill } from "@/components/thread-compute-pill";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { Button } from "@/components/ui/button";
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
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogHeader,
  DialogTrigger,
  DialogFooter,
} from "@/components/ui/dialog";
import { Separator } from "@/components/ui/separator";
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from "@/components/ui/resizable";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { isActiveStatus } from "@/lib/status";
import { ThreadState, type Thread } from "./thread-state";
import { WorkspaceExplorer } from "./workspace-explorer";

function subscribeDesktopMedia(callback: () => void) {
  const media = window.matchMedia("(min-width: 1024px)");
  media.addEventListener("change", callback);
  return () => media.removeEventListener("change", callback);
}

function getDesktopSnapshot() {
  return window.matchMedia("(min-width: 1024px)").matches;
}

function getServerDesktopSnapshot() {
  return true;
}

export { ThreadState, type Thread };
type Turn = {
  taskId: string;
  executionId?: string;
  executionStatus?: string;
  status: string;
  prompt: string;
  response?: string;
  completedAt?: string;
};
export type ThreadData = { thread: Thread; turns: Turn[] };
async function request(path: string, method: string, body?: object, idempotencyKey?: string) {
  const res = await fetch("/api/gateway/" + path, {
    method,
    headers: {
      ...(body ? { "content-type": "application/json" } : {}),
      ...(idempotencyKey ? { "idempotency-key": idempotencyKey } : {}),
    },
    ...(body ? { body: JSON.stringify(body) } : {}),
  });
  if (!res.ok) throw new Error(await readGatewayError(res));
  if (res.status === 204) return null;
  const text = await res.text();
  return text ? JSON.parse(text) : null;
}
function post(path: string, body: object, idempotencyKey?: string) {
  return request(path, "POST", body, idempotencyKey);
}
export function NewThread({ agentId }: { agentId: string }) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  return (
    <Dialog>
      <DialogTrigger render={<Button />}><PlusIcon data-icon="inline-start" aria-hidden="true" />New thread</DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New thread</DialogTitle>
        </DialogHeader>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            try {
              const t = await post("threads", {
                agentId,
                title: new FormData(e.currentTarget).get("title"),
              });
              router.push("/threads/" + encodeURIComponent(t.id));
            } catch (error) {
              toast.add({
                title: "Could not create thread",
                description: String(error),
                type: "error",
              });
              setBusy(false);
            }
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="title">Title</FieldLabel>
              <Input required name="title" id="title" maxLength={120} />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button type="submit" disabled={busy}>
              Create thread
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
export function Transcript({
  thread,
  turns,
  agentHarnessId,
}: ThreadData & { agentHarnessId?: string }) {
  const router = useRouter();
  const [busyAction, setBusyAction] = useState<"archive" | "delete" | null>(
    null,
  );
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [filesOpen, setFilesOpen] = useState(false);
  const isDesktop = useSyncExternalStore(
    subscribeDesktopMedia,
    getDesktopSnapshot,
    getServerDesktopSnapshot,
  );
  const archived = thread.status === "archived";
  const running = turns.some(
    (turn) => !turn.completedAt && isActiveStatus(turn.status),
  );
  const warmActive =
    !archived &&
    ["waking", "running_turn", "idle_warm", "suspending"].includes(
      (thread.warmState ?? "").toLowerCase(),
    );
  useEffect(() => {
    if (!running && !warmActive) return;
    const timer = setInterval(() => router.refresh(), running ? 3000 : 30000);
    return () => clearInterval(timer);
  }, [running, warmActive, router]);
  const title = thread.title?.trim() || "Untitled thread";
  const sandboxName =
    thread.warmSandboxName?.trim() || thread.workspaceName?.trim() || "";
  const workspaceLabel = thread.workspaceName?.trim() || "workspace";
  const chat = (
    <ThreadChat
      threadId={thread.id}
      agentName={thread.agentName}
      archived={thread.status === "archived"}
      turns={turns}
      headerActions={
        <Button
          type="button"
          variant={filesOpen ? "secondary" : "outline"}
          size="sm"
          className="shrink-0"
          aria-label="Workspace files"
          aria-pressed={filesOpen}
          onClick={() => setFilesOpen((open) => !open)}
        >
          <FolderOpenIcon data-icon="inline-start" aria-hidden="true" />
          <span className="hidden sm:inline">Files</span>
        </Button>
      }
      header={
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          {agentHarnessId ? (
            <span className="inline-flex shrink-0 items-center">
              <HarnessIcon id={agentHarnessId} />
            </span>
          ) : (
            <Avatar>
              <AvatarImage src="/buddy-favicon-180.png" alt="" />
              <AvatarFallback>
                {(thread.agentName || "Assistant").slice(0, 1)}
              </AvatarFallback>
            </Avatar>
          )}
          <h1 className="min-w-0 max-w-full wrap-anywhere text-base font-semibold" title={title}>
            {title}
          </h1>
          <ThreadComputePill
            warmState={thread.warmState}
            idleExpiresAt={thread.idleExpiresAt}
            workspaceName={thread.workspaceName}
          />
        </div>
      }
      details={
        <div className="flex min-w-0 flex-col gap-4">
          <dl className="flex flex-col gap-3 text-sm">
            <div className="flex items-start justify-between gap-3">
              <dt className="shrink-0 text-muted-foreground">Status</dt>
              <dd>
                <ThreadState thread={thread} />
              </dd>
            </div>
            {[
              ["Title", title],
              ["Agent", thread.agentName],
              ["Workspace", thread.workspaceName],
              ["Namespace", thread.namespace],
              [
                "Updated",
                thread.updatedAt
                  ? new Date(thread.updatedAt).toLocaleString()
                  : undefined,
              ],
              ["Thread ID", thread.id],
            ]
              .filter(([, v]) => v)
              .map(([label, value]) => (
                <div
                  key={label}
                  className="flex items-start justify-between gap-3"
                >
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere text-right">{value}</dd>
                </div>
              ))}
          </dl>
          {thread.agentId && (
            <Button
              variant="outline"
              nativeButton={false}
              render={
                <Link href={"/agents/" + encodeURIComponent(thread.agentId)} />
              }
            >
              View agent
            </Button>
          )}
          <Separator />
          <div className="flex flex-col gap-2">
            <Button
              variant="outline"
              disabled={busyAction !== null}
              onClick={async () => {
                setBusyAction("archive");
                try {
                  await request(
                    "threads/" + encodeURIComponent(thread.id),
                    "PATCH",
                    { status: archived ? "active" : "archived" },
                  );
                  toast.add({
                    title: archived ? "Thread restored" : "Thread archived",
                    type: "success",
                  });
                  router.refresh();
                } catch (error) {
                  toast.add({
                    title: archived
                      ? "Could not restore thread"
                      : "Could not archive thread",
                    description: String(error),
                    type: "error",
                  });
                } finally {
                  setBusyAction(null);
                }
              }}
            >
              {archived ? "Restore thread" : "Archive thread"}
            </Button>
            <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
              <AlertDialogTrigger
                render={
                  <Button variant="destructive-outline" disabled={busyAction !== null} />
                }
              >
                Delete thread
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Delete thread?</AlertDialogTitle>
                  <AlertDialogDescription>
                    This permanently removes “{title}” and its conversation
                    history.
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel disabled={busyAction === "delete"}>
                    Cancel
                  </AlertDialogCancel>
                  <AlertDialogAction
                    variant="destructive"
                    disabled={busyAction === "delete"}
                    onClick={async () => {
                      setBusyAction("delete");
                      try {
                        await request(
                          "threads/" + encodeURIComponent(thread.id),
                          "DELETE",
                        );
                        setDeleteOpen(false);
                        toast.add({ title: "Thread deleted", type: "success" });
                        router.push("/threads");
                        router.refresh();
                      } catch (error) {
                        toast.add({
                          title: "Could not delete thread",
                          description: String(error),
                          type: "error",
                        });
                        setBusyAction(null);
                      }
                    }}
                  >
                    Delete
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
        </div>
      }
    />
  );

  return (
    <>
      <ResizablePanelGroup orientation="horizontal" className="h-full min-h-0 flex-1">
        <ResizablePanel id="thread-chat" minSize="35%">
          <div className={filesOpen && isDesktop ? "h-full min-h-0 min-w-0 pr-4" : "h-full min-h-0 min-w-0"}>
            {chat}
          </div>
        </ResizablePanel>
        {filesOpen && isDesktop && (
          <>
            <ResizableHandle />
            <ResizablePanel id="workspace-explorer" defaultSize="42%" minSize="22%">
              <WorkspaceExplorer
                key={`${thread.id}:${sandboxName}`}
                sandboxName={sandboxName}
                warmState={thread.warmState}
                workspaceLabel={workspaceLabel}
                onClose={() => setFilesOpen(false)}
              />
            </ResizablePanel>
          </>
        )}
      </ResizablePanelGroup>
      {!isDesktop && (
        <Sheet open={filesOpen} onOpenChange={setFilesOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            className="inset-0 w-full max-w-none rounded-none border-0 p-0 sm:max-w-none data-[side=bottom]:inset-0 data-[side=bottom]:h-dvh data-[side=bottom]:border-t-0"
          >
            <SheetTitle className="sr-only">Workspace files</SheetTitle>
            <WorkspaceExplorer
              key={`${thread.id}:${sandboxName}:mobile`}
              sandboxName={sandboxName}
              warmState={thread.warmState}
              workspaceLabel={workspaceLabel}
              mobile
              onClose={() => setFilesOpen(false)}
            />
          </SheetContent>
        </Sheet>
      )}
    </>
  );
}
