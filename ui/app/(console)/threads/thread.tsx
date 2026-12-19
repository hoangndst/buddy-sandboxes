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
import { Textarea } from "@/components/ui/textarea";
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
  return (
    <div className="mx-auto flex h-[calc(100dvh-8rem)] w-full max-w-4xl flex-col gap-4">
      <header className="flex flex-wrap items-center gap-2">
        <h1 className="truncate text-2xl font-medium">
          {thread.title || thread.id}
        </h1>
        <ThreadState thread={thread} />
        <span className="text-sm text-muted-foreground">
          {thread.agentName}
        </span>
      </header>
      <Conversation className="min-h-0">
        <ConversationContent>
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
                  initialStatus={t.status}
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
                {t.status}
              </Link>
            </section>
          ))}
        </ConversationContent>
        <ConversationScrollButton />
      </Conversation>
      {sendError && (
        <Alert variant="destructive">
          <AlertTitle>Could not send message</AlertTitle>
          <AlertDescription>{sendError}</AlertDescription>
        </Alert>
      )}
      {thread.status === "active" && (
        <form
          className="flex items-end gap-2"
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
          <Textarea
            aria-label="Message"
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Message agent"
            className="max-h-48"
          />
          <Button type="submit" disabled={busy || running || !text.trim()}>
            Send
          </Button>
        </form>
      )}
    </div>
  );
}
