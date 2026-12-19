"use client";
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  Conversation,
  ConversationContent,
  ConversationScrollButton,
} from "@/components/ai-elements/conversation";
import {
  Message,
  MessageContent,
  MessageResponse,
} from "@/components/ai-elements/message";
import { Button } from "@/components/ui/button";
import {
  ArrowUpIcon,
  ChatCircleDotsIcon,
  InfoIcon,
} from "@phosphor-icons/react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import {
  Empty,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  EmptyDescription,
} from "@/components/ui/empty";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
  SheetTrigger,
} from "@/components/ui/sheet";
import { Table, TableBody, TableRow, TableCell } from "@/components/ui/table";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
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
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
import { ExecutionActivity } from "../executions/execution-activity";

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
  const warmState = thread.warmState?.trim().toLowerCase();
  const state =
    thread.status === "archived"
      ? "archived"
      : warmState && warmState !== "none"
        ? warmState
        : thread.status;

  return (
    <Badge variant="secondary" className="capitalize">
      {state === "waiting_for_input_detached" ||
      state === "idle_cold" ||
      state === "sleeping"
        ? "Parked ($0) · wakes on reply"
        : state === "waking"
          ? "Waking sandbox..."
          : state === "idle_warm"
            ? "Warm"
            : state === "running_turn"
              ? "Running"
              : state === "active"
                ? "Ready"
                : state.replaceAll("_", " ")}
    </Badge>
  );
}
async function post(path: string, body: object, idempotencyKey?: string) {
  const res = await fetch("/api/gateway/" + path, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(idempotencyKey ? { "idempotency-key": idempotencyKey } : {}),
    },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(await readGatewayError(res));
  return res.json();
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
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [sendError, setSendError] = useState("");
  const formRef = useRef<HTMLFormElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  const submissionRef = useRef<{ payload: string; key: string } | null>(null);
  const last = turns.at(-1);
  const running =
    !!last &&
    !last.completedAt &&
    ![
      "succeeded",
      "failed",
      "cancelled",
      "canceled",
      "budgetexceeded",
      "testtamperingdetected",
    ].includes(last.status.toLowerCase());
  useEffect(() => {
    if (!running && !thread.warmState) return;
    const timer = setInterval(() => router.refresh(), running ? 3000 : 30000);
    return () => clearInterval(timer);
  }, [running, thread.warmState, router]);
  const suggestions = [
    "Summarize what we have done so far",
    "What should I try next?",
    "Continue from the last failure",
    "List open risks in this thread",
  ];
  const title = thread.title?.trim() || "Untitled thread";
  const suggest = (value: string) => {
    setText(value);
    composerRef.current?.focus();
  };
  return (
    <div className="mx-auto flex h-full min-h-0 w-full max-w-4xl flex-1 flex-col gap-4 overflow-hidden">
      <header className="flex min-w-0 shrink-0 items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <Avatar>
            <AvatarImage src="/buddy-favicon-180.png" alt="" />
            <AvatarFallback>
              {(thread.agentName || "Assistant").slice(0, 1)}
            </AvatarFallback>
          </Avatar>
          <h1 className="truncate text-sm font-medium">{title}</h1>
          {(running ||
            [
              "sleeping",
              "idle_cold",
              "idle_warm",
              "waking",
              "waiting_for_input_detached",
            ].includes(thread.warmState?.toLowerCase() ?? "")) && (
            <ThreadState thread={thread} />
          )}
        </div>
        <Sheet>
          <SheetTrigger
            render={
              <Button variant="outline" size="sm" aria-label="Thread details" />
            }
          >
            <InfoIcon data-icon="inline-start" />
            Details
          </SheetTrigger>
          <SheetContent className="overflow-y-auto">
            <SheetHeader>
              <SheetTitle>Thread details</SheetTitle>
              <SheetDescription>
                Agent, workspace, and session information.
              </SheetDescription>
            </SheetHeader>
            <div className="flex min-w-0 flex-col gap-4 px-4 pb-4">
              <Table>
                <TableBody>
                  <TableRow>
                    <TableCell>Title</TableCell>
                    <TableCell className="whitespace-normal wrap-anywhere">
                      {title}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableCell>Status</TableCell>
                    <TableCell>
                      <ThreadState thread={thread} />
                    </TableCell>
                  </TableRow>
                  {[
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
                    <Link
                      href={"/agents/" + encodeURIComponent(thread.agentId)}
                    />
                  }
                >
                  View agent
                </Button>
              )}
            </div>
          </SheetContent>
        </Sheet>
      </header>
      <Separator />
      {turns.length === 0 ? (
        <Empty className="min-h-0 px-0">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ChatCircleDotsIcon />
            </EmptyMedia>
            <EmptyTitle>
              {thread.status === "archived"
                ? "No turns recorded"
                : "Start the thread"}
            </EmptyTitle>
            <EmptyDescription>
              {thread.status === "archived"
                ? "This archived thread has no recorded messages."
                : "Send a message, or pick a suggestion below."}
            </EmptyDescription>
          </EmptyHeader>
          {thread.status === "active" && (
            <div className="flex max-w-full flex-wrap justify-center gap-2">
              {suggestions.map((suggestion) => (
                <Button
                  key={suggestion}
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={busy}
                  onClick={() => suggest(suggestion)}
                >
                  {suggestion}
                </Button>
              ))}
            </div>
          )}
        </Empty>
      ) : (
        <Conversation className="min-h-0">
          <ConversationContent className="px-0 py-4">
            {turns.map((t) => (
              <section
                key={t.taskId}
                className="grid min-w-0 gap-3 wrap-anywhere"
              >
                <Message from="user">
                  <MessageContent className="whitespace-pre-wrap">
                    {t.prompt}
                  </MessageContent>
                </Message>
                {t.executionId ? (
                  <ExecutionActivity
                    key={t.executionId}
                    id={t.executionId}
                    live={running && t === last}
                    initialStatus={t.status.replaceAll("_", " ")}
                    fallbackResponse={t.response}
                    inline
                  />
                ) : (
                  t.response && (
                    <Message from="assistant">
                      <MessageContent>
                        <MessageResponse>{t.response}</MessageResponse>
                      </MessageContent>
                    </Message>
                  )
                )}
                <Link
                  className="w-fit text-xs text-muted-foreground hover:underline"
                  href={
                    t.executionId
                      ? "/executions/" +
                        encodeURIComponent(t.executionId) +
                        "?tab=activity"
                      : "/tasks/" + encodeURIComponent(t.taskId)
                  }
                >
                  {t.status.replaceAll("_", " ")}
                </Link>
              </section>
            ))}
          </ConversationContent>
          <ConversationScrollButton />
        </Conversation>
      )}
      {sendError && (
        <Alert variant="destructive">
          <AlertTitle>Could not send message</AlertTitle>
          <AlertDescription>{sendError}</AlertDescription>
        </Alert>
      )}
      {thread.status === "active" && (
        <form
          ref={formRef}
          className="flex shrink-0 flex-col gap-3 pb-[env(safe-area-inset-bottom)]"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!text.trim() || busy || running) return;
            setBusy(true);
            setSendError("");
            try {
              const body = { threadId: thread.id, prompt: text.trim() };
              const payload = JSON.stringify(body);
              const key =
                submissionRef.current?.payload === payload
                  ? submissionRef.current.key
                  : crypto.randomUUID();
              submissionRef.current = { payload, key };
              await post("tasks", body, key);
              submissionRef.current = null;
              setText("");
              router.refresh();
            } catch (error) {
              setSendError(
                error instanceof Error ? error.message : "Please try again.",
              );
            } finally {
              setBusy(false);
            }
          }}
        >
          <Separator />
          {turns.length > 0 && (
            <div
              className="flex gap-2 overflow-x-auto pb-1"
              aria-label="Suggested replies"
            >
              {suggestions.slice(0, 3).map((suggestion) => (
                <Button
                  key={suggestion}
                  type="button"
                  variant="outline"
                  size="sm"
                  className="shrink-0"
                  disabled={busy}
                  onClick={() => suggest(suggestion)}
                >
                  {suggestion}
                </Button>
              ))}
            </div>
          )}
          <InputGroup>
            <InputGroupTextarea
              ref={composerRef}
              aria-label="Next message"
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder="Next message"
              maxLength={20000}
              rows={2}
              disabled={busy}
              className="max-h-40 min-h-16 overflow-y-auto p-3"
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  if (!busy && !running && text.trim())
                    formRef.current?.requestSubmit();
                }
              }}
            />
            <InputGroupAddon align="block-end">
              <InputGroupButton
                type="submit"
                variant="default"
                size="icon-sm"
                className="ms-auto"
                disabled={busy || running || !text.trim()}
                aria-label={busy ? "Sending" : "Send"}
              >
                {busy ? <Spinner /> : <ArrowUpIcon />}
              </InputGroupButton>
            </InputGroupAddon>
          </InputGroup>
        </form>
      )}
    </div>
  );
}
