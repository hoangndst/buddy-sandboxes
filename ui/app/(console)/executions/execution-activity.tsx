"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { createParser } from "eventsource-parser";
import {
  Conversation,
  ConversationContent,
  ConversationScrollButton,
} from "@/components/ai-elements/conversation";
import { Message, MessageContent, MessageResponse } from "@/components/ai-elements/message";
import { Reasoning, ReasoningTrigger, ReasoningContent } from "@/components/ai-elements/reasoning";
import { Tool, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

type Entry = { content: string; status: string };
type Data = {
  id?: string;
  text?: string;
  done?: boolean;
  name?: string;
  status?: string;
  input?: unknown;
  output?: unknown;
  error?: string;
  message?: string;
  entries?: Entry[];
  path?: string;
  op?: string;
  phase?: string;
  inputTokens?: number;
  outputTokens?: number;
  contextUsed?: number;
  contextWindow?: number;
  costMicrocents?: number;
  truncated?: boolean;
};
type Frame = { seq: number; type: string; data: Data };
const upserts = new Set(["message", "reasoning", "tool_call"]);
function fold(rows: Map<string, Frame>, frame: Frame) {
  const { seq, type, data } = frame;
  const key =
    upserts.has(type) && data.id
      ? type + ":" + data.id
      : ["plan", "usage", "status"].includes(type)
        ? type
        : String(seq);
  const previous = rows.get(key)?.data;
  if (previous && upserts.has(type)) {
    const merged = { ...previous, ...data };
    if (type !== "tool_call") merged.text = (previous.text ?? "") + (data.text ?? "");
    rows.set(key, { ...frame, data: merged });
  } else rows.set(key, frame);
}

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
          "/api/gateway/executions/" + encodeURIComponent(id) + "/events?follow=" + live,
          {
            signal,
            cache: "no-store",
            headers: { Accept: "text/event-stream", ...(cursor ? { "Last-Event-ID": String(cursor) } : {}) },
          },
        );
        if (!response.ok || !response.body) {
          if (response.status >= 500 || response.status === 429) throw new Error();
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
            const frame = JSON.parse(event.data) as Frame;
            if (!Number.isSafeInteger(frame.seq) || frame.seq <= cursor || !frame.data) return;
            cursor = frame.seq;
            failures = 0;
            fold(entries, frame);
            if (paint === undefined)
              paint = requestAnimationFrame(() => {
                paint = undefined;
                setRows([...entries]);
              });
          },
        });
        const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
        while (!ended) {
          const chunk = await reader.read();
          if (chunk.done) break;
          parser.feed(chunk.value);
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
      timer = window.setTimeout(() => void read(), Math.min(1000 * 2 ** failures, 15000));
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

function output(value: unknown) {
  return typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

export function ExecutionActivity({
  id,
  live,
  inline = false,
}: {
  id: string;
  live: boolean;
  inline?: boolean;
}) {
  const { rows, status, retry } = useExecutionEvents(id, live);
  const content = (
    <>
      {rows.map(([key, { data: d, type }]) => {
        switch (type) {
          case "status":
            return (
              <Badge key={key} variant="secondary" className="capitalize">
                {d.phase}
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
              <Reasoning key={key} defaultOpen={false} isStreaming={live && !d.done}>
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
                    d.status === "completed"
                      ? "output-available"
                      : d.status === "failed"
                        ? "output-error"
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
                          {output(v)}
                        </pre>
                      ),
                  )}
                  {d.truncated && "Output truncated"}
                </ToolContent>
              </Tool>
            );
          case "plan":
            return (
              <ol className="grid gap-2" key={key}>
                {d.entries?.map((item, i) => (
                  <li className="flex gap-2" key={i}>
                    <Badge variant="outline">{item.status}</Badge>
                    {item.content}
                  </li>
                ))}
              </ol>
            );
          case "file_change":
            return (
              <div key={key} className="flex gap-2">
                <Badge variant="outline">{d.op}</Badge>
                <code>{d.path}</code>
              </div>
            );
          case "usage":
            return (
              <p key={key} className="text-xs text-muted-foreground">
                {d.inputTokens ?? 0} input tokens, {d.outputTokens ?? 0} output tokens{" "}
                {d.contextWindow ? (
                  <meter aria-label="Context used" max={d.contextWindow} value={d.contextUsed ?? 0} />
                ) : null}{" "}
                {d.costMicrocents != null &&
                  new Intl.NumberFormat("en-US", {
                    style: "currency",
                    currency: "USD",
                    maximumFractionDigits: 5,
                  }).format(d.costMicrocents / 1e8)}
              </p>
            );
          case "warning":
          case "error":
            return (
              <Alert key={key} variant={type === "error" ? "destructive" : "default"}>
                <AlertTitle>{d.message}</AlertTitle>
              </Alert>
            );
          case "log":
            return (
              <pre key={key} className="whitespace-pre-wrap wrap-anywhere text-xs">
                {d.text}
              </pre>
            );
        }
      })}
      {status && (
        <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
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
      <ConversationContent className="gap-2 wrap-anywhere">{content}</ConversationContent>
      <ConversationScrollButton />
    </Conversation>
  );
}
