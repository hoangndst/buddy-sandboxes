"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowsClockwise, Info, WarningCircle } from "@phosphor-icons/react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { isHtmlResponse, readGatewayError } from "@/lib/gateway-error";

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
  if (!value) return "—";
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
        const response = await fetch(targetUrl, { cache: "no-store" });
        if (requestIdRef.current !== requestId) return;

        if (!response.ok) {
          const message = await readGatewayError(response);
          if (requestIdRef.current !== requestId) return;
          setLogs("");
          setLogsError(message);
          return;
        }

        const text = await response.text();
        if (requestIdRef.current !== requestId) return;

        if (isHtmlResponse(response, text)) {
          setLogs("");
          setLogsError("Unexpected HTML response from gateway");
          return;
        }

        setLogsError("");
        setLogs(text);
      } catch (cause) {
        if (requestIdRef.current !== requestId) return;
        setLogs("");
        setLogsError(cause instanceof Error ? cause.message : "Could not load container logs");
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
        const diagnosticsPromise = fetch(diagnosticsUrl, { cache: "no-store" })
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
      return `Container "${selectedContainer}" is running, but has not written any output to stdout or stderr yet.`;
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
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex items-center gap-2">
                <Label htmlFor="sandbox-log-container" className="text-xs text-muted-foreground">
                  Container
                </Label>
                <Select value={selectedContainer} onValueChange={handleContainerChange}>
                  <SelectTrigger id="sandbox-log-container" className="min-w-64">
                    <SelectValue>
                      {selectedDiag ? (
                        <span className="flex items-center gap-2">
                          <span className="font-mono">{selectedDiag.name}</span>
                          <Badge variant={kindBadgeVariant(selectedDiag.kind)}>
                            {selectedDiag.kind}
                          </Badge>
                          <Badge variant={stateBadgeVariant(selectedDiag.state)}>
                            {selectedDiag.state}
                          </Badge>
                        </span>
                      ) : (
                        selectedContainer
                      )}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {containers.map((container) => (
                      <SelectItem key={container.name} value={container.name}>
                        <span className="flex items-center gap-2">
                          <span className="font-mono">{container.name}</span>
                          <Badge variant={kindBadgeVariant(container.kind)}>
                            {container.kind}
                          </Badge>
                          <Badge variant={stateBadgeVariant(container.state)}>
                            {container.state}
                          </Badge>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex items-center gap-2">
                <Switch
                  id="sandbox-log-previous"
                  checked={previous && (selectedDiag?.restartCount ?? 0) > 0}
                  disabled={!selectedDiag || selectedDiag.restartCount === 0}
                  onCheckedChange={handlePreviousChange}
                />
                <Label
                  htmlFor="sandbox-log-previous"
                  className={
                    !selectedDiag || selectedDiag.restartCount === 0
                      ? "text-xs text-muted-foreground"
                      : "text-xs"
                  }
                >
                  Previous
                </Label>
                {selectedDiag && selectedDiag.restartCount > 0 ? (
                  <Badge variant="outline">
                    {selectedDiag.restartCount}{" "}
                    {selectedDiag.restartCount === 1 ? "restart" : "restarts"}
                  </Badge>
                ) : (
                  <span className="text-xs text-muted-foreground">(0 restarts)</span>
                )}
              </div>
            </div>

            <Button
              variant="outline"
              size="sm"
              disabled={loading}
              onClick={() => void loadAll()}
            >
              <ArrowsClockwise data-icon="inline-start" aria-hidden="true" />
              {loading ? "Loading…" : "Refresh"}
            </Button>
          </div>

          {logsError ? (
            <Alert variant="destructive">
              <WarningCircle aria-hidden="true" />
              <AlertTitle>Could not load container logs</AlertTitle>
              <AlertDescription>{logsError}</AlertDescription>
            </Alert>
          ) : selectedDiag?.state?.toLowerCase() === "waiting" && !previous ? (
            <Alert>
              <Info aria-hidden="true" />
              <AlertTitle>
                Container <span className="font-mono">{selectedDiag.name}</span> is waiting
              </AlertTitle>
              <AlertDescription>
                {waitingReason
                  ? `${waitingReason}. Logs will appear once the container starts.`
                  : "The container has not started yet. Logs will appear once it is running."}
              </AlertDescription>
            </Alert>
          ) : hasLoaded && !logs ? (
            <Alert>
              <Info aria-hidden="true" />
              <AlertTitle>No log output</AlertTitle>
              <AlertDescription>{emptyMessage}</AlertDescription>
            </Alert>
          ) : (
            <pre className="max-h-[60vh] min-h-48 overflow-auto bg-muted p-4 font-mono text-xs leading-5">
              {logs || (loading ? "Loading logs…" : "Select Runtime to load logs.")}
            </pre>
          )}
        </CardContent>
      </Card>

      <Card>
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
            <Alert variant="destructive">
              <WarningCircle aria-hidden="true" />
              <AlertTitle>Could not load pod diagnostics</AlertTitle>
              <AlertDescription>{diagnosticsError}</AlertDescription>
            </Alert>
          ) : diagnostics?.events?.length ? (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Type</TableHead>
                    <TableHead>Reason</TableHead>
                    <TableHead>Message</TableHead>
                    <TableHead className="text-right">Count</TableHead>
                    <TableHead>Last seen</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {diagnostics.events.map((event, index) => (
                    <TableRow
                      key={`${event.type}-${event.reason}-${event.lastSeen ?? index}-${index}`}
                    >
                      <TableCell>
                        <Badge variant={eventTypeBadgeVariant(event.type)}>
                          {event.type || "Normal"}
                        </Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{event.reason}</TableCell>
                      <TableCell className="max-w-xl break-words whitespace-normal">
                        {event.message}
                      </TableCell>
                      <TableCell className="text-right font-mono text-xs">
                        {event.count}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                        {formatTimestamp(event.lastSeen)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          ) : (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No pod events</EmptyTitle>
                <EmptyDescription>
                  {diagnostics
                    ? "No Kubernetes events have been recorded for this pod."
                    : loading
                      ? "Loading pod events…"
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
