"use client";

import { useEffect, useEffectEvent, useMemo, useRef, useState, type ReactNode } from "react";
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
  StreamingResponse,
} from "@/components/ai-elements/message";
import {
  Reasoning,
  ReasoningTrigger,
  ReasoningContent,
} from "@/components/ai-elements/reasoning";
import { Tool, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { ExecutionFailure } from "@/components/execution-failure";
import { RawEvents } from "./raw-events";

import {
  errorText,
  eventText,
  executionOutcome,
  foldEvent,
  inputTargetLabel,
  isCancelledOutcome,
  isFailedOutcome,
  isInputAnswered,
  isTerminalPhase,
  isWaitingPhase,
  lastInputResponseSeqs,
  normalizeRequestID,
  type EventData,
  type Frame,
  type Progress,
} from "@/lib/execution-events";
import {
  ApprovalCard,
  inputDecisionLabel,
} from "@/components/ai-elements/approval-card";
import { ConnectorApprovalCard } from "@/components/connector-approval-card";
import { connectorRequestId } from "@/lib/connector-approvals";
import { Plan } from "@/components/ai-elements/plan";
import { StatusBadge } from "@/components/status-badge";
import { createHistoryCache, createLimiter } from "@/lib/event-history";
import { MessageFooter } from "@/components/ui/message";
import { createReplayGate } from "@/lib/smooth-text";
import { onClientCacheReset } from "@/lib/gateway-client";
import { isActiveStatus } from "@/lib/status";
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
  compactToolTitle,
  eventSources,
  eventSuites,
  records,
} from "@/lib/ai-elements";
import {
  activityFailureLabel,
  activitySummaryTitle,
  currentActivityLabel,
  isFailedActivity,
  isFailedStep,
  frameDurationSeconds,
  groupActivityRuns,
  runningActivityIndex,
  isTurnActivityType,
  turnDurationSeconds,
} from "@/lib/activity-summary";
import { toolDisplayName } from "@/lib/tool-label";

type EventStream = { id: string; cursor: number; entries: Map<string, Frame>; liveSeqs?: Set<number>; raw?: Frame[] };

// Finished executions never change, so their events are read once and reused.
const history = createHistoryCache<EventStream>(40);
const takeHistorySlot = createLimiter(4);
onClientCacheReset(history.clear);

function useExecutionEvents(id: string, live: boolean, { enabled, cacheable, keepRaw, onEnd }: { enabled: boolean; cacheable: boolean; keepRaw: boolean; onEnd: () => void }) {
  const end = useEffectEvent(onEnd);
  const [rows, setRows] = useState<[string, Frame][]>(() => (cacheable && history.get(id) ? [...history.get(id)!.entries] : []));
  // Sequence numbers of text that arrived while this page was watching. Replayed history is left out.
  const [liveSeqs, setLiveSeqs] = useState<ReadonlySet<number>>(() => new Set());
  const [raw, setRaw] = useState<Frame[]>([]);
  const [loaded, setLoaded] = useState(() => Boolean(cacheable && history.get(id)));
  const [ended, setEnded] = useState(false);
  const [status, setStatus] = useState("");
  const [attempt, setAttempt] = useState(0);
  const streamRef = useRef<EventStream>({ id, cursor: 0, entries: new Map() });
  useEffect(() => {
    if (!enabled) return;
    const cached = cacheable ? history.get(id) : undefined;
    if (cached) {
      streamRef.current = cached;
      const frame = requestAnimationFrame(() => {
        setRows([...cached.entries]);
        setRaw(cached.raw?.slice() ?? []);
        setLoaded(true);
      });
      return () => cancelAnimationFrame(frame);
    }
    history.delete(id);
    const controller = new AbortController();
    const { signal } = controller;
    if (streamRef.current.id !== id) {
      streamRef.current = { id, cursor: 0, entries: new Map() };
    }
    const stream = streamRef.current;
    const arrived = (stream.liveSeqs ??= new Set());
    const commit = () => {
      setRows([...stream.entries]);
      if (stream.raw) setRaw(stream.raw.slice());
      setLiveSeqs((current) => (current.size === arrived.size ? current : new Set(arrived)));
    };
    let timer: number | undefined;
    let paint: number | undefined;
    let failures = 0;
    async function read() {
      let ended = false;
      let release: (() => void) | undefined;
      let openedAt: number | undefined;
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
        setStatus("");
        setEnded(false);
        openedAt = performance.now();
        const isReplay = createReplayGate(openedAt);
        const parser = createParser({
          onEvent(event) {
            if (event.event === "end") {
              ended = true;
              if (paint !== undefined) {
                cancelAnimationFrame(paint);
                paint = undefined;
              }
              commit();
              setEnded(true);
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
            if (keepRaw) (stream.raw ??= []).push(frame);
            if (live && !isReplay(performance.now()) && frame.type === "message") arrived.add(frame.seq);
            if (paint === undefined)
              paint = requestAnimationFrame(() => {
                paint = undefined;
                commit();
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
          setLoaded(true);
          if (cacheable && ended) history.set(id, stream);
          if (live) end();
          return;
        }
      } catch {
        if (signal.aborted) return;
      } finally {
        release?.();
      }
      // A quiet stream still closes after 10 minutes. A connection that stayed open worked.
      if (openedAt !== undefined && performance.now() - openedAt >= 30_000) failures = 0;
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
  }, [id, live, enabled, cacheable, keepRaw, attempt]);
  return { rows, raw, loaded, liveSeqs, ended, status, retry: () => setAttempt((n) => n + 1) };
}

const controlErrorTitles: Record<string, string> = {
  input_response: "Could not send the reply",
  steer: "Could not steer the agent",
  cancel: "Could not cancel the run",
  parse_control_frame: "Could not read a control message",
};

function timelineNotice(type: string, data: EventData) {
  const message =
    errorText(data.message ?? data.error ?? data.text) ??
    eventText(data.message ?? data.error ?? data.text ?? type);
  if (type === "warning" && data.code === "resume_unsupported") {
    return {
      title: "Previous session was not restored",
      description:
        errorText(data.message) ??
        "This agent started a new session because the previous one cannot be resumed.",
    };
  }
  const action = typeof data.action === "string" ? data.action : "";
  if (type === "error" && action) {
    return {
      title: controlErrorTitles[action] ?? "Control action failed",
      description: message,
    };
  }
  return { title: message };
}

// Appears only after streamed text has been quiet for a while.
function PauseHint({ seq }: { seq: number }) {
  const [quietSeq, setQuietSeq] = useState(-1);
  useEffect(() => {
    const timer = window.setTimeout(() => setQuietSeq(seq), 2500);
    return () => window.clearTimeout(timer);
  }, [seq]);
  if (quietSeq !== seq) return null;
  return (
    <TraceLine status="running">
      <TraceTitle>Working…</TraceTitle>
    </TraceLine>
  );
}

export function ExecutionActivity({
  id,
  live,
  inline = false,
  initialStatus,
  errorMessage,
  fallbackResponse,
  onSuggestion,
  debugDetails = false,
  onEnd,
  defer = false,
  footer,
}: {
  id: string;
  live: boolean;
  inline?: boolean;
  initialStatus?: string;
  errorMessage?: string;
  fallbackResponse?: string;
  onSuggestion?: (text: string) => void;
  debugDetails?: boolean;
  // Runs when a live stream ends. Defaults to refreshing the page.
  onEnd?: () => void;
  // Waits until a finished turn scrolls near the viewport before reading its events.
  defer?: boolean;
  // Shown under an inline turn. While the turn runs, the same space holds its progress.
  footer?: ReactNode;
}) {
  const router = useRouter();
  const ref = useRef<HTMLDivElement>(null);
  const [seen, setSeen] = useState(!defer);
  const [resume, setResume] = useState<{ mode: string; after: number }>();
  const resuming = !!resume && resume.mode !== "conflict";
  const following = live || resuming;
  const cacheable = !following && !isActiveStatus(initialStatus) && !isWaitingPhase(initialStatus);
  const enabled = seen || !cacheable;
  useEffect(() => {
    const node = ref.current;
    if (enabled || !node) return;
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) setSeen(true);
    }, {
      // The margin only reaches past the edges of the element that scrolls.
      root: node.closest("[data-slot=message-scroller-viewport]"),
      rootMargin: "600px 0px",
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [enabled]);
  const { rows, raw, loaded, liveSeqs, ended, status, retry } = useExecutionEvents(id, following, { enabled, cacheable, keepRaw: debugDetails, onEnd: onEnd ?? router.refresh });
  const {
    responseSeqs,
    inputLabels,
    hasVisibleContent,
    hasMessage,
    latestPhase,
    progress,
    lastError,
    hasRows,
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
    let reached: Progress | undefined;
    let error: string | undefined;
    let anyRow = false;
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
      if (!["status", "log", "usage", "context"].includes(t)) anyRow = true;
      if (t === "error") error = errorText(f.data.message ?? f.data.error ?? f.data.text) ?? error;
      if (t === "message") {
        sawMessage = true;
        if ((f.data.final || f.data.done) && f.seq > finalMsgSeq) {
          finalMsgSeq = f.seq;
        }
      } else if (t === "status") {
        phase = f.data.phase;
        reached = f.progress;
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
      progress: reached,
      lastError: error,
      hasRows: anyRow,
      lastFinalMessageSeq: finalMsgSeq,
      firstFileChangeKey: firstFileKey,
      groupedFileChanges: fileChanges,
      pendingInputs: pending,
    };
  }, [rows]);

  const onResolved = (mode: string) => {
    history.delete(id);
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
  const outcome = executionOutcome(initialStatus, progress);
  const failed = isFailedOutcome(outcome);
  const cancelled = isCancelledOutcome(outcome);
  const isTerminalFailure = failed || cancelled;
  const terminalOutcome = failed ? "failed" : "cancelled";
  const stopped = isFinished && !resuming && isTerminalFailure;
  // Wait for the history, so the summary does not claim there was no activity too early.
  const settled = loaded || status === "Activity unavailable" || (live && isTerminalPhase(latestPhase));
  const noActivity = settled && !hasRows && !(inline && fallbackResponse);
  const failureMessage = errorMessage || progress?.error;
  // An error event in the timeline already says the same thing.
  const shownInline = Boolean(lastError && (!failureMessage || failureMessage.includes(lastError) || lastError.includes(failureMessage)));
  const showFailure = stopped && settled && (failed ? !shownInline : !inline && noActivity);
  const failureNote = !noActivity || status
    ? undefined
    : cancelled
      ? "It was canceled before the agent produced any activity."
      : progress?.stage === "waking" || progress?.stage === "starting"
        ? "The agent never started, so there is no activity to show."
        : "The agent produced no activity.";
  const failure = showFailure && (
    <ExecutionFailure
      id={id}
      outcome={outcome}
      stage={progress?.stage}
      message={failureMessage}
      note={failureNote}
      lazy={inline}
      className={inline ? "max-w-2xl" : undefined}
    />
  );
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
      {!rows.length && initialStatus && !inline && !isFinished && (
        <StatusBadge status={initialStatus} />
      )}
      {!inline && isFinished && !isTerminalFailure && noActivity && !status && (
        <Empty className="py-8">
          <EmptyHeader>
            <EmptyTitle>No activity recorded</EmptyTitle>
            <EmptyDescription>Check Logs for output from this execution.</EmptyDescription>
          </EmptyHeader>
        </Empty>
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
            // Once a run ends, the page header or the turn shows its outcome.
            if (isFinished && !resuming) return null;
            if (
              inline &&
              phase &&
              [
                "finished",
                "completed",
                "succeeded",
                "failed",
                "cancelled",
                "running",
                "starting",
                "waking",
                "verifying",
              ].includes(phase)
            )
              return null;
            return <StatusBadge key={key} status={phase} />;
          }
          case "message":
            return (
              <Message key={key} from="assistant">
                <MessageContent>
                  <StreamingResponse
                    text={d.text ?? ""}
                    live={liveSeqs.has(seq)}
                    done={Boolean(d.final || d.done) || ended || !following || isFinished}
                  />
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
              d.is_error || d.isError || d.error || d.status === "failed"
                ? "failed"
                : d.status || "running";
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
                ? isTerminalFailure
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
                      : toolStatus === "cancelled"
                        ? "cancelled"
                        : "input-available";
            const toolRunning = [
              "running",
              "pending",
              "inProgress",
              "in_progress",
              "awaiting_approval",
            ].includes(toolStatus);
            const toolName = toolDisplayName(d.name);
            return (
              <Tool
                key={key}
                hasOutput={toolBlocks.length > 0}
                running={toolRunning}
                failed={toolStatus === "failed" || Boolean(d.is_error)}
              >
                <ToolHeader
                  title={toolName.label || d.name}
                  rawTitle={toolName.raw || d.name}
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
                        <CodeBlockContent wrap className="max-h-64 wrap-break-word">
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
          case "chain_of_thought": {
            const steps = activitySteps(d.steps);
            return (
              <ChainOfThought
                key={key}
                id={`${id}:${key}`}
                defaultOpen={!inline}
                title={String(d.title ?? "Activity")}
                status={d.status}
                failure={activityFailureLabel(
                  steps.filter((step) => isFailedStep(step.status)).length,
                  isFailedStep(d.status),
                )}
              >
                {steps.map((step, i) => (
                  <Task key={i} {...step} />
                ))}
              </ChainOfThought>
            );
          }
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
          case "error": {
            const notice = timelineNotice(type, d);
            return (
              <Alert
                key={key}
                variant={type === "error" ? "destructive" : "warning"}
              >
                <AlertTitle className="min-w-0 whitespace-pre-wrap wrap-anywhere">
                  {notice.title}
                </AlertTitle>
                {notice.description ? (
                  <AlertDescription className="min-w-0 whitespace-pre-wrap wrap-anywhere">
                    {notice.description}
                  </AlertDescription>
                ) : null}
              </Alert>
            );
          }
          default:
            // Plain stdout/stderr and unknown event payloads remain available
            // from the task detail page, keeping the chat timeline focused.
            return null;
        }
        };
        const groups = groupActivityRuns(
          rows,
          ([, frame]) => isTurnActivityType(frame.type),
          ([key, frame]) => renderRow(key, frame) == null,
        );
        const lastActivity = groups.findLastIndex((group) => group.kind === "activity");
        // Some agents mark every message final, so only the turn's own state ends live work.
        const runningActivity = (live || resuming) && !isFinished ? runningActivityIndex(groups, ([, frame]) => frame) : -1;
        const runFailed = isFinished && !resuming && failed;
        return groups.map((group, index) => {
          if (group.kind === "item") {
            const [key, frame] = group.item;
            return renderRow(key, frame);
          }
          const activity = group.items;
          const frames = activity.map(([, item]) => item);
          const summaryRunning = index === runningActivity;
          const failure = activityFailureLabel(
            frames.filter(isFailedActivity).length,
            runFailed && index === lastActivity,
          );
          const current = summaryRunning ? currentActivityLabel(frames) : undefined;
          return (
            <ChainOfThought
              key={`activity-${activity[0][0]}`}
              id={`${id}:activity-${activity[0][0]}`}
              defaultOpen={!inline}
              title={activitySummaryTitle({
                running: summaryRunning,
                stepCount: activity.length,
                durationSeconds: turnDurationSeconds(frames),
              })}
              status={summaryRunning ? "running" : "completed"}
              current={current && compactToolTitle(current)}
              failure={failure}
            >
              {activity.map(([activityKey, activityFrame]) =>
                renderRow(activityKey, activityFrame),
              )}
            </ChainOfThought>
          );
        });
      })()}
      {!isFinished && (pendingInputs.length > 0 || isWaitingPhase(latestPhase) || isWaitingPhase(initialStatus)) && (
        <div className="grid min-w-0 max-w-full gap-2">
          {latestPhase === "waiting_for_input_detached" && pendingInputs.some(([, frame]) => !connectorRequestId(normalizeRequestID(frame.data.request_id ?? frame.data.requestId))) && (
            <Alert>
              <AlertTitle>
                Sandbox is parked while waiting for your response. Choose an option below to resume.
              </AlertTitle>
            </Alert>
          )}
          <ConnectorApprovalCard
            executionId={id}
            requestIds={pendingInputs.flatMap(([, frame]) => {
              const requestId = normalizeRequestID(frame.data.request_id ?? frame.data.requestId);
              return requestId ? [requestId] : [];
            })}
            waiting={isWaitingPhase(latestPhase) || isWaitingPhase(initialStatus) || pendingInputs.some(([, frame]) => Boolean(connectorRequestId(normalizeRequestID(frame.data.request_id ?? frame.data.requestId))))}
            onResolved={() => onResolved("approval")}
          />
          {pendingInputs.filter(([, frame]) => !connectorRequestId(normalizeRequestID(frame.data.request_id ?? frame.data.requestId))).map(([key, frame]) => (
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
      {inline && failure}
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
  if (inline) {
    const body = <div ref={ref} className="grid min-h-6 min-w-0 max-w-full gap-2 wrap-anywhere [&_[data-slot=trace-line]]:text-sm">{content}</div>;
    if (!live) return <>{body}{footer}</>;
    const last = rows.findLast(([, f]) => f.type === "message" || isTurnActivityType(f.type) || f.type === "input_required");
    const working = hasVisibleContent && !waking && !isFinished && !status && pendingInputs.length === 0 && !isWaitingPhase(latestPhase);
    return (
      <>
        {body}
        <MessageFooter role="status" className="min-h-7 px-0">
          {working && latestPhase === "verifying" ? (
            <TraceLine status="running">
              <TraceTitle>{workingLabel}</TraceTitle>
            </TraceLine>
          ) : working && !ended && last?.[1].type === "message" ? (
            <PauseHint seq={last[1].seq} />
          ) : null}
        </MessageFooter>
      </>
    );
  }
  const timeline = !failure || hasRows || Boolean(status);
  // A live run follows its newest entry. A finished run reads from the top in one scrolling column.
  const follow = following && !isFinished;
  return (
    <div className="-m-1 flex min-h-0 flex-col gap-3 p-1 h-[calc(100%+0.5rem)] overflow-y-auto">
      {failure && <div className="shrink-0">{failure}</div>}
      {timeline && (
        <Conversation className={follow ? "min-h-32 flex-1 rounded-lg border" : "h-auto min-h-32 flex-auto shrink-0 rounded-lg border *:data-[slot=message-scroller-viewport]:h-auto *:data-[slot=message-scroller-viewport]:overflow-visible *:data-[slot=message-scroller-viewport]:overscroll-auto *:data-[slot=message-scroller-viewport]:contain-none"}>
          <ConversationContent className="gap-2 wrap-anywhere">
            {content}
          </ConversationContent>
          {follow && <ConversationScrollButton />}
        </Conversation>
      )}
      {debugDetails && raw.length > 0 && <RawEvents events={raw} bounded={follow} />}
    </div>
  );
}
