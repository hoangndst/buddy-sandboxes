"use client";

import { useEffect, useMemo, useRef, useState } from "react";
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
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";

import {
  eventText,
  foldEvent,
  inputTargetLabel,
  isInputAnswered,
  isTerminalPhase,
  isWaitingPhase,
  lastInputResponseSeqs,
  normalizeRequestID,
  type Frame,
} from "@/lib/execution-events";
import {
  ApprovalCard,
  inputDecisionLabel,
} from "@/components/ai-elements/approval-card";
import { Plan } from "@/components/ai-elements/plan";
import { StatusBadge } from "@/components/status-badge";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { Trace, TraceLine, TraceTitle } from "@/components/ui/trace";
import { Context } from "@/components/ai-elements/context";
import { FileTree } from "@/components/ai-elements/file-tree";
import { Terminal } from "@/components/ai-elements/terminal";
import { StackTrace } from "@/components/ai-elements/stack-trace";
import { TestResults } from "@/components/ai-elements/test-results";
import { Sources } from "@/components/ai-elements/sources";
import { InlineCitation } from "@/components/ai-elements/inline-citation";
import { Subagent } from "@/components/ai-elements/subagent";
import { Queue } from "@/components/ai-elements/queue";
import { Task } from "@/components/ai-elements/task";
import { ChainOfThought } from "@/components/ai-elements/chain-of-thought";
import { Checkpoint } from "@/components/ai-elements/checkpoint";
import { Suggestion } from "@/components/ai-elements/suggestion";
import {
  activitySteps,
  eventSources,
  eventSuites,
  records,
} from "@/lib/ai-elements";
import {
  activitySummaryTitle,
  frameDurationSeconds,
  groupActivityRuns,
  isTurnActivityType,
  turnDurationSeconds,
} from "@/lib/activity-summary";
import { createSlots, streamFailures } from "@/lib/event-stream";

// A long thread mounts one stream per finished turn, and the API allows 20 streams per user.
const takeHistorySlot = createSlots(4);

function useExecutionEvents(id: string, live: boolean, onEnd: () => void) {
  const [rows, setRows] = useState<[string, Frame][]>([]);
  const [status, setStatus] = useState("");
  const [attempt, setAttempt] = useState(0);
  const streamRef = useRef<{
    id: string;
    cursor: number;
    entries: Map<string, Frame>;
  }>({ id, cursor: 0, entries: new Map() });
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    if (streamRef.current.id !== id) {
      streamRef.current = { id, cursor: 0, entries: new Map() };
    }
    const stream = streamRef.current;
    let timer: number | undefined;
    let paint: number | undefined;
    let failures = 0;
    async function read() {
      let ended = false;
      let openedAt: number | undefined;
      let release: (() => void) | undefined;
      try {
        if (!live) release = await takeHistorySlot(signal);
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
              ...(stream.cursor
                ? { "Last-Event-ID": String(stream.cursor) }
                : {}),
            },
          },
        );
        if (!response.ok || !response.body) {
          if (response.status >= 500 || response.status === 429)
            throw new Error();
          setStatus("Activity unavailable");
          return;
        }
        openedAt = Date.now();
        setStatus("");
        const parser = createParser({
          onEvent(event) {
            if (event.event === "end") {
              ended = true;
              if (paint !== undefined) {
                cancelAnimationFrame(paint);
                paint = undefined;
              }
              setRows([...stream.entries]);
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
              frame.seq <= stream.cursor ||
              !frame.data
            )
              return;
            stream.cursor = frame.seq;
            failures = 0;
            setStatus("");
            foldEvent(stream.entries, frame);
            if (paint === undefined)
              paint = requestAnimationFrame(() => {
                paint = undefined;
                setRows([...stream.entries]);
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
          setStatus("");
          if (live) onEnd();
          return;
        }
      } catch {
        if (signal.aborted) return;
      } finally {
        release?.();
      }
      failures = streamFailures(failures, openedAt ? Date.now() - openedAt : 0);
      if (failures > 5) {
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
  }, [id, live, onEnd, attempt]);
  return { rows, status, retry: () => setAttempt((n) => n + 1) };
}

export function ExecutionActivity({
  id,
  live,
  inline = false,
  initialStatus,
  fallbackResponse,
  onSuggestion,
  onEnd,
  debugDetails = false,
}: {
  id: string;
  live: boolean;
  inline?: boolean;
  initialStatus?: string;
  fallbackResponse?: string;
  onSuggestion?: (text: string) => void;
  // Runs when a live stream ends. The default refreshes the page.
  onEnd?: () => void;
  debugDetails?: boolean;
}) {
  const router = useRouter();
  const [resume, setResume] = useState<{ mode: string; after: number }>();
  const resuming = !!resume && resume.mode !== "conflict";
  const { rows, status, retry } = useExecutionEvents(id, live || resuming, onEnd ?? router.refresh);
  const {
    responseSeqs,
    inputLabels,
    hasVisibleContent,
    hasMessage,
    latestPhase,
    lastFinalMessageSeq,
    firstFileChangeKey,
    groupedFileChanges,
    pendingInputs,
  } = useMemo(() => {
    const respSeqs = lastInputResponseSeqs(rows);
    const labels = new Map<string, string>();
    const pending: [string, Frame][] = [];
    const fileChanges: { path: string; operation?: string; diff?: string }[] = [];
    let firstFileKey: string | undefined;
    let visible = false;
    let sawMessage = false;
    let phase: string | undefined;
    let finalMsgSeq = -1;

    for (const entry of rows) {
      const [key, f] = entry;
      const t = f.type;
      if (
        !visible &&
        (t === "message" ||
          t === "reasoning" ||
          t === "tool_call" ||
          t === "input_required" ||
          t === "plan" ||
          t === "subagent" ||
          t === "error" ||
          t === "warning")
      ) {
        visible = true;
      }
      if (t === "message") {
        sawMessage = true;
        if ((f.data.final || f.data.done) && f.seq > finalMsgSeq) {
          finalMsgSeq = f.seq;
        }
      } else if (t === "status") {
        phase = f.data.phase;
      } else if (t === "file_change") {
        if (!firstFileKey) firstFileKey = key;
        fileChanges.push({
          path: f.data.path || "Changed file",
          operation: f.data.op,
          diff: f.data.diff,
        });
      } else if (t === "input_required") {
        const reqID = normalizeRequestID(f.data.request_id ?? f.data.requestId);
        if (reqID) {
          const label = inputTargetLabel(f.data);
          if (label) labels.set(reqID, label);
          if (!isInputAnswered(f, respSeqs)) pending.push(entry);
        }
      }
    }

    return {
      responseSeqs: respSeqs,
      inputLabels: labels,
      hasVisibleContent: visible,
      hasMessage: sawMessage,
      latestPhase: phase,
      lastFinalMessageSeq: finalMsgSeq,
      firstFileChangeKey: firstFileKey,
      groupedFileChanges: fileChanges,
      pendingInputs: pending,
    };
  }, [rows]);

  const onResolved = (mode: string) => {
    setResume({ mode, after: Math.max(0, ...rows.map(([, f]) => f.seq)) });
    if (mode === "cold_resume" || !live) retry();
  };
  const waking =
    resume?.mode === "cold_resume" &&
    !rows.some(
      ([, f]) =>
        f.seq > resume.after &&
        f.type === "status" &&
        !["waking", "waiting_for_input_detached"].includes(f.data.phase ?? ""),
    );
  const isFinished = isWaitingPhase(initialStatus)
    ? isTerminalPhase(latestPhase)
    : !live || isTerminalPhase(latestPhase);
  const terminalOutcome = (latestPhase ?? initialStatus ?? "").toLowerCase();
  const isTerminalFailure = ["failed", "cancelled"].includes(terminalOutcome);
  const workingLabel =
    latestPhase === "waking"
      ? "Waking sandbox…"
      : latestPhase === "starting"
        ? "Starting session…"
        : latestPhase === "verifying"
          ? "Verifying…"
          : "Thinking…";
  const content = (
    <Trace>
      {waking && (
        <StatusBadge
          status="waking"
          label="Waking sandbox & resuming session..."
        />
      )}
      {inline && (live || resuming) && !hasVisibleContent && !waking && (
        <TraceLine status="running">
          <TraceTitle>{workingLabel}</TraceTitle>
        </TraceLine>
      )}
      {!rows.length && initialStatus && !inline && (
        <StatusBadge status={initialStatus} />
      )}
      {debugDetails && rows.length > 0 && (
        <Collapsible className="my-2">
          <CollapsibleTrigger
            render={
              <Button
                variant="ghost"
                size="sm"
                className="text-muted-foreground"
              />
            }
          >
            Structured event data ({rows.length})
          </CollapsibleTrigger>
          <CollapsibleContent className="mt-2 space-y-2">
            {rows.map(([key, frame]) => (
              <div key={key} className="space-y-1">
                <p className="text-xs text-muted-foreground">
                  Event #{frame.seq}: {frame.type}
                </p>
                <CodeBlock size="sm">
                  <CodeBlockContent wrap className="max-h-48">
                    {JSON.stringify(frame.data, null, 2)}
                  </CodeBlockContent>
                </CodeBlock>
              </div>
            ))}
          </CollapsibleContent>
        </Collapsible>
      )}
      {(() => {
        const renderRow = (
          key: string,
          frame: Frame,
        ) => {
        const { data: d, type, seq } = frame;
        const finalMessage = lastFinalMessageSeq > seq;
        switch (type) {
          case "status": {
            const phase = d.phase ?? d.status;
            if (
              inline &&
              phase &&
              [
                "finished",
                "completed",
                "succeeded",
                "running",
                "starting",
                "waking",
              ].includes(phase)
            )
              return null;
            return <StatusBadge key={key} status={phase} />;
          }
          case "message":
            return (
              <Message key={key} from="assistant">
                <MessageContent>
                  <MessageResponse>{d.text}</MessageResponse>
                </MessageContent>
              </Message>
            );
          case "reasoning": {
            const streaming =
              (live || resuming) && !d.done && !finalMessage;
            const duration = streaming
              ? undefined
              : frameDurationSeconds(frame);
            return (
              <Reasoning
                key={key}
                text={d.text ?? ""}
                isStreaming={streaming}
                duration={duration}
              >
                <ReasoningTrigger />
                <ReasoningContent>{d.text ?? ""}</ReasoningContent>
              </Reasoning>
            );
          }
          case "tool_call": {
            const input =
              d.input && typeof d.input === "object"
                ? (d.input as Record<string, unknown>)
                : {};
            const command =
              typeof d.command === "string"
                ? d.command
                : typeof d.input === "string"
                  ? d.input
                  : typeof input.command === "string"
                    ? input.command
                    : undefined;
            const rawToolStatus =
              d.is_error || d.error ? "failed" : d.status || "running";
            const toolStatus =
              isFinished &&
              !resuming &&
              [
                "running",
                "pending",
                "inProgress",
                "in_progress",
                "awaiting_approval",
              ].includes(rawToolStatus)
                ? ["failed", "cancelled"].includes(
                    (latestPhase ?? initialStatus ?? "").toLowerCase(),
                  )
                  ? "cancelled"
                  : "completed"
                : rawToolStatus;
            const isSubagent =
              d.kind === "subagent" ||
              typeof input.subagent_type === "string" ||
              (typeof input.prompt === "string" &&
                typeof input.description === "string");
            if (isSubagent) {
              const out = [d.output, d.error]
                .filter((v) => v != null && eventText(v).trim() !== "")
                .map(eventText)
                .join("\n");
              return (
                <Subagent
                  key={key}
                  name={
                    typeof input.description === "string"
                      ? input.description
                      : d.name ?? "Subagent"
                  }
                  status={toolStatus}
                  task={
                    typeof input.subagent_type === "string"
                      ? `Agent: ${input.subagent_type}`
                      : undefined
                  }
                  response={out || undefined}
                />
              );
            }
            if (d.kind === "execute" || (!d.kind && command))
              return (
                <Terminal
                  key={key}
                  command={command ?? d.name ?? "command"}
                  status={toolStatus}
                  defaultOpen={
                    toolStatus === "failed" || Boolean(d.is_error)
                      ? true
                      : undefined
                  }
                  output={
                    [d.output, d.error]
                      .filter((v) => v != null && eventText(v).trim() !== "")
                      .map(eventText)
                      .join("\n") || undefined
                  }
                />
              );
            const toolBlocks = [d.input, d.output, d.error]
              .map((v, i) => ({ v, i }))
              .filter(
                ({ v }) =>
                  v != null &&
                  (typeof v !== "string" || v.trim() !== "") &&
                  eventText(v).trim() !== "",
              );
            const lowerName = (d.name ?? "").trim().toLowerCase();
            if (
              inline &&
              toolBlocks.length === 0 &&
              (["todowrite", "todoread", "apply_patch"].includes(lowerName) ||
                /^\d+\s+todos?$/.test(lowerName) ||
                lowerName.startsWith("success. updated the following files"))
            )
              return null;
            const toolState =
              toolStatus === "failed"
                ? "output-error"
                : toolStatus === "completed"
                  ? "output-available"
                  : toolStatus === "pending"
                    ? "input-streaming"
                    : toolStatus === "awaiting_approval"
                      ? "approval-requested"
                      : "input-available";
            const toolRunning = [
              "running",
              "pending",
              "inProgress",
              "in_progress",
              "awaiting_approval",
            ].includes(toolStatus);
            return (
              <Tool
                key={key}
                hasOutput={toolBlocks.length > 0}
                running={toolRunning}
                failed={toolStatus === "failed" || Boolean(d.is_error)}
              >
                <ToolHeader
                  title={d.name}
                  type="tool-command"
                  state={toolState}
                />
                {toolBlocks.length > 0 && (
                  <ToolContent className="flex flex-col gap-2">
                    {toolBlocks.map(({ v, i }) => (
                      <CodeBlock
                        key={i}
                        size="sm"
                        variant={i === 2 ? "destructive" : "default"}
                      >
                        <CodeBlockContent wrap className="max-h-64">
                          {i === 0 && typeof v !== "string"
                            ? JSON.stringify(v, null, 2)
                            : eventText(v)}
                        </CodeBlockContent>
                      </CodeBlock>
                    ))}
                    {d.truncated && "Output truncated"}
                  </ToolContent>
                )}
              </Tool>
            );
          }
          case "input_required": {
            const reqID = normalizeRequestID(d.request_id ?? d.requestId);
            if (
              !reqID ||
              isInputAnswered({ seq, type, data: d }, responseSeqs)
            )
              return null;
            // Active approvals/questions render in the pinned slot below so parallel
            // tool outputs never bury them mid-timeline.
            if (!isFinished) return null;
            if (inline) return null;
            const target = inputLabels.get(reqID);
            const shortTarget =
              target && target.length > 64
                ? target.slice(0, 61) + "…"
                : target;
            return (
              <StatusBadge
                key={key}
                status="cancelled"
                label={shortTarget ? `Expired (${shortTarget})` : "Expired"}
              />
            );
          }
          case "input_response": {
            if (inline && d.decision === "approve") return null;
            const target =
              d.request_id != null
                ? inputLabels.get(String(d.request_id))
                : undefined;
            const shortTarget =
              target && target.length > 64
                ? target.slice(0, 61) + "…"
                : target;
            const decision = inputDecisionLabel(d.decision);
            return (
              <StatusBadge
                key={key}
                status={d.decision || "submitted"}
                label={shortTarget ? `${decision}: ${shortTarget}` : decision}
              />
            );
          }
          case "plan": {
            const entries = (d.entries ?? []).map((entry) => {
              const status =
                isFinished &&
                !resuming &&
                ["in_progress", "inProgress", "running"].includes(entry.status)
                  ? isTerminalFailure
                    ? terminalOutcome
                    : "pending"
                  : entry.status;
              return { ...entry, status };
            });
            return <Plan key={key} entries={entries} />;
          }
          case "file_change":
            if (key !== firstFileChangeKey) return null;
            return <FileTree key="file-tree-grouped" files={groupedFileChanges} />;
          case "file_tree":
            return (
              <FileTree
                key={key}
                files={records(d.files)
                  .filter((v) => typeof v.path === "string")
                  .map((v) => ({
                    path: String(v.path),
                    diff: typeof v.diff === "string" ? v.diff : undefined,
                  }))}
              />
            );
          case "usage":
          case "context":
            return <Context key={key} {...d} />;
          case "checkpoint":
            return (
              <Checkpoint
                key={key}
                label={d.text ?? d.message ?? String(d.label ?? "Checkpoint")}
              />
            );
          case "chain_of_thought":
            return (
              <ChainOfThought
                key={key}
                title={String(d.title ?? "Activity")}
                status={d.status}
              >
                {activitySteps(d.steps).map((step, i) => (
                  <Task key={i} {...step} />
                ))}
              </ChainOfThought>
            );
          case "queue":
            return <Queue key={key} items={activitySteps(d.items)} />;
          case "task":
            return (
              <Task
                key={key}
                title={String(d.title ?? d.name ?? "Task")}
                status={d.status}
                steps={activitySteps(d.steps)}
              />
            );
          case "subagent": {
            const rawStatus = d.status ?? "running";
            const status =
              isFinished &&
              !resuming &&
              [
                "running",
                "pending",
                "inProgress",
                "in_progress",
                "awaiting_approval",
              ].includes(rawStatus)
                ? isTerminalFailure
                  ? terminalOutcome
                  : "completed"
                : rawStatus;
            return (
              <Subagent
                key={key}
                name={d.name ?? "Agent"}
                status={status}
                task={typeof d.task === "string" ? d.task : undefined}
                response={typeof d.response === "string" ? d.response : d.text}
                steps={activitySteps(d.steps)}
              />
            );
          }
          case "sources":
            return <Sources key={key} sources={eventSources(d.sources)} />;
          case "inline_citation": {
            const source = eventSources([d])[0];
            return source ? <InlineCitation key={key} source={source} /> : null;
          }
          case "stack_trace":
            return (
              <StackTrace
                key={key}
                stack={
                  d.text ??
                  (d.stack != null
                    ? eventText(d.stack)
                    : d.error != null
                      ? eventText(d.error)
                      : "")
                }
              />
            );
          case "test_results":
            return <TestResults key={key} suites={eventSuites(d.suites)} />;
          case "terminal":
            return (
              <Terminal
                key={key}
                command={String(d.command ?? "Terminal")}
                status={d.status}
                output={d.text ?? eventText(d.output)}
              />
            );
          case "suggestion":
            return (
              <Suggestion
                key={key}
                disabled={!onSuggestion}
                onClick={() => onSuggestion?.(d.text ?? "")}
              >
                {d.text}
              </Suggestion>
            );
          case "warning":
          case "error":
            return (
              <Alert
                key={key}
                variant={type === "error" ? "destructive" : "warning"}
              >
                <AlertTitle>
                  {eventText(d.message ?? d.error ?? d.text ?? type)}
                </AlertTitle>
              </Alert>
            );
          default:
            // Plain stdout/stderr and unknown event payloads remain available
            // from the task detail page, keeping the chat timeline focused.
            return null;
        }
        };
        if (!inline) return rows.map(([key, frame]) => renderRow(key, frame));
        const groups = groupActivityRuns(
          rows,
          ([, frame]) => isTurnActivityType(frame.type),
          ([key, frame]) => renderRow(key, frame) == null,
        );
        const turnLive =
          (live || resuming) && !isFinished && lastFinalMessageSeq < 0;
        return groups.map((group, index) => {
          if (group.kind === "item") {
            const [key, frame] = group.item;
            return renderRow(key, frame);
          }
          const activity = group.items;
          const summaryRunning = turnLive && index === groups.length - 1;
          const failedCount = activity.filter(([, frame]) => {
            const status = String(frame.data.status ?? "");
            return (
              frame.data.is_error === true ||
              status === "failed" ||
              status === "error"
            );
          }).length;
          return (
            <ChainOfThought
              key={`activity-${activity[0][0]}`}
              title={activitySummaryTitle({
                running: summaryRunning,
                stepCount: activity.length,
                durationSeconds: turnDurationSeconds(
                  activity.map(([, item]) => item),
                ),
                failedCount,
              })}
              status={
                summaryRunning
                  ? "running"
                  : failedCount > 0
                    ? "failed"
                    : "completed"
              }
            >
              {activity.map(([activityKey, activityFrame]) =>
                renderRow(activityKey, activityFrame),
              )}
            </ChainOfThought>
          );
        });
      })()}
      {!isFinished && pendingInputs.length > 0 && (
        <div className="grid min-w-0 max-w-full gap-2">
          {latestPhase === "waiting_for_input_detached" && (
            <Alert>
              <AlertTitle>
                Sandbox is parked while waiting for your response. Choose an option below to resume.
              </AlertTitle>
            </Alert>
          )}
          {pendingInputs.map(([key, frame]) => (
            <ApprovalCard
              key={`pending-${key}`}
              executionId={id}
              request={frame.data}
              onResolved={onResolved}
            />
          ))}
        </div>
      )}
      {!live && fallbackResponse && !hasMessage && (
          <Message from="assistant">
            <MessageContent>
              <MessageResponse>{fallbackResponse}</MessageResponse>
            </MessageContent>
          </Message>
        )}
      {(status === "Reconnecting…" || status === "Activity unavailable") && (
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
    </Trace>
  );
  return inline ? (
    <div className="grid min-w-0 max-w-full gap-2 wrap-anywhere">{content}</div>
  ) : (
    <Conversation className="min-h-0">
      <ConversationContent className="gap-2 wrap-anywhere">
        {content}
      </ConversationContent>
      <ConversationScrollButton />
    </Conversation>
  );
}
