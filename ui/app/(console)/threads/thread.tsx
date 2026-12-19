"use client";
import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { ThreadChat } from "@/components/thread-chat";
import { ThreadComputePill } from "@/components/thread-compute-pill";
import { StatusBadge } from "@/components/status-badge";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogHeader,
  DialogTrigger,
  DialogFooter,
} from "@/components/ui/dialog";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Table, TableBody, TableRow, TableCell } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { isActiveStatus } from "@/lib/status";
export type Thread = {
  id: string;
  title: string;
  agentName?: string;
  agentId?: string;
  status: string;
  warmState?: string;
  updatedAt: string;
  namespace?: string;
  workspaceName?: string;
  idleExpiresAt?: string;
};
type Turn = {
  taskId: string;
  executionId?: string;
  status: string;
  prompt: string;
  response?: string;
  completedAt?: string;
};
export type ThreadData = { thread: Thread; turns: Turn[] };
export function ThreadState({ thread }: { thread: Thread }) {
  return (
    <StatusBadge
      status={
        thread.status === "archived"
          ? "archived"
          : thread.warmState?.trim().toLowerCase() === "none"
            ? "ready"
            : thread.warmState || thread.status
      }
    />
  );
}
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
      <DialogTrigger render={<Button />}>New thread</DialogTrigger>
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
export function Transcript({ thread, turns }: ThreadData) {
  const router = useRouter();
  const [busyAction, setBusyAction] = useState<"archive" | "delete" | null>(
    null,
  );
  const [deleteOpen, setDeleteOpen] = useState(false);
  const archived = thread.status === "archived";
  const running = turns.some(
    (turn) => !turn.completedAt && isActiveStatus(turn.status),
  );
  useEffect(() => {
    if (!running && !thread.warmState) return;
    const timer = setInterval(() => router.refresh(), running ? 3000 : 30000);
    return () => clearInterval(timer);
  }, [running, thread.warmState, router]);
  const title = thread.title?.trim() || "Untitled thread";
  return (
    <ThreadChat
      threadId={thread.id}
      agentName={thread.agentName}
      archived={thread.status === "archived"}
      turns={turns}
      header={
        <div className="flex min-w-0 items-center gap-2">
          <Avatar>
            <AvatarImage src="/buddy-favicon-180.png" alt="" />
            <AvatarFallback>
              {(thread.agentName || "Assistant").slice(0, 1)}
            </AvatarFallback>
          </Avatar>
          <h1 className="min-w-0 truncate text-sm font-medium">{title}</h1>
          <ThreadComputePill
            warmState={thread.warmState}
            idleExpiresAt={thread.idleExpiresAt}
            workspaceName={thread.workspaceName}
          />
        </div>
      }
      details={
        <div className="flex min-w-0 flex-col gap-4">
          <Table>
            <TableBody>
              <TableRow>
                <TableCell>Status</TableCell>
                <TableCell>
                  <ThreadState thread={thread} />
                </TableCell>
              </TableRow>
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
                  <TableRow key={label}>
                    <TableCell>{label}</TableCell>
                    <TableCell className="whitespace-normal wrap-anywhere">
                      {value}
                    </TableCell>
                  </TableRow>
                ))}
            </TableBody>
          </Table>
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
          <div className="flex flex-col gap-2 border-t pt-4">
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
            <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
              <DialogTrigger
                render={
                  <Button variant="destructive" disabled={busyAction !== null} />
                }
              >
                Delete thread
              </DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>Delete thread?</DialogTitle>
                </DialogHeader>
                <p className="text-sm text-muted-foreground">
                  This permanently removes “{title}” and its conversation
                  history.
                </p>
                <DialogFooter>
                  <Button
                    variant="outline"
                    disabled={busyAction === "delete"}
                    onClick={() => setDeleteOpen(false)}
                  >
                    Cancel
                  </Button>
                  <Button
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
                  </Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          </div>
        </div>
      }
    />
  );
}
