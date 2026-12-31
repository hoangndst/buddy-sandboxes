"use client";

import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRefreshOnReturn } from "@/hooks/use-refresh-on-return";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { LoadError } from "@/components/load-error";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";

type Session = { id: string; command: string[]; workingDir: string; tty: boolean; state: string; exitCode?: number; createdAt: string };
const shellCommands = ["/bin/sh", "/bin/bash", "/bin/ash", "/bin/zsh"];

export function SandboxSessions({ name, enabled, workingDir: defaultWorkingDir = "/workspace", active = true }: { name: string; enabled: boolean; workingDir?: string; active?: boolean }) {
  const [sessions, setSessions] = useState<Session[] | null>();
  const [command, setCommand] = useState("/bin/sh");
  const [args, setArgs] = useState("");
  const [workingDir, setWorkingDir] = useState(defaultWorkingDir);
  const [busy, setBusy] = useState(false);
  const [stopId, setStopId] = useState("");
  const [createOpen, setCreateOpen] = useState(false);

  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load sessions (${response.status})`);
    const data = await response.json() as { sessions?: Session[] };
    setSessions(data.sessions ?? []);
  }, [name]);

  useEffect(() => {
    let current = true;
    gatewayClientFetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(`Could not load sessions (${response.status})`);
        return response.json() as Promise<{ sessions?: Session[] }>;
      })
      .then((data) => { if (current) setSessions(data.sessions ?? []); })
      .catch((cause: unknown) => { if (!current) return; setSessions(null); toast.add({ title: "Could not load sessions", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, [name]);

  useRefreshOnReturn(active, () => refresh().catch((cause: unknown) => toast.add({ title: "Could not load sessions", description: cause instanceof Error ? cause.message : undefined, type: "error" })));

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const executable = command.trim();
    if (!executable) return;
    const argv = [executable, ...args.split("\n").map((part) => part.trim()).filter(Boolean)];
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ command: argv, workingDir, tty: true }) });
      if (!response.ok) throw new Error(await readGatewayError(response));
      setCommand("/bin/sh"); setArgs(""); setCreateOpen(false);
      await refresh();
      toast.add({ title: "Process session started", type: "success" });
    } catch (cause) { toast.add({ title: "Could not create session", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function stop(id: string) {
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error(await readGatewayError(response));
      await refresh();
      toast.add({ title: "Process stopped", type: "success" });
    } catch (cause) { toast.add({ title: "Could not stop session", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-4">
    <div className="flex justify-end"><Button disabled={!enabled} onClick={() => setCreateOpen(true)}>Start process</Button></div>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent><DialogHeader><DialogTitle>Start a process session</DialogTitle><DialogDescription>Choose a shell or enter another executable.</DialogDescription></DialogHeader><form onSubmit={create}><FieldGroup>
        <Field><FieldLabel htmlFor="session-shell">Shell</FieldLabel><Select items={{ "/bin/sh": "sh", "/bin/bash": "bash", "/bin/ash": "ash", "/bin/zsh": "zsh", custom: "Other command" }} value={shellCommands.includes(command) ? command : "custom"} onValueChange={(value) => { if (value === "custom") { if (shellCommands.includes(command)) setCommand(""); } else if (value) setCommand(value); }}><SelectTrigger id="session-shell" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectItem value="/bin/sh">sh</SelectItem><SelectItem value="/bin/bash">bash</SelectItem><SelectItem value="/bin/ash">ash</SelectItem><SelectItem value="/bin/zsh">zsh</SelectItem><SelectItem value="custom">Other command</SelectItem></SelectContent></Select><FieldDescription>A PTY is enabled for interactive commands.</FieldDescription></Field>
        {!shellCommands.includes(command) && <Field><FieldLabel htmlFor="session-command">Executable</FieldLabel><Input id="session-command" value={command} onChange={(event) => setCommand(event.target.value)} placeholder="/usr/bin/python3" required disabled={!enabled}/></Field>}
        <Field><FieldLabel htmlFor="session-args">Arguments</FieldLabel><Textarea id="session-args" value={args} onChange={(event) => setArgs(event.target.value)} placeholder="One argument per line" rows={4} disabled={!enabled}/><FieldDescription>Each line is passed as one argument.</FieldDescription></Field>
        <Field><FieldLabel htmlFor="session-directory">Working directory</FieldLabel><Input id="session-directory" value={workingDir} onChange={(event) => setWorkingDir(event.target.value)} required disabled={!enabled}/></Field>
        <Button type="submit" disabled={!enabled || busy}>{busy ? "Starting…" : "Start session"}</Button>
      </FieldGroup></form></DialogContent></Dialog>
    <Card>
      <CardHeader><CardTitle>Process sessions</CardTitle></CardHeader>
      <CardContent>
        {sessions === undefined ? <TableSkeleton label="Loading sessions" /> : sessions === null ? <LoadError title="Could not load sessions" onRetry={() => window.location.reload()} /> : sessions.length ? <div className="min-w-0 overflow-x-auto"><Table className="table-fixed"><TableHeader><TableRow><TableHead className="w-full min-w-0">Command</TableHead><TableHead className="w-28 whitespace-nowrap">State</TableHead><TableHead className="hidden w-48 whitespace-nowrap lg:table-cell">Created</TableHead><TableHead className="w-28 text-right sm:w-40">Actions</TableHead></TableRow></TableHeader><TableBody>{sessions.map((session) => <TableRow key={session.id}>
          <TableCell className="min-w-0"><span className="block truncate font-mono text-xs" title={session.command.join(" ")}>{session.command.join(" ")}</span><span className="block truncate text-xs text-muted-foreground">{session.workingDir} ({session.id})</span></TableCell>
          <TableCell><div className="flex flex-wrap items-center gap-2"><StatusBadge status={session.state}/>{session.exitCode !== undefined && <span className="text-xs text-muted-foreground">Exit {session.exitCode}</span>}</div></TableCell>
          <TableCell className="hidden whitespace-nowrap text-muted-foreground lg:table-cell">{new Date(session.createdAt).toLocaleString()}</TableCell>
          <TableCell><div className="flex flex-wrap justify-end gap-2"><Button nativeButton={false} size="sm" variant="outline" render={<Link prefetch={false} href={`/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(session.id)}`}/>}><span className="sm:hidden">Open</span><span className="hidden sm:inline">Open stream</span></Button>{["running", "pending"].includes(session.state) && <AlertDialog open={stopId === session.id} onOpenChange={(open) => setStopId(open ? session.id : "")}><AlertDialogTrigger render={<Button size="sm" variant="outline" disabled={busy}/>}>Stop</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Stop this process?</AlertDialogTitle><AlertDialogDescription>This ends session {session.id} in {name}.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction variant="destructive" disabled={busy} onClick={() => { setStopId(""); void stop(session.id); }}>Stop process</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog>}</div></TableCell>
        </TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No process sessions</EmptyTitle><EmptyDescription>Start a supervised command to see it here.</EmptyDescription></EmptyHeader></Empty>}
      </CardContent>
    </Card>
  </div>;
}
