"use client";
import { useCallback, useRef, useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { FolderOpenIcon, PencilSimpleIcon } from "@phosphor-icons/react";
import { ThreadChat } from "@/components/thread-chat";
import { ThreadComputePill } from "@/components/thread-compute-pill";
import { Buddy } from "@/components/buddy";
import { LocalTime } from "@/components/local-time";
import { markThreadListStale, threadTitle, withRename } from "@/lib/thread-list";
import { useVisiblePoll } from "@/hooks/use-visible-poll";
import { forgetPendingGets, gatewayClientFetch } from "@/lib/gateway-client";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { Button } from "@/components/ui/button";
import { LoadError } from "@/components/load-error";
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
import { Separator } from "@/components/ui/separator";
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from "@/components/ui/resizable";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { isActiveStatus } from "@/lib/status";
import { RenameThreadDialog, useThreadRenames } from "./rename-thread";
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
async function request(path: string, method: string, body?: object) {
  const res = await fetch("/api/gateway/" + path, {
    method,
    headers: body ? { "content-type": "application/json" } : undefined,
    ...(body ? { body: JSON.stringify(body) } : {}),
  });
  if (!res.ok) throw new Error(await readGatewayError(res));
  if (res.status === 204) return null;
  const text = await res.text();
  return text ? JSON.parse(text) : null;
}
const reloadRetries = [500, 1_500];
const unloadedTitles = { sent: "Message sent, but it could not be loaded", changed: "Could not load the latest thread state" };
type Change = keyof typeof unloadedTitles;
export function Transcript({
  thread: initialThread,
  turns: initialTurns,
  agentHarnessId,
}: ThreadData & { agentHarnessId?: string }) {
  const router = useRouter();
  const [polled, setPolled] = useState<{ source: Thread; data: ThreadData }>();
  const { thread: loaded, turns } = polled?.source === initialThread ? polled.data : { thread: initialThread, turns: initialTurns };
  const thread = withRename(loaded, useThreadRenames());
  const [renaming, setRenaming] = useState(false);
  const latest = useRef(0);
  const threadId = initialThread.id;

  // Set when a saved change could not be read back. Polling continues until a read succeeds.
  const [unloaded, setUnloaded] = useState<Change>();
  // Rereads only this thread. A full page refresh would also reload the agent and the identity.
  const refresh = useCallback(async () => {
    const ticket = ++latest.current;
    try {
      const response = await gatewayClientFetch(`/api/gateway/threads/${encodeURIComponent(threadId)}`, { cache: "no-store" });
      if ([401, 403, 404].includes(response.status)) {
        router.refresh();
        return true;
      }
      if (!response.ok) return false;
      const data = (await response.json()) as ThreadData;
      if (ticket === latest.current) {
        setPolled({ source: initialThread, data: { thread: data.thread, turns: data.turns ?? [] } });
        setUnloaded(undefined);
      }
      return true;
    } catch {
      // Keep the last known state until the next read.
      return false;
    }
  }, [initialThread, router, threadId]);
  // After a change, a read that started earlier must not answer for it.
  const reload = useCallback(async (change: Change = "changed") => {
    markThreadListStale();
    forgetPendingGets();
    if (await refresh()) return;
    for (const delay of reloadRetries) {
      await new Promise((resolve) => setTimeout(resolve, delay));
      if (await refresh()) return;
    }
    setUnloaded((current) => (current === "sent" ? current : change));
  }, [refresh]);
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
  const liveTurn = turns.find((turn) => !turn.completedAt && isActiveStatus(turn.status));
  // A live event stream reports when its turn ends, so polling is only a safety net then.
  const streamed = Boolean(liveTurn?.executionId) && !liveTurn?.status.toLowerCase().includes("detached");
  useVisiblePoll(refresh, unloaded ? 5_000 : running ? (streamed ? 10_000 : 3_000) : warmActive ? 30_000 : null);
  const title = threadTitle(thread.title);
  const sandboxName =
    thread.warmSandboxName?.trim() || thread.workspaceName?.trim() || "";
  const workspaceLabel = thread.workspaceName?.trim() || "workspace";
  const chat = (
    <ThreadChat
      threadId={thread.id}
      agentName={thread.agentName}
      archived={thread.status === "archived"}
      turns={turns}
      onRefresh={reload}
      unloaded={unloaded}
      notice={unloaded && <LoadError title={unloadedTitles[unloaded]} message="Retrying in the background." onRetry={() => void refresh()} />}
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
            <Buddy mood={running ? "working" : "idle"} crop="head" className="size-7" />
          )}
          <div className="flex min-w-0 max-w-full items-center gap-1 max-sm:flex-1 max-sm:basis-0">
            <h1 className="min-w-0 truncate text-sm font-semibold sm:wrap-anywhere sm:whitespace-normal" title={title}>
              {title}
            </h1>
            <Button type="button" variant="ghost" size="icon-xs" className="shrink-0 text-muted-foreground" aria-label="Rename thread" title="Rename thread" onClick={() => setRenaming(true)}>
              <PencilSimpleIcon aria-hidden="true" />
            </Button>
          </div>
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
                <ThreadState thread={thread} quiet />
              </dd>
            </div>
            {([
              ["Title", title],
              ["Agent", thread.agentName],
              ["Workspace", thread.workspaceName],
              ["Namespace", thread.namespace],
              [
                "Updated",
                thread.updatedAt ? <LocalTime key="updated" value={thread.updatedAt} /> : undefined,
              ],
              ["Thread ID", thread.id],
            ] as [string, React.ReactNode][])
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
                  const status = archived ? "active" : "archived";
                  const saved: Thread | null = await request(
                    "threads/" + encodeURIComponent(thread.id),
                    "PATCH",
                    { status },
                  );
                  latest.current++;
                  setPolled({ source: initialThread, data: { thread: { ...loaded, ...saved, status: saved?.status ?? status }, turns } });
                  toast.add({
                    title: archived ? "Thread restored" : "Thread archived",
                    type: "success",
                  });
                  await reload();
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
                  <Button variant="destructive" disabled={busyAction !== null} />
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
          <div className={filesOpen && isDesktop ? "h-full min-h-0 min-w-0 py-4 pr-4 pl-6" : "h-full min-h-0 min-w-0 px-4 py-4 lg:px-6"}>
            {chat}
          </div>
        </ResizablePanel>
        {filesOpen && isDesktop && (
          <>
            <ResizableHandle />
            <ResizablePanel id="workspace-explorer" defaultSize="42%" minSize="22%">
              <div className="h-full min-h-0 py-4 pr-4 lg:pr-6">
              <WorkspaceExplorer
                key={`${thread.id}:${sandboxName}`}
                sandboxName={sandboxName}
                warmState={thread.warmState}
                workspaceLabel={workspaceLabel}
                onClose={() => setFilesOpen(false)}
              />
              </div>
            </ResizablePanel>
          </>
        )}
      </ResizablePanelGroup>
      <RenameThreadDialog thread={thread} open={renaming} onOpenChange={setRenaming} />
      {!isDesktop && (
        <Sheet open={filesOpen} onOpenChange={setFilesOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            className="inset-0 w-full max-w-none border-0 p-0 sm:max-w-none data-[side=bottom]:inset-0 data-[side=bottom]:h-dvh data-[side=bottom]:border-t-0"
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
