"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { createParser } from "eventsource-parser";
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
import {
  Reasoning,
  ReasoningTrigger,
  ReasoningContent,
} from "@/components/ai-elements/reasoning";
import { Tool, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

import { foldEvent, eventText, type Frame } from "@/lib/execution-events";
import {
  ApprovalCard,
  inputDecisionLabel,
} from "@/components/ai-elements/approval-card";
import { Plan } from "@/components/ai-elements/plan";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";

function useExecutionEvents(id: string, live: boolean) {
  const router = useRouter();
  const [rows, setRows] = useState<[string, Frame][]>([]);
  const [status, setStatus] = useState("Loading activity…");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let cursor = 0;
    const entries = new Map<string, Frame>();
    let timer: number | undefined;
    let paint: number | undefined;
    let failures = 0;
    async function read() {
      let ended = false;
      try {
        const response = await fetch(
          "/api/gateway/executions/" +
            encodeURIComponent(id) +
            "/events?follow=" +
            live,
          {
            signal,
            cache: "no-store",
            headers: {
              Accept: "text/event-stream",
              ...(cursor ? { "Last-Event-ID": String(cursor) } : {}),
            },
          },
        );
        if (!response.ok || !response.body) {
          if (response.status >= 500 || response.status === 429)
            throw new Error();
          setStatus("Activity unavailable");
          return;
        }
        setStatus("");
        const parser = createParser({
          onEvent(event) {
            if (event.event === "end") {
              ended = true;
              return;
            }
            let frame: Frame;
            try {
              frame = JSON.parse(event.data) as Frame;
            } catch {
              return;
            }
            if (
              !frame ||
              !Number.isSafeInteger(frame.seq) ||
              typeof frame.data !== "object" ||
              frame.seq <= cursor ||
              !frame.data
            )
              return;
            cursor = frame.seq;
            failures = 0;
            foldEvent(entries, frame);
            if (paint === undefined)
              paint = requestAnimationFrame(() => {
                paint = undefined;
                setRows([...entries]);
              });
          },
        });
        const reader = response.body
          .pipeThrough(new TextDecoderStream())
          .getReader();
        try {
          while (!ended) {
            const chunk = await reader.read();
            if (chunk.done) break;
            parser.feed(chunk.value);
          }
        } finally {
          await reader.cancel().catch(() => undefined);
        }
        if (signal.aborted) return;
        if (ended || !live) {
          if (!entries.size) setStatus("No recorded activity");
          if (live) router.refresh();
          return;
        }
      } catch {
        if (signal.aborted) return;
      }
      if (++failures > 5) {
        setStatus("Activity unavailable");
        return;
      }
      setStatus("Reconnecting…");
      timer = window.setTimeout(
        () => void read(),
        Math.min(1000 * 2 ** failures, 15000),
      );
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
      if (paint !== undefined) cancelAnimationFrame(paint);
    };
  }, [id, live, router, attempt]);
  return { rows, status, retry: () => setAttempt((n) => n + 1) };
}

export function ExecutionActivity({
  id,
  live,
  inline = false,
  initialStatus,
  fallbackResponse,
}: {
  id: string;
  live: boolean;
  inline?: boolean;
  initialStatus?: string;
  fallbackResponse?: string;
}) {
  const [resume, setResume] = useState<{ mode: string; after: number }>();
  const resuming = !!resume && resume.mode !== "conflict";
  const { rows, status, retry } = useExecutionEvents(id, live || resuming);
  const answered = new Set(
    rows
      .filter(([, f]) => f.type === "input_response")
      .map(([, f]) => f.data.request_id),
  );

  const onResolved = (mode: string) => {
    setResume({ mode, after: Math.max(0, ...rows.map(([, f]) => f.seq)) });
    retry();
  };
  const waking =
    resume?.mode === "cold_resume" &&
    !rows.some(
      ([, f]) =>
        f.seq > resume.after &&
        f.type === "status" &&
        !["waking", "waiting_for_input_detached"].includes(f.data.phase ?? ""),
    );
  const content = (
    <>
      {waking && (
        <Badge variant="secondary">Waking sandbox & resuming session...</Badge>
      )}
      {!rows.length && initialStatus && (
        <Badge variant="secondary">{initialStatus.replaceAll("_", " ")}</Badge>
      )}
      {rows.map(([key, { data: d, type, seq }]) => {
        const finalMessage = rows.some(
          ([, f]) =>
            f.seq > seq &&
            f.type === "message" &&
            (f.data.final || f.data.done),
        );
        switch (type) {
          case "status":
            return (
              <Badge key={key} variant="secondary" className="capitalize">
                {d.phase === "waiting_for_input_detached"
                  ? "Parked ($0) · wakes on reply"
                  : d.phase === "waking"
                    ? "Waking sandbox..."
                    : (d.phase ?? d.status)?.replaceAll("_", " ")}
              </Badge>
            );
          case "message":
            return (
              <Message key={key} from="assistant">
                <MessageContent>
                  <MessageResponse>{d.text}</MessageResponse>
                </MessageContent>
              </Message>
            );
          case "reasoning":
            return (
              <Reasoning
                key={key + String(finalMessage)}
                defaultOpen={(live || resuming) && !finalMessage}
                isStreaming={(live || resuming) && !d.done && !finalMessage}
              >
                <ReasoningTrigger />
                <ReasoningContent>{d.text ?? ""}</ReasoningContent>
              </Reasoning>
            );
          case "tool_call":
            return (
              <Tool key={key}>
                <ToolHeader
                  title={d.name}
                  type="tool-command"
                  state={
                    d.status === "failed" || d.is_error
                      ? "output-error"
                      : d.status === "completed"
                        ? "output-available"
                        : d.status === "pending"
                          ? "input-streaming"
                          : d.status === "awaiting_approval"
                            ? "approval-requested"
                            : "input-available"
                  }
                />
                <ToolContent className="grid gap-2 p-3">
                  {[d.input, d.output, d.error].map(
                    (v, i) =>
                      v != null && (
                        <pre
                          className="max-h-72 overflow-auto whitespace-pre-wrap wrap-anywhere text-xs"
                          key={i}
                        >
                          {i === 0 && typeof v !== "string"
                            ? JSON.stringify(v, null, 2)
                            : eventText(v)}
                        </pre>
                      ),
                  )}
                  {d.truncated && "Output truncated"}
                </ToolContent>
              </Tool>
            );
          case "input_required":
            if (answered.has(d.request_id)) return null;
            return (
              <ApprovalCard
                key={key}
                executionId={id}
                request={d}
                resolved={answered.has(d.request_id)}
                onResolved={onResolved}
              />
            );
          case "input_response":
            return (
              <Badge key={key} variant="secondary">
                {inputDecisionLabel(d.decision)} · {d.request_id}
              </Badge>
            );
          case "plan":
            return <Plan key={key} entries={d.entries ?? []} />;
          case "file_change":
            return (
              <Card key={key} size="sm">
                <CardHeader>
                  <CardTitle>
                    <Badge variant="outline">{d.op ?? "Modified"}</Badge>{" "}
                    {d.path}
                  </CardTitle>
                </CardHeader>
                {d.diff && (
                  <CardContent>
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap wrap-anywhere text-xs">
                      {d.diff}
                    </pre>
                  </CardContent>
                )}
              </Card>
            );
          case "usage":
            return (
              <Badge key={key} variant="outline">
                {d.inputTokens ?? 0} input · {d.outputTokens ?? 0} output ·{" "}
                {d.cachedTokens ?? 0} cached tokens{" "}
                {d.contextWindow ? (
                  <meter
                    aria-label="Context used"
                    max={d.contextWindow}
                    value={d.contextUsed ?? 0}
                  />
                ) : null}{" "}
                {d.costMicrocents != null &&
                  new Intl.NumberFormat("en-US", {
                    style: "currency",
                    currency: "USD",
                    maximumFractionDigits: 5,
                  }).format(d.costMicrocents / 1e8)}
              </Badge>
            );
          case "warning":
          case "error":
            return (
              <Alert
                key={key}
                variant={type === "error" ? "destructive" : "warning"}
              >
                <AlertTitle>
                  {d.message ?? d.error ?? d.text ?? type}
                </AlertTitle>
              </Alert>
            );
          case "log":
          default:
            return (
              <Collapsible key={key}>
                <CollapsibleTrigger
                  render={<Button variant="ghost" size="sm" />}
                >
                  Show {type === "log" ? "raw log" : type}
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <pre className="max-h-72 overflow-auto whitespace-pre-wrap wrap-anywhere text-xs">
                    {d.text ?? eventText(d)}
                  </pre>
                </CollapsibleContent>
              </Collapsible>
            );
        }
      })}
      {!live &&
        fallbackResponse &&
        !rows.some(([, f]) => f.type === "message") && (
          <Message from="assistant">
            <MessageContent>
              <MessageResponse>{fallbackResponse}</MessageResponse>
            </MessageContent>
          </Message>
        )}
      {status && (
        <div
          role="status"
          className="flex items-center gap-2 text-sm text-muted-foreground"
        >
          {status}
          {status === "Activity unavailable" && (
            <Button variant="outline" onClick={retry}>
              Retry
            </Button>
          )}
        </div>
      )}
    </>
  );
  return inline ? (
    <div className="grid min-w-0 gap-2 wrap-anywhere">{content}</div>
  ) : (
    <Conversation className="min-h-0 border">
      <ConversationContent className="gap-2 wrap-anywhere">
        {content}
      </ConversationContent>
      <ConversationScrollButton />
    </Conversation>
  );
}
