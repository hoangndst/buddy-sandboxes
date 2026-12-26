"use client";

import { TextSkeleton } from "@/components/loading-content";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowsClockwise } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { isHtmlResponse, readGatewayError } from "@/lib/gateway-error";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { toast } from "@/components/ui/toast";

function EventMessage({ value }: { value?: string }) {
  if (!value) return null;
  return value.split(/([/\-])/).map((part, index) => (
    <Fragment key={`${part}-${index}`}>
      {part}
      {part === "/" || part === "-" ? <wbr /> : null}
    </Fragment>
  ));
}

export type ContainerDiagnostic = {
  name: string;
  kind: string;
  state: string;
  ready: boolean;
  restartCount: number;
  reason?: string;
  message?: string;
  exitCode?: number | null;
};

export type PodEventDiagnostic = {
  type: string;
  reason: string;
  message: string;
  count: number;
  lastSeen?: string | null;
};

export type SandboxDiagnosticsResponse = {
  sandboxName: string;
  namespace: string;
  podName?: string;
  podPhase?: string;
  containers: ContainerDiagnostic[];
  events: PodEventDiagnostic[];
};

function kindBadgeVariant(kind: string): "default" | "secondary" | "outline" {
  switch (kind.toLowerCase()) {
    case "main":
      return "default";
    case "sidecar":
      return "secondary";
    default:
      return "outline";
  }
}

function stateBadgeVariant(state: string): "default" | "secondary" | "destructive" | "outline" {
  switch (state.toLowerCase()) {
    case "running":
      return "secondary";
    case "waiting":
      return "outline";
    case "terminated":
      return "destructive";
    default:
      return "outline";
  }
}

function eventTypeBadgeVariant(type: string): "secondary" | "destructive" | "outline" {
  return type.toLowerCase() === "warning" ? "destructive" : "secondary";
}

function formatTimestamp(value?: string | null): string {
  if (!value) return "-";
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString();
}

export function SandboxLogs({
  name,
  logsUrl,
  active,
}: {
  name: string;
  logsUrl: string;
  active: boolean;
}) {
  const [diagnostics, setDiagnostics] = useState<SandboxDiagnosticsResponse | null>(null);
  const [diagnosticsError, setDiagnosticsError] = useState("");
  const [selectedContainer, setSelectedContainer] = useState("agent");
  const [previous, setPrevious] = useState(false);
  const [logs, setLogs] = useState("");
  const [logsError, setLogsError] = useState("");
  const [loading, setLoading] = useState(false);
  const [hasLoaded, setHasLoaded] = useState(false);

  const requestIdRef = useRef(0);
  const initialLoadedRef = useRef(false);

  const containers = useMemo<ContainerDiagnostic[]>(() => {
    if (diagnostics?.containers?.length) {
      return diagnostics.containers;
    }
    return [
      {
        name: "agent",
        kind: "main",
        state: "unknown",
        ready: false,
        restartCount: 0,
      },
    ];
  }, [diagnostics]);

  const selectedDiag = useMemo(
    () => containers.find((container) => container.name === selectedContainer) ?? containers[0],
    [containers, selectedContainer],
  );

  const fetchLogsOnly = useCallback(
    async (containerName: string, usePrevious: boolean, requestId: number) => {
      const params = new URLSearchParams({ container: containerName });
      if (usePrevious) {
        params.set("previous", "true");
      }
      const separator = logsUrl.includes("?") ? "&" : "?";
      const targetUrl = `${logsUrl}${separator}${params.toString()}`;

      try {
        const response = await gatewayClientFetch(targetUrl, { cache: "no-store" });
        if (requestIdRef.current !== requestId) return;

        if (!response.ok) {
          const message = await readGatewayError(response);
          if (requestIdRef.current !== requestId) return;
          setLogs("");
          setLogsError(message);
          toast.add({ title: "Could not load container logs", description: message, type: "error" });
          return;
        }

        const text = await response.text();
        if (requestIdRef.current !== requestId) return;

        if (isHtmlResponse(response, text)) {
          setLogs("");
          setLogsError("Unexpected HTML response from gateway");
          toast.add({ title: "Could not load container logs", description: "Unexpected HTML response from gateway", type: "error" });
          return;
        }

        setLogsError("");
        setLogs(text);
      } catch (cause) {
        if (requestIdRef.current !== requestId) return;
        setLogs("");
        const message = cause instanceof Error ? cause.message : "Could not load container logs";
        setLogsError(message);
        toast.add({ title: "Could not load container logs", description: message, type: "error" });
      }
    },
    [logsUrl],
  );

  const loadAll = useCallback(
    async (containerOverride?: string, previousOverride?: boolean) => {
      const requestId = ++requestIdRef.current;
      const targetContainer = containerOverride ?? selectedContainer;
      const usePrevious = previousOverride ?? previous;

      setLoading(true);
      try {
        const diagnosticsUrl = `/api/gateway/sandboxes/${encodeURIComponent(name)}/diagnostics`;
        const diagnosticsPromise = gatewayClientFetch(diagnosticsUrl, { cache: "no-store" })
          .then(async (response) => {
            if (!response.ok) {
              throw new Error(await readGatewayError(response));
            }
            const text = await response.text();
            if (isHtmlResponse(response, text)) {
              throw new Error("Unexpected HTML response from gateway");
            }
            const parsed = JSON.parse(text) as SandboxDiagnosticsResponse;
            return parsed;
          })
          .then((data) => {
            if (requestIdRef.current !== requestId) return null;
            setDiagnostics(data);
            setDiagnosticsError("");
            return data;
          })
          .catch((cause: unknown) => {
            if (requestIdRef.current !== requestId) return null;
            setDiagnosticsError(
              cause instanceof Error ? cause.message : "Could not load pod diagnostics",
            );
            toast.add({ title: "Could not load pod diagnostics", description: cause instanceof Error ? cause.message : undefined, type: "error" });
            return null;
          });

        const [, diagData] = await Promise.all([
          fetchLogsOnly(targetContainer, usePrevious, requestId),
          diagnosticsPromise,
        ]);

        if (requestIdRef.current !== requestId) return;

        if (diagData?.containers?.length) {
          const targetDiag = diagData.containers.find((c) => c.name === targetContainer);
          const effectiveContainer =
            targetDiag?.name ??
            diagData.containers.find((c) => c.kind === "main")?.name ??
            diagData.containers[0].name;
          const effectiveDiag =
            targetDiag ??
            diagData.containers.find((c) => c.name === effectiveContainer);
          const effectivePrevious =
            effectiveDiag && effectiveDiag.restartCount > 0 ? usePrevious : false;

          if (effectiveContainer !== targetContainer) {
            setSelectedContainer(effectiveContainer);
          }
          if (effectivePrevious !== usePrevious) {
            setPrevious(effectivePrevious);
          }
          if (effectiveContainer !== targetContainer || effectivePrevious !== usePrevious) {
            await fetchLogsOnly(effectiveContainer, effectivePrevious, requestId);
          }
        }
      } finally {
        if (requestIdRef.current === requestId) {
          setLoading(false);
          setHasLoaded(true);
        }
      }
    },
    [fetchLogsOnly, name, previous, selectedContainer],
  );

  useEffect(() => {
    if (!active || initialLoadedRef.current) return;
    let cancelled = false;
    void Promise.resolve().then(() => {
      if (!cancelled) {
        initialLoadedRef.current = true;
        void loadAll();
      }
    });
    return () => {
      cancelled = true;
    };
  }, [active, loadAll]);

  async function handleContainerChange(nextContainer: string | null) {
    if (!nextContainer || nextContainer === selectedContainer) return;
    setSelectedContainer(nextContainer);
    const nextDiag = containers.find((container) => container.name === nextContainer);
    const nextPrevious = nextDiag && nextDiag.restartCount > 0 ? previous : false;
    if (nextPrevious !== previous) {
      setPrevious(nextPrevious);
    }
    const requestId = ++requestIdRef.current;
    setLoading(true);
    try {
      await fetchLogsOnly(nextContainer, nextPrevious, requestId);
    } finally {
      if (requestIdRef.current === requestId) {
        setLoading(false);
        setHasLoaded(true);
      }
    }
  }

  async function handlePreviousChange(checked: boolean) {
    setPrevious(checked);
    const requestId = ++requestIdRef.current;
    setLoading(true);
    try {
      await fetchLogsOnly(selectedContainer, checked, requestId);
    } finally {
      if (requestIdRef.current === requestId) {
        setLoading(false);
        setHasLoaded(true);
      }
    }
  }

  const waitingReason =
    selectedDiag?.state?.toLowerCase() === "waiting" && !previous
      ? [selectedDiag.reason, selectedDiag.message].filter(Boolean).join(": ")
      : "";

  const emptyMessage = useMemo(() => {
    if (previous) {
      return `No previous logs are available for container "${selectedContainer}".`;
    }
    const state = selectedDiag?.state?.toLowerCase();
    if (state === "running") {
      return `Container "${selectedContainer}" is running, but has not written any output to stdout or stderr yet. Interactive or idle containers run task and terminal commands via exec sessions rather than container stdout.`;
    }
    if (state === "terminated") {
      return `Container "${selectedContainer}" terminated without writing any logs.`;
    }
    return `No logs have been emitted for container "${selectedContainer}" yet.`;
  }, [previous, selectedContainer, selectedDiag?.state]);

  return (
    <div className="grid gap-6">
      <Card>
        <CardHeader>
          <CardTitle>Container logs</CardTitle>
          <CardDescription>
            Inspect stdout and stderr for sandbox, init, and sidecar containers.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <div className="flex flex-wrap items-center gap-4">
            <Field className="min-w-0 gap-2 sm:w-fit sm:flex-none">
              <FieldLabel htmlFor="sandbox-log-container">Container</FieldLabel>
              <div className="flex min-w-0 flex-wrap items-center gap-2 sm:flex-nowrap">
                <Select value={selectedContainer} onValueChange={handleContainerChange}>
                  <SelectTrigger id="sandbox-log-container" className="w-full min-w-0 sm:w-52">
                    <SelectValue>{selectedDiag?.name ?? selectedContainer}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {containers.map((container) => (
                      <SelectItem key={container.name} value={container.name}>
                        <span className="flex min-w-0 flex-1 items-center justify-between gap-3">
                          <span className="min-w-0 truncate font-mono">{container.name}</span>
                          <span className="shrink-0 text-[11px] text-muted-foreground">
                            {container.kind}, {container.state}
                          </span>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {selectedDiag && (
                  <>
                    <Badge variant={kindBadgeVariant(selectedDiag.kind)}>{selectedDiag.kind}</Badge>
                    <Badge variant={stateBadgeVariant(selectedDiag.state)}>{selectedDiag.state}</Badge>
                  </>
                )}
              </div>
            </Field>

            <Field orientation="horizontal" className="min-h-9 w-full items-center justify-between gap-4 sm:w-auto sm:min-w-52">
              <FieldContent className="min-w-0">
                <FieldLabel htmlFor="sandbox-log-previous">Previous logs</FieldLabel>
                <FieldDescription>
                  {selectedDiag && selectedDiag.restartCount > 0
                    ? `${selectedDiag.restartCount} ${selectedDiag.restartCount === 1 ? "restart" : "restarts"} available`
                    : "No previous logs available"}
                </FieldDescription>
              </FieldContent>
              <Switch
                id="sandbox-log-previous"
                className="shrink-0 self-center"
                checked={previous && (selectedDiag?.restartCount ?? 0) > 0}
                disabled={!selectedDiag || selectedDiag.restartCount === 0}
                onCheckedChange={handlePreviousChange}
              />
            </Field>

            <Button
              variant="outline"
              size="sm"
              className="w-full sm:ml-auto sm:w-auto"
              disabled={loading}
              onClick={() => void loadAll()}
            >
              <ArrowsClockwise data-icon="inline-start" aria-hidden="true" />
              {loading ? "Loading…" : "Refresh"}
            </Button>
          </div>

          {logsError ? (
            null
          ) : active && !hasLoaded && !logs ? (
            <TextSkeleton label="Loading logs" />
          ) : selectedDiag?.state?.toLowerCase() === "waiting" && !previous ? (
            <Empty><EmptyHeader><EmptyTitle>Container {selectedDiag.name} is waiting</EmptyTitle><EmptyDescription>{waitingReason ? `${waitingReason}. Logs will appear once the container starts.` : "Logs will appear once the container starts."}</EmptyDescription></EmptyHeader></Empty>
          ) : hasLoaded && !logs ? (
            <Empty><EmptyHeader><EmptyTitle>No log output</EmptyTitle><EmptyDescription>{emptyMessage}</EmptyDescription></EmptyHeader></Empty>
          ) : (
            <pre className="max-h-[60vh] min-h-48 overflow-auto bg-muted p-4 font-mono text-xs leading-5">
              {logs || "Select Runtime to load logs."}
            </pre>
          )}
        </CardContent>
      </Card>

      <Card className="@container">
        <CardHeader>
          <CardTitle>Pod events</CardTitle>
          <CardDescription>
            {diagnostics?.podName
              ? `Recent Kubernetes events for pod ${diagnostics.podName}${diagnostics.podPhase ? ` (${diagnostics.podPhase})` : ""}.`
              : "Recent Kubernetes events for the sandbox pod."}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {diagnosticsError ? (
            null
          ) : active && !hasLoaded && !diagnostics ? (
            <TextSkeleton label="Loading pod events" />
          ) : diagnostics?.events?.length ? (
            <div className="overflow-x-auto">
              <ul className="flex flex-col @min-[28rem]:hidden">
                {diagnostics.events.map((event, index) => (
                  <li key={`${event.type}-${event.reason}-${event.lastSeen ?? index}-${index}`} className="flex flex-col gap-1 border-b py-3 last:border-0">
                    <div className="flex items-center gap-2">
                      <Badge variant={eventTypeBadgeVariant(event.type)}>{event.type || "Normal"}</Badge>
                      <span className="min-w-0 font-mono text-xs">{event.reason}</span>
                      <span className="ml-auto font-mono text-xs text-muted-foreground">{event.count}</span>
                    </div>
                    {event.message ? <p className="break-words text-muted-foreground"><EventMessage value={event.message} /></p> : null}
                    <p className="font-mono text-xs text-muted-foreground">{formatTimestamp(event.lastSeen)}</p>
                  </li>
                ))}
              </ul>
              <div className="hidden @min-[28rem]:block">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-px">Type</TableHead>
                    <TableHead>Reason</TableHead>
                    <TableHead className="hidden min-w-0 @min-[34rem]:table-cell">Message</TableHead>
                    <TableHead className="w-px text-right">Count</TableHead>
                    <TableHead className="w-px whitespace-nowrap text-right">Last seen</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {diagnostics.events.map((event, index) => (
                    <TableRow
                      key={`${event.type}-${event.reason}-${event.lastSeen ?? index}-${index}`}
                    >
                      <TableCell className="w-px">
                        <Badge variant={eventTypeBadgeVariant(event.type)}>
                          {event.type || "Normal"}
                        </Badge>
                      </TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-xs">{event.reason}</TableCell>
                      <TableCell className="hidden min-w-0 break-words whitespace-normal @min-[34rem]:table-cell">
                        <EventMessage value={event.message} />
                      </TableCell>
                      <TableCell className="w-px text-right font-mono text-xs">
                        {event.count}
                      </TableCell>
                      <TableCell className="w-px whitespace-nowrap text-right text-xs text-muted-foreground">
                        {formatTimestamp(event.lastSeen)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              </div>
            </div>
          ) : (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No pod events</EmptyTitle>
                <EmptyDescription>
                  {diagnostics
                    ? "No recent Kubernetes events (Kubernetes expires pod events after ~1 hour)."
                    : "Open the Runtime tab to load pod events."}
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
