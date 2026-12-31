"use client";

import Link from "next/link";
import {
  ArrowSquareOutIcon,
  ArrowUpIcon,
  CheckIcon,
  CopyIcon,
  InfoIcon,
  StopIcon,
} from "@phosphor-icons/react";
import {
  useActionState,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";

import { Buddy } from "@/components/buddy";
import { StatusBadge } from "@/components/status-badge";
import { readGatewayError } from "@/lib/gateway-error";
import { ExecutionActivity } from "@/app/(console)/executions/execution-activity";
import { traceStatus, isActiveStatus, statusPresentation } from "@/lib/status";
import { MarkdownContent } from "@/components/markdown-content";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  PromptInput,
  PromptInputBody,
  PromptInputTextarea,
  PromptInputActions,
  PromptInputButton,
} from "@/components/ai-elements/prompt-input";
import { Suggestion } from "@/components/ai-elements/suggestion";
import { Marker, MarkerContent } from "@/components/ui/marker";
import {
  Message,
  MessageContent,
  MessageFooter,
} from "@/components/ui/message";
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@/components/ui/message-scroller";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

const chatColumn = "mx-auto w-full max-w-3xl px-1 sm:px-0 lg:max-w-4xl";

export type ThreadTurn = {
  taskId: string;
  prompt: string;
  response?: string | null;
  status: string;
  executionStatus?: string | null;
  executionId?: string | null;
  completedAt?: string | null;
  createdAt?: string | null;
};

const emptySuggestions = [
  "Summarize what we have done so far",
  "What should I try next?",
  "Continue from the last failure",
  "List open risks in this thread",
];

function MessageAction({
  label,
  children,
  ...props
}: ComponentProps<typeof Button> & { label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={label}
            {...props}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>
        <p>{label}</p>
      </TooltipContent>
    </Tooltip>
  );
}

function CopyMessageAction({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timeout = window.setTimeout(() => setCopied(false), 2000);
    return () => window.clearTimeout(timeout);
  }, [copied]);

  return (
    <MessageAction
      label={copied ? "Copied" : "Copy"}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(true);
        } catch {
          toast.add({ title: "Could not copy", type: "error" });
        }
      }}
    >
      {copied ? <CheckIcon /> : <CopyIcon />}
    </MessageAction>
  );
}

function ThreadComposer({
  threadId,
  draft,
  onDraftChange,
  disabled,
  busyTaskId,
  onRefresh,
}: {
  threadId: string;
  draft: string;
  onDraftChange: (value: string) => void;
  disabled?: boolean;
  busyTaskId?: string;
  onRefresh: (change?: "sent") => Promise<void>;
}) {
  const formRef = useRef<HTMLFormElement>(null);
  const wasPending = useRef(false);
  const [stopping, setStopping] = useState(false);
  const submission = useRef<{ payload: string; key: string } | null>(null);
  const [state, action, pending] = useActionState(
    async (
      _previous: { error: string } | null,
      formData: FormData,
    ): Promise<{ error: string } | null> => {
      const payload = JSON.stringify({
        threadId,
        prompt: String(formData.get("prompt") ?? "").trim(),
      });
      const key =
        submission.current?.payload === payload
          ? submission.current.key
          : crypto.randomUUID();
      submission.current = { payload, key };
      try {
        const response = await fetch("/api/gateway/tasks", {
          method: "POST",
          headers: {
            "content-type": "application/json",
            "idempotency-key": key,
          },
          body: payload,
        });
        if (!response.ok) throw new Error(await readGatewayError(response));
        submission.current = null;
        await onRefresh("sent");
        return null;
      } catch (cause) {
        return {
          error:
            cause instanceof Error ? cause.message : "Could not send message",
        };
      }
    },
    null,
  );
  const canSend = draft.trim().length > 0 && !pending && !disabled;

  useEffect(() => {
    if (pending) {
      wasPending.current = true;
      return;
    }
    if (!wasPending.current) return;
    wasPending.current = false;
    if (state?.error) {
      return;
    }
    onDraftChange("");
  }, [pending, state, onDraftChange]);

  return (
    <PromptInput
      ref={formRef}
      action={action}
      className="w-full"
      id="thread-composer"
      noValidate
    >
      <input type="hidden" name="threadId" value={threadId} />
      <PromptInputBody>
        <PromptInputTextarea
          id="thread-prompt"
          name="prompt"
          required
          rows={1}
          maxLength={20000}
          value={draft}
          onChange={(event) => onDraftChange(event.target.value)}
          placeholder="Next message"
          disabled={pending}
          aria-label="Next message"
          className="min-h-14 px-4 pt-3.5 pb-2 md:text-sm"
          onKeyDown={(event) => {
            if (
              event.key === "Enter" &&
              !event.shiftKey &&
              !event.nativeEvent.isComposing
            ) {
              event.preventDefault();
              if (canSend) formRef.current?.requestSubmit();
            }
          }}
        />
        <PromptInputActions align="block-end" className="p-2">
          {state?.error ? (
            <Alert variant="destructive" className="mr-auto max-w-sm">
              <AlertDescription>{state.error}</AlertDescription>
            </Alert>
          ) : null}
          {busyTaskId ? (
            <PromptInputButton
              type="button"
              variant="outline"
              size="icon-sm"
              disabled={stopping}
              className="ml-auto"
              aria-label={stopping ? "Stopping" : "Stop"}
              onClick={async () => {
                setStopping(true);
                try {
                  const res = await fetch(
                    `/api/gateway/tasks/${encodeURIComponent(busyTaskId)}`,
                    { method: "DELETE" },
                  );
                  if (!res.ok) throw new Error(await readGatewayError(res));
                  await onRefresh();
                } catch (cause) {
                  toast.add({
                    title: "Could not stop turn",
                    description: String(cause),
                    type: "error",
                  });
                } finally {
                  setStopping(false);
                }
              }}
            >
              {stopping ? <Spinner /> : <StopIcon weight="fill" />}
              <span className="sr-only">{stopping ? "Stopping" : "Stop"}</span>
            </PromptInputButton>
          ) : (
            <PromptInputButton
              type="submit"
              variant="default"
              size="icon-sm"
              disabled={!canSend}
              className="ml-auto"
              aria-label={pending ? "Sending" : "Send"}
            >
              {pending ? <Spinner /> : <ArrowUpIcon />}
              <span className="sr-only">{pending ? "Sending" : "Send"}</span>
            </PromptInputButton>
          )}
        </PromptInputActions>
      </PromptInputBody>
    </PromptInput>
  );
}

// A check mark is enough for success. Every other state is spelled out.
function TurnStatus({ status }: { status: string }) {
  const done = statusPresentation(status).kind === "success";
  return <StatusBadge quiet iconOnly={done} status={status} className="text-xs text-muted-foreground" />;
}

function turnTraceStatus(status: string) {
  return traceStatus(status);
}

export function ThreadChat({
  threadId,
  agentName,
  archived,
  turns,
  details,
  header,
  headerActions,
  notice,
  unloaded,
  onRefresh,
}: {
  threadId: string;
  agentName?: string | null;
  archived: boolean;
  turns: ThreadTurn[];
  details: ReactNode;
  header: ReactNode;
  headerActions?: ReactNode;
  notice?: ReactNode;
  // A saved change that has not loaded yet. Sending waits so a message is not sent twice.
  unloaded?: "sent" | "changed";
  onRefresh: (change?: "sent") => Promise<void>;
}) {
  const [draft, setDraft] = useState("");
  const assistant = agentName?.trim() || "Assistant";
  const busyTurn = turns.find((turn) => {
    const status = turn.status.toLowerCase();
    return !turn.completedAt && isActiveStatus(status);
  });

  return (
    <MessageScrollerProvider autoScroll>
      <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
        <div className={cn(chatColumn, "flex shrink-0 items-center justify-between gap-3 border-b pb-3")}>
          <div className="min-w-0 flex-1">{header}</div>
          <div className="flex shrink-0 items-center gap-2">
            {headerActions}
            <Sheet>
              <SheetTrigger
                render={
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="shrink-0"
                    aria-label="Thread details"
                  />
                }
              >
                <InfoIcon data-icon="inline-start" aria-hidden="true" />
                <span className="hidden sm:inline">Details</span>
              </SheetTrigger>
              <SheetContent className="w-[min(24rem,calc(100vw-1rem))] max-w-none overflow-y-auto p-0 sm:max-w-none">
                <SheetHeader className="border-b">
                  <SheetTitle>Thread details</SheetTitle>
                </SheetHeader>
                <div className="p-4">{details}</div>
              </SheetContent>
            </Sheet>
          </div>
        </div>

        <div className="relative min-h-0 flex-1 overflow-hidden">
          {turns.length === 0 ? (
            <Empty className="h-full border-0">
              <EmptyHeader className="items-center">
                <Buddy mood={archived ? "sleeping" : "idle"} interactive={!archived} className="mb-2 h-28" />
                <EmptyTitle className="text-base">
                  {archived ? "No turns recorded" : "Start the thread"}
                </EmptyTitle>
                <EmptyDescription>
                  {archived
                    ? "This archived thread has no recorded messages."
                    : "Send a message, or pick a suggestion below."}
                </EmptyDescription>
              </EmptyHeader>
              {archived ? null : (
                <div data-stagger className="flex max-w-xl flex-wrap justify-center gap-2">
                  {emptySuggestions.map((suggestion) => (
                    <Suggestion
                      key={suggestion}
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0"
                      onClick={() => setDraft(suggestion)}
                    >
                      {suggestion}
                    </Suggestion>
                  ))}
                </div>
              )}
            </Empty>
          ) : (
            <MessageScroller className="h-full min-h-0">
              <MessageScrollerViewport className="h-full">
                <MessageScrollerContent
                  aria-busy={Boolean(busyTurn)}
                  className={cn(chatColumn, "gap-5 py-3 [&_.typeset-markdown]:[--typeset-leading:1.65] [&_.typeset-markdown]:[--typeset-size:0.8125rem]")}
                >
                  {turns.map((turn, index) => (
                    <MessageScrollerItem
                      key={`${turn.taskId}-${index}`}
                      messageId={turn.taskId}
                      scrollAnchor={index === turns.length - 1}
                      className="flex flex-col gap-3"
                    >
                      <Message align="end">
                        <MessageContent className="max-w-[min(100%,36rem)] gap-2">
                          <Bubble align="end" variant="muted">
                            <BubbleContent className="px-3 text-sm">
                              <MarkdownContent
                                content={turn.prompt}
                                className="max-w-none text-sm leading-relaxed"
                              />
                            </BubbleContent>
                          </Bubble>
                          <MessageFooter className="opacity-100 sm:opacity-0 sm:transition-opacity sm:group-focus-within/message:opacity-100 sm:group-hover/message:opacity-100">
                            <CopyMessageAction text={turn.prompt} />
                          </MessageFooter>
                        </MessageContent>
                      </Message>

                      <Message>
                        <MessageContent className="gap-3">
                          <div className="flex items-center gap-2 text-xs text-muted-foreground">
                            <span className="font-medium text-foreground">
                              {assistant}
                            </span>
                            <TurnStatus status={turn.executionStatus || turn.status} />
                            <Button
                              nativeButton={false}
                              variant="ghost"
                              size="xs"
                              className="ml-auto h-auto px-0 text-muted-foreground"
                              render={
                                <Link
                                  prefetch={false}
                                  href={`/tasks/${encodeURIComponent(turn.taskId)}`}
                                />
                              }
                            >
                              <ArrowSquareOutIcon data-icon="inline-start" />
                              Open task
                            </Button>
                          </div>

                          {turn.executionId ? (
                            <ExecutionActivity
                                key={turn.executionId}
                                id={turn.executionId}
                                live={turn === busyTurn}
                                inline
                                defer={index < turns.length - 2}
                                onEnd={onRefresh}
                                initialStatus={turn.executionStatus || turn.status}
                                fallbackResponse={turn.response ?? undefined}
                                onSuggestion={setDraft}
                                footer={turn.response ? (
                                  <MessageFooter className="px-0 opacity-70 transition-opacity hover:opacity-100">
                                    <CopyMessageAction text={turn.response} />
                                  </MessageFooter>
                                ) : null}
                              />
                          ) : turn.response ? (
                            <>
                              <MarkdownContent
                                content={turn.response}
                                className="max-w-none"
                              />
                              <MessageFooter className="px-0 opacity-100 sm:opacity-0 sm:transition-opacity sm:group-focus-within/message:opacity-100 sm:group-hover/message:opacity-100">
                                <CopyMessageAction text={turn.response} />
                              </MessageFooter>
                            </>
                          ) : (
                            <Marker role="status">
                              <MarkerContent className="inline-flex items-center gap-2">
                                {turnTraceStatus(turn.status) === "running" ? (
                                  <>
                                    <Spinner />
                                    {assistant} is working…
                                  </>
                                ) : (
                                  <>No response</>
                                )}
                              </MarkerContent>
                            </Marker>
                          )}
                        </MessageContent>
                      </Message>
                    </MessageScrollerItem>
                  ))}
                </MessageScrollerContent>
              </MessageScrollerViewport>
              <MessageScrollerButton />
            </MessageScroller>
          )}
        </div>

        {notice && <div className={cn(chatColumn, "shrink-0 pt-3")}>{notice}</div>}

        {archived ? null : (
          <div
            className={cn(
              chatColumn,
              "flex shrink-0 flex-col gap-2 p-1 pt-3",
            )}
          >
            <ThreadComposer
              threadId={threadId}
              draft={draft}
              disabled={Boolean(busyTurn) || unloaded === "sent"}
              busyTaskId={busyTurn?.taskId}
              onDraftChange={setDraft}
              onRefresh={onRefresh}
            />
          </div>
        )}
      </div>
    </MessageScrollerProvider>
  );
}
