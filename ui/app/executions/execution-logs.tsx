"use client";

import { useEffect, useState } from "react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

export function ExecutionLogs({ id }: { id: string }) {
  const [logs, setLogs] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let current = true;
    fetch(`/api/gateway/executions/${encodeURIComponent(id)}/logs`, { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load logs (${response.status})`);
      return response.text();
    }).then((text) => { if (current) setLogs(text); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load logs"); });
    return () => { current = false; };
  }, [id]);
  return <Card><CardHeader><CardTitle>Execution logs</CardTitle><CardDescription>Output captured by the execution worker.</CardDescription></CardHeader><CardContent>{error ? <p role="alert" className="text-sm text-destructive">{error}</p> : <pre className="max-h-[36rem] overflow-auto bg-muted p-4 font-mono text-xs leading-5">{logs || "No logs returned."}</pre>}</CardContent></Card>;
}
