"use client";

import { useEffect, useRef, useState } from "react";
import { WarningCircle } from "@phosphor-icons/react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { isHtmlResponse, readGatewayError } from "@/lib/gateway-error";
import { cn } from "cn";

export function ExecutionLogs({ id, className }: { id: string; className?: string }) {
  const [logs, setLogs] = useState("");
  const [error, setError] = useState("");
  const logOutputRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    let current = true;
    fetch(`/api/gateway/executions/${encodeURIComponent(id)}/logs`, { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) {
          throw new Error(await readGatewayError(response));
        }
        const text = await response.text();
        if (isHtmlResponse(response, text)) {
          throw new Error("Unexpected HTML response from gateway");
        }
        return text;
      })
      .then((text) => {
        if (current) {
          setError("");
          setLogs(text);
        }
      })
      .catch((cause: unknown) => {
        if (current) {
          setError(cause instanceof Error ? cause.message : "Could not load logs");
        }
      });
    return () => {
      current = false;
    };
  }, [id]);

  useEffect(() => {
    const output = logOutputRef.current;
    if (output) output.scrollTop = output.scrollHeight;
  }, [logs]);

  return (
    <Card className={cn("flex min-h-[18rem] min-w-0 flex-col", className)}>
      <CardHeader className="shrink-0">
        <CardTitle>Execution logs</CardTitle>
        <CardDescription>Output captured by the execution worker.</CardDescription>
      </CardHeader>
      <CardContent className="flex min-h-0 min-w-0 flex-1 flex-col">
        {error ? (
          <Alert variant="destructive">
            <WarningCircle aria-hidden="true" />
            <AlertTitle>Could not load execution logs</AlertTitle>
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : (
          <pre ref={logOutputRef} className="min-h-0 w-full flex-1 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] bg-muted p-4 font-mono text-xs leading-5">
            {logs || "No logs returned."}
          </pre>
        )}
      </CardContent>
    </Card>
  );
}
