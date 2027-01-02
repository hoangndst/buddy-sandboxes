"use client";
import { useCallback, useRef, useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { FolderOpenIcon, InfoIcon, PencilSimpleIcon } from "@phosphor-icons/react";
import { ApprovalsBadge, usePendingApprovalCount } from "@/components/approvals-panel";
import { ThreadSidePanel } from "@/components/thread-side-panel";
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
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from "@/components/ui/resizable";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { applyTaskKeys, threadTaskKeysPath } from "@/lib/replay-prompt";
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
  idempotencyKey?: string;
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
async function withTaskKeys(threadId: string, turns: Turn[]) {
  try {
    const tasks: { id?: string; idempotencyKey?: string }[] = [];
    for (let offset = 0; offset < 500; offset += 100) {
      const response = await gatewayClientFetch(`/api/gateway/${threadTaskKeysPath(threadId, offset)}`, { cache: "no-store" });
      if (!response.ok) return turns;
      const body = (await response.json()) as { tasks?: { id?: string; idempotencyKey?: string }[] | null };
      const rows = body.tasks ?? [];
      tasks.push(...rows);
      if (rows.length < 100) break;
    }
    return applyTaskKeys(turns, tasks);
  } catch {
    return turns;
  }
}
const reloadRetries = [500, 1_500];
const unloadedTitles = { sent: "Message sent, but it could not be loaded", changed: "Could not load the latest thread state" };
type Change = keyof typeof unloadedTitles;
export function Transcript({
  thread: initialThread,
  turns: initialTurns,
  agentHarnessId,
  canRevokeGrants = false,
}: ThreadData & { agentHarnessId?: string; canRevokeGrants?: boolean }) {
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
      const turns = await withTaskKeys(threadId, data.turns ?? []);
      if (ticket === latest.current) {
        setPolled({ source: initialThread, data: { thread: data.thread, turns } });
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
  const [panelOpen, setPanelOpen] = useState(false);
  const [filesOpen, setFilesOpen] = useState(false);
  const pendingApprovals = usePendingApprovalCount(initialThread.namespace, initialThread.agentId);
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
      namespace={thread.namespace}
      warmState={thread.warmState}
      warmSandboxName={thread.warmSandboxName}
      agentName={thread.agentName}
      archived={thread.status === "archived"}
      turns={turns}
      onRefresh={reload}
      unloaded={unloaded}
      notice={unloaded && <LoadError title={unloadedTitles[unloaded]} message="Retrying in the background." onRetry={() => void refresh()} />}
      headerActions={
        <>
          <Button
            type="button"
            variant={filesOpen ? "secondary" : "outline"}
            size="sm"
            className="shrink-0"
            aria-label="Workspace files"
            aria-pressed={filesOpen}
            onClick={() => {
              setFilesOpen((open) => !open);
              setPanelOpen(false);
            }}
          >
            <FolderOpenIcon data-icon="inline-start" aria-hidden="true" />
            <span className="hidden sm:inline">Files</span>
          </Button>
          <Button
            type="button"
            variant={panelOpen ? "secondary" : "outline"}
            size="sm"
            className="shrink-0"
            aria-label={pendingApprovals > 0 ? `Details, ${pendingApprovals} waiting` : "Details"}
            aria-pressed={panelOpen}
            onClick={() => {
              setPanelOpen((open) => !open);
              setFilesOpen(false);
            }}
          >
            <InfoIcon data-icon="inline-start" aria-hidden="true" />
            <span className="hidden sm:inline">Details</span>
            <ApprovalsBadge count={pendingApprovals} />
          </Button>
        </>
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
            <h1 className="min-w-0 whitespace-normal wrap-anywhere text-sm font-semibold" title={title}>
              {title}
            </h1>
          </div>
          <ThreadComputePill
            warmState={thread.warmState}
            idleExpiresAt={thread.idleExpiresAt}
            workspaceName={thread.workspaceName}
          />
        </div>
      }
    />
  );
  const identity = (
        <div className="flex min-w-0 flex-col gap-3">
          <dl className="flex flex-col gap-1.5 text-sm">
            <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
              <dt className="text-muted-foreground">Status</dt>
              <dd className="flex min-w-0 justify-end">
                <ThreadState thread={thread} quiet />
              </dd>
            </div>
            <div className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3">
              <dt className="text-muted-foreground">Title</dt>
              <dd className="flex min-w-0 items-center justify-end gap-0.5">
                <span className="min-w-0 wrap-anywhere text-right">{title}</span>
                <Button type="button" variant="ghost" size="icon-sm" className="size-8 shrink-0 text-foreground" aria-label="Rename thread" title="Rename thread" onClick={() => setRenaming(true)}>
                  <PencilSimpleIcon aria-hidden="true" />
                </Button>
              </dd>
            </div>
            {([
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
                  className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3"
                >
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere text-right">{value}</dd>
                </div>
              ))}
          </dl>
          {thread.agentId && (
            <Button
              variant="outline"
              className="w-full max-sm:h-11"
              nativeButton={false}
              render={
                <Link href={"/agents/" + encodeURIComponent(thread.agentId)} />
              }
            >
              View agent
            </Button>
          )}
          <div className="flex flex-col gap-2">
            <Button
              variant="outline"
              className="w-full max-sm:h-11"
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
                  <Button variant="destructive" className="w-full max-sm:h-11" disabled={busyAction !== null} />
                }
              >
                Delete thread
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Delete thread?</AlertDialogTitle>
                  <AlertDialogDescription>
                    This permanently removes “{title}”, its conversation
                    history, and its workspace files.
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
  );

  return (
    <>
      <ResizablePanelGroup orientation="horizontal" className="h-full min-h-0 flex-1">
        <ResizablePanel id="thread-chat" minSize="35%">
          <div className={panelOpen && !isDesktop ? "h-full min-h-0 min-w-0 overflow-x-hidden" : (panelOpen || filesOpen) && isDesktop ? "h-full min-h-0 min-w-0 overflow-x-hidden py-4 pr-4 pl-6" : "h-full min-h-0 min-w-0 overflow-x-hidden px-4 py-4 lg:px-6"}>
            {panelOpen && !isDesktop ? (
              <ThreadSidePanel
                thread={thread}
                agentId={thread.agentId}
                agentName={thread.agentName}
                agentHarnessId={agentHarnessId}
                threadId={thread.id}
                namespace={thread.namespace}
                canRevoke={canRevokeGrants}
                pendingCount={pendingApprovals}
                identity={identity}
                onClose={() => setPanelOpen(false)}
                onChanged={() => void reload()}
              />
            ) : chat}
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
        {panelOpen && isDesktop && !filesOpen && (
          <>
            <ResizableHandle />
            <ResizablePanel id="thread-side-panel" defaultSize="36%" minSize="26%">
              <div className="h-full min-h-0">
                <ThreadSidePanel
                  thread={thread}
                  agentId={thread.agentId}
                  agentName={thread.agentName}
                  agentHarnessId={agentHarnessId}
                  threadId={thread.id}
                  namespace={thread.namespace}
                  canRevoke={canRevokeGrants}
                  pendingCount={pendingApprovals}
                  identity={identity}
                  onClose={() => setPanelOpen(false)}
                  onChanged={() => void reload()}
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
