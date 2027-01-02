"use client";

import { resettableForm, useFormSubmitted } from "@/components/resettable-form";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { CaretDownIcon } from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import type { Thread } from "@/app/(console)/threads/thread-state";
import { LoadError } from "@/components/load-error";
import { StatusBadge } from "@/components/status-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { agentChoices } from "@/lib/agent-choices";
import { readGatewayError } from "@/lib/gateway-error";
import { LocalTime, RelativeTime } from "@/components/local-time";
import {
  SCHEDULE_PRESETS,
  concurrencyLabel,
  describeCron,
  presetForCron,
  startingDeadline,
  timezoneItems,
  type Schedule,
} from "@/lib/schedule";

const NONE = "__none__";
const concurrencyItems = [
  { value: "Allow", label: "Allow" },
  { value: "Forbid", label: "Forbid" },
  { value: "Replace", label: "Replace" },
];

type FormState = {
  name: string;
  agentId: string;
  threadId: string;
  workspaceName: string;
  prompt: string;
  cronExpr: string;
  timezone: string;
  active: boolean;
  concurrencyPolicy: string;
  preWakeSeconds: string;
  startingDeadlineSeconds: string;
};

function threadLabel(thread: Thread | undefined, threadId: string) {
  return thread?.title?.trim() || threadId;
}

function fromSchedule(schedule?: Schedule, defaultAgentId = ""): FormState {
  return {
    name: schedule?.name ?? "",
    agentId: schedule?.agentId ?? defaultAgentId,
    threadId: schedule?.threadId ?? "",
    workspaceName: schedule?.workspaceName ?? "",
    prompt: schedule?.prompt ?? "",
    cronExpr: schedule?.cronExpr ?? "0 9 * * *",
    timezone: schedule?.timezone || "UTC",
    active: schedule ? !schedule.suspended : true,
    concurrencyPolicy: schedule?.concurrencyPolicy || "Forbid",
    preWakeSeconds: String(schedule?.preWakeSeconds ?? 45),
    startingDeadlineSeconds: schedule?.startingDeadlineSeconds
      ? String(schedule.startingDeadlineSeconds)
      : "",
  };
}

const noThreads: Thread[] = [];

export const ScheduleForm = resettableForm(ScheduleFormFields);

function ScheduleFormFields({
  schedule,
  defaultAgentId = "",
  namespace = "",
}: {
  schedule?: Schedule;
  namespace?: string;
  defaultAgentId?: string;
}) {
  const router = useRouter();
  const submitted = useFormSubmitted();
  const editing = Boolean(schedule);
  const savedAgentId = schedule?.agentId ?? "";
  const [form, setForm] = useState<FormState>(() => fromSchedule(schedule, defaultAgentId));
  const [agents, setAgents] = useState<Agent[]>();
  // Threads are read once per agent for the life of the form.
  const [threadsByAgent, setThreadsByAgent] = useState<Record<string, Thread[]>>({});
  const [threadsError, setThreadsError] = useState<{ agentId: string; message: string }>();
  const threadsFailure = threadsError?.agentId === form.agentId ? threadsError.message : "";
  const threads = form.agentId && !threadsFailure ? threadsByAgent[form.agentId] : noThreads;
  const [resolvedThread, setResolvedThread] = useState<Thread | null>(null);
  const [resolvedThreadId, setResolvedThreadId] = useState("");
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(
    Boolean(schedule && (schedule.concurrencyPolicy !== "Forbid" || schedule.preWakeSeconds !== 45 || schedule.startingDeadlineSeconds)),
  );

  useEffect(() => {
    const controller = new AbortController();
    gatewayClientFetch("/api/gateway/agents", { cache: "no-store", signal: controller.signal })
      .then(async (agentResponse) => {
        if (!agentResponse.ok) throw new Error(await readGatewayError(agentResponse));
        const agentBody = (await agentResponse.json()) as { agents?: Agent[]; items?: Agent[] };
        const choices = agentChoices(agentBody.agents ?? agentBody.items ?? [], namespace, savedAgentId);
        setAgents(choices);
        setForm((current) => ({
          ...current,
          agentId: choices.some((agent) => agent.id === current.agentId) ? current.agentId : choices[0]?.id ?? "",
        }));
        setLoadError("");
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setLoadError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [namespace, savedAgentId]);

  const loadedThreads = threadsByAgent[form.agentId];
  useEffect(() => {
    const agentId = form.agentId;
    if (!agentId || loadedThreads || threadsFailure) return;
    const controller = new AbortController();
    const store = (next: Thread[]) => {
      if (!controller.signal.aborted) setThreadsByAgent((current) => ({ ...current, [agentId]: next }));
    };
    const query = new URLSearchParams({ limit: "100", agentId });
    gatewayClientFetch(`/api/gateway/threads?${query}`, { cache: "no-store", signal: controller.signal })
      .then(async (threadResponse) => {
        if (!threadResponse.ok) throw new Error(await readGatewayError(threadResponse));
        const threadBody = (await threadResponse.json()) as { threads?: Thread[] };
        store((threadBody.threads ?? []).filter((thread) => !thread.agentId || thread.agentId === agentId));
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setThreadsError({ agentId, message: cause instanceof Error ? cause.message : String(cause) });
      });
    return () => controller.abort();
  }, [form.agentId, loadedThreads, threadsFailure]);

  useEffect(() => {
    if (!form.threadId || !threads) return;
    if (threads.some((thread) => thread.id === form.threadId)) return;
    if (resolvedThreadId === form.threadId) return;
    const controller = new AbortController();
    const threadId = form.threadId;
    gatewayClientFetch(`/api/gateway/threads/${encodeURIComponent(threadId)}`, {
      cache: "no-store",
      signal: controller.signal,
    })
      .then(async (threadResponse) => {
        if (controller.signal.aborted) return;
        if (!threadResponse.ok) {
          setResolvedThread(null);
          setResolvedThreadId(threadId);
          return;
        }
        const body = (await threadResponse.json()) as { thread?: Thread };
        if (controller.signal.aborted) return;
        setResolvedThread(body.thread?.id === threadId ? body.thread : null);
        setResolvedThreadId(threadId);
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setResolvedThread(null);
          setResolvedThreadId(threadId);
        }
      });
    return () => controller.abort();
  }, [form.threadId, threads, resolvedThreadId]);

  const agentItems = useMemo(
    () => (agents ?? []).map((agent) => ({ value: agent.id, label: agent.name })),
    [agents],
  );
  const agentThreads = useMemo(
    () => (threads ?? []).filter((thread) => !thread.agentId || thread.agentId === form.agentId),
    [threads, form.agentId],
  );
  const listedThread = agentThreads.find((thread) => thread.id === form.threadId);
  const selectedThread =
    listedThread ??
    (resolvedThreadId === form.threadId ? resolvedThread ?? undefined : undefined);
  const threadLookupPending = Boolean(
    form.threadId && (!threads || (!listedThread && resolvedThreadId !== form.threadId)),
  );
  const selectedThreadLabel = form.threadId
    ? threadLookupPending
      ? ""
      : threadLabel(selectedThread, form.threadId)
    : "";
  const threadItems = useMemo(() => {
    const items = [{ value: NONE, label: "None" }];
    for (const thread of agentThreads) {
      items.push({ value: thread.id, label: threadLabel(thread, thread.id) });
    }
    if (form.threadId && !items.some((item) => item.value === form.threadId) && !threadLookupPending) {
      items.push({ value: form.threadId, label: selectedThreadLabel || form.threadId });
    }
    return items;
  }, [agentThreads, form.threadId, selectedThreadLabel, threadLookupPending]);
  const zones = useMemo(() => timezoneItems(), []);
  const preset = presetForCron(form.cronExpr);
  const selectedAgent = agents?.find((agent) => agent.id === form.agentId);

  function update<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((current) => ({ ...current, [key]: value }));
  }

  async function save(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const name = form.name.trim();
    const prompt = form.prompt.trim();
    const cronExpr = form.cronExpr.trim();
    if (!name || !form.agentId || !prompt || !cronExpr) {
      toast.add({ title: "Name, agent, prompt, and cron expression are required", type: "error" });
      return;
    }
    const preWakeSeconds = Number(form.preWakeSeconds);
    if (!Number.isInteger(preWakeSeconds) || preWakeSeconds < 0 || preWakeSeconds > 600) {
      toast.add({ title: "Pre-wake seconds must be between 0 and 600", type: "error" });
      return;
    }
    const deadline = form.startingDeadlineSeconds.trim();
    const startingDeadlineSeconds = deadline ? Number(deadline) : undefined;
    if (deadline && (!Number.isInteger(startingDeadlineSeconds) || (startingDeadlineSeconds ?? 0) <= 0)) {
      toast.add({ title: "Starting deadline seconds must be greater than 0", type: "error" });
      return;
    }
    setBusy(true);
    try {
      const payload = {
        name,
        agentId: form.agentId,
        prompt,
        cronExpr,
        timezone: form.timezone || "UTC",
        workspaceName: form.workspaceName.trim(),
        concurrencyPolicy: form.concurrencyPolicy || "Forbid",
        preWakeSeconds,
        suspended: !form.active,
        ...(form.threadId ? { threadId: form.threadId } : editing ? { threadId: "" } : {}),
        ...startingDeadline(startingDeadlineSeconds, editing),
      };
      const response = await gatewayClientFetch(
        editing ? `/api/gateway/schedules/${encodeURIComponent(schedule!.id)}` : "/api/gateway/schedules",
        {
          method: editing ? "PATCH" : "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify(payload),
        },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: editing ? "Schedule updated" : "Schedule created", type: "success" });
      submitted();
      router.push("/schedules");
      router.refresh();
    } catch (cause) {
      toast.add({
        title: editing ? "Could not update schedule" : "Could not create schedule",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!schedule) return;
    setBusy(true);
    try {
      const response = await gatewayClientFetch(`/api/gateway/schedules/${encodeURIComponent(schedule.id)}`, {
        method: "DELETE",
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: "Schedule deleted", type: "success" });
      setDeleteOpen(false);
      submitted();
      router.push("/schedules");
      router.refresh();
    } catch (cause) {
      toast.add({
        title: "Could not delete schedule",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
      setBusy(false);
    }
  }

  if (loadError) {
    return <LoadError title="Could not load agents" message={loadError} onRetry={() => window.location.reload()} />;
  }

  return (
    <form onSubmit={(event) => void save(event)} className="grid min-w-0 gap-6 pb-[calc(5rem+env(safe-area-inset-bottom))] xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <div className="flex min-w-0 flex-col gap-6">
        <Card>
          <CardHeader>
            <CardTitle>Target and prompt</CardTitle>
            <CardDescription>
              {editing
                ? "Update the agent, warm thread, workspace, or prompt for future runs."
                : "Choose the agent, optional warm thread, and task prompt to run on each trigger."}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <FieldGroup>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="schedule-name">Name</FieldLabel>
                  <Input
                    id="schedule-name"
                    value={form.name}
                    onChange={(event) => update("name", event.target.value)}
                    required
                    autoComplete="off"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="schedule-agent">Agent</FieldLabel>
                  <Select
                    items={agentItems}
                    value={agents ? form.agentId || null : null}
                    onValueChange={(value) => {
                      if (!value || value === form.agentId) return;
                      setThreadsError(undefined);
                      setForm((current) => {
                        const currentThread =
                          threads?.find((thread) => thread.id === current.threadId) ??
                          (resolvedThread?.id === current.threadId ? resolvedThread : undefined);
                        const threadBelongs = Boolean(current.threadId && currentThread?.agentId === value);
                        return {
                          ...current,
                          agentId: value,
                          threadId: threadBelongs ? current.threadId : "",
                        };
                      });
                    }}
                    disabled={!agents}
                  >
                    <SelectTrigger id="schedule-agent" className="w-full">
                      <SelectValue placeholder={agents ? "Select an agent" : "Loading agents"} />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {agentItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel htmlFor="schedule-thread">Thread</FieldLabel>
                  <Select
                    items={threadItems}
                    value={!threads || threadLookupPending ? null : form.threadId || NONE}
                    onValueChange={(value) => update("threadId", !value || value === NONE ? "" : value)}
                    disabled={!threads || threadLookupPending}
                  >
                    <SelectTrigger id="schedule-thread" className="w-full">
                      <SelectValue
                        placeholder={
                          !form.agentId
                            ? "Select an agent"
                            : !threads || threadLookupPending
                              ? "Loading threads"
                              : "None"
                        }
                      />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {threadItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {threadsFailure ? (
                    <LoadError title="Could not load threads" message={threadsFailure} onRetry={() => setThreadsError(undefined)} />
                  ) : (
                    <FieldDescription>Choosing a thread pre-wakes its sandbox.</FieldDescription>
                  )}
                </Field>
                <Field>
                  <FieldLabel htmlFor="schedule-workspace">Workspace name</FieldLabel>
                  <Input
                    id="schedule-workspace"
                    value={form.workspaceName}
                    onChange={(event) => update("workspaceName", event.target.value)}
                    autoComplete="off"
                  />
                </Field>
              </div>
              <Field>
                <FieldLabel htmlFor="schedule-prompt">Prompt</FieldLabel>
                <Textarea
                  id="schedule-prompt"
                  value={form.prompt}
                  onChange={(event) => update("prompt", event.target.value)}
                  required
                  rows={4}
                />
              </Field>
            </FieldGroup>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Cadence</CardTitle>
            <CardDescription>Define when the schedule fires using a preset or custom cron expression.</CardDescription>
          </CardHeader>
          <CardContent>
            <FieldGroup>
              <Field>
                <FieldLabel>Schedule presets</FieldLabel>
                <ToggleGroup
                  aria-label="Schedule presets"
                  value={[preset]}
                  onValueChange={(values) => {
                    const next = values[0];
                    const match = SCHEDULE_PRESETS.find((item) => item.id === next);
                    if (match) update("cronExpr", match.cron);
                  }}
                  variant="outline"
                  size="sm"
                  spacing={0}
                  className="flex-wrap"
                >
                  {SCHEDULE_PRESETS.map((item) => (
                    <ToggleGroupItem key={item.id} value={item.id}>
                      {item.label}
                    </ToggleGroupItem>
                  ))}
                  <ToggleGroupItem value="custom">Custom</ToggleGroupItem>
                </ToggleGroup>
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="schedule-cron">Cron expression</FieldLabel>
                  <Input
                    id="schedule-cron"
                    value={form.cronExpr}
                    onChange={(event) => update("cronExpr", event.target.value)}
                    required
                    className="font-mono"
                  />
                  <FieldDescription>{describeCron(form.cronExpr)}</FieldDescription>
                </Field>
                <Field>
                  <FieldLabel htmlFor="schedule-timezone">Timezone</FieldLabel>
                  <Select
                    items={zones}
                    value={form.timezone}
                    onValueChange={(value) => {
                      if (value) update("timezone", value);
                    }}
                  >
                    <SelectTrigger id="schedule-timezone" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {zones.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              </div>
              <Field orientation="horizontal" className="items-center justify-between">
                <div className="grid gap-1">
                  <FieldLabel htmlFor="schedule-active">{editing ? "Schedule status" : "Starts active"}</FieldLabel>
                  <FieldDescription>
                    {editing
                      ? "Pause to suspend future runs without deleting the configuration."
                      : "Enable immediately after creation, or create in a paused state."}
                  </FieldDescription>
                </div>
                <Switch id="schedule-active" checked={form.active} onCheckedChange={(active) => update("active", active)} />
              </Field>
            </FieldGroup>
          </CardContent>
        </Card>

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <Card>
            <CardHeader>
              <CardTitle>Advanced</CardTitle>
              <CardDescription>Concurrency policy, sandbox pre-wake lead time, and missed-run deadline.</CardDescription>
              <CardAction>
                <CollapsibleTrigger
                  render={<Button type="button" variant="ghost" size="icon-sm" aria-label="Toggle advanced settings" />}
                >
                  <CaretDownIcon aria-hidden="true" className={advancedOpen ? "rotate-180" : undefined} />
                </CollapsibleTrigger>
              </CardAction>
            </CardHeader>
            <CollapsibleContent>
              <CardContent>
                <FieldGroup>
                  <Field>
                    <FieldLabel>Concurrency</FieldLabel>
                    <ToggleGroup
                      aria-label="Concurrency policy"
                      value={[form.concurrencyPolicy]}
                      onValueChange={(values) => {
                        const next = values[0];
                        if (next === "Allow" || next === "Forbid" || next === "Replace") update("concurrencyPolicy", next);
                      }}
                      variant="outline"
                      size="sm"
                      spacing={0}
                    >
                      {concurrencyItems.map((item) => (
                        <ToggleGroupItem key={item.value} value={item.value}>
                          {item.label}
                        </ToggleGroupItem>
                      ))}
                    </ToggleGroup>
                    <FieldDescription>
                      {form.concurrencyPolicy === "Allow"
                        ? "Allow starts another run if the previous task is still going."
                        : form.concurrencyPolicy === "Replace"
                          ? "Replace cancels the previous task and starts a new run."
                          : "Forbid skips a run if the previous task is still going."}
                    </FieldDescription>
                  </Field>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="schedule-prewake">Pre-wake seconds</FieldLabel>
                      <Input
                        id="schedule-prewake"
                        type="number"
                        min="0"
                        max="600"
                        value={form.preWakeSeconds}
                        onChange={(event) => update("preWakeSeconds", event.target.value)}
                      />
                      <FieldDescription>0 disables pre-wake. Maximum 600.</FieldDescription>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="schedule-deadline">Starting deadline seconds</FieldLabel>
                      <Input
                        id="schedule-deadline"
                        type="number"
                        min="1"
                        value={form.startingDeadlineSeconds}
                        onChange={(event) => update("startingDeadlineSeconds", event.target.value)}
                      />
                      <FieldDescription>Skip a missed run after this many seconds.</FieldDescription>
                    </Field>
                  </div>
                </FieldGroup>
              </CardContent>
            </CollapsibleContent>
          </Card>
        </Collapsible>
      </div>

      <Card className="xl:sticky xl:top-18">
        <CardHeader>
          <CardTitle>Summary</CardTitle>
          <CardDescription className="wrap-anywhere">{form.name.trim() || "Untitled schedule"}</CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="flex flex-col gap-3 text-xs">
            {editing && schedule?.lastRunAt ? (
              <div className="flex items-start justify-between gap-3">
                <dt className="text-muted-foreground">Last run</dt>
                <dd><RelativeTime value={schedule.lastRunAt} /></dd>
              </div>
            ) : null}
            {editing && schedule?.nextRunAt ? (
              <div className="flex items-start justify-between gap-3">
                <dt className="text-muted-foreground">Next run</dt>
                <dd className="text-right">
                  {schedule.suspended ? "Paused" : <LocalTime value={schedule.nextRunAt} />}
                </dd>
              </div>
            ) : null}
            <div className="flex items-start justify-between gap-3">
              <dt className="text-muted-foreground">Cadence</dt>
              <dd className="min-w-0 wrap-anywhere text-right">{describeCron(form.cronExpr)}</dd>
            </div>
            <div className="flex items-start justify-between gap-3">
              <dt className="text-muted-foreground">Timezone</dt>
              <dd className="min-w-0 wrap-anywhere text-right">{form.timezone}</dd>
            </div>
            <div className="flex items-start justify-between gap-3">
              <dt className="text-muted-foreground">Agent</dt>
              <dd className="min-w-0 wrap-anywhere text-right">{selectedAgent?.name || (!agents ? "-" : form.agentId || "-")}</dd>
            </div>
            {form.threadId ? (
              <div className="flex items-start justify-between gap-3">
                <dt className="text-muted-foreground">Thread</dt>
                <dd className="min-w-0 wrap-anywhere text-right">{selectedThreadLabel || (threadLookupPending ? "-" : form.threadId)}</dd>
              </div>
            ) : null}
            <div className="flex items-start justify-between gap-3">
              <dt className="text-muted-foreground">Concurrency</dt>
              <dd>{concurrencyLabel(form.concurrencyPolicy)}</dd>
            </div>
            <div className="flex items-center justify-between gap-3">
              <dt className="text-muted-foreground">Status</dt>
              <dd>
                <StatusBadge status={form.active ? "active" : "paused"} label={form.active ? "Active" : "Paused"} />
              </dd>
            </div>
          </dl>
        </CardContent>
        <CardFooter className={editing ? "flex-col items-stretch gap-2" : "hidden flex-col items-stretch gap-2 xl:flex"}>
          <Button type="submit" className="hidden xl:inline-flex" disabled={busy || !agents}>
            {busy && <Spinner data-icon="inline-start" />}
            {editing ? "Save changes" : "Create schedule"}
          </Button>
          <Button type="button" variant="outline" className="hidden xl:inline-flex" nativeButton={false} render={<Link href="/schedules" />} disabled={busy}>
            Cancel
          </Button>
          {editing ? (
            <Button type="button" variant="ghost" className="text-destructive" disabled={busy} onClick={() => setDeleteOpen(true)}>
              Delete schedule
            </Button>
          ) : null}
        </CardFooter>
      </Card>

      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2 *:h-(--control-height-lg)">
          <Button type="submit" className="flex-1" disabled={busy || !agents}>
            {busy && <Spinner data-icon="inline-start" />}
            {editing ? "Save changes" : "Create schedule"}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href="/schedules" />} disabled={busy}>Cancel</Button>
        </div>
      </div>

      <AlertDialog open={deleteOpen} onOpenChange={(open) => { if (!open && !busy) setDeleteOpen(false); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {schedule?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This removes the schedule. Tasks it already created stay in Tasks.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>
              Delete schedule
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </form>
  );
}
