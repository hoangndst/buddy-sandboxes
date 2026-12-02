"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";

type Session = { id: string; command: string[]; workingDir: string; tty: boolean; state: string; exitCode?: number; createdAt: string };

export function SandboxSessions({ name, enabled }: { name: string; enabled: boolean }) {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [command, setCommand] = useState("");
  const [workingDir, setWorkingDir] = useState("/workspace");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const router = useRouter();

  const refresh = useCallback(async () => {
    const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load sessions (${response.status})`);
    const data = await response.json() as { sessions?: Session[] };
    setSessions(data.sessions ?? []);
  }, [name]);

  useEffect(() => {
    let current = true;
    fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(`Could not load sessions (${response.status})`);
        return response.json() as Promise<{ sessions?: Session[] }>;
      })
      .then((data) => { if (current) setSessions(data.sessions ?? []); })
      .catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load sessions"); });
    return () => { current = false; };
  }, [name]);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const argv = command.split("\n").map((part) => part.trim()).filter(Boolean);
    if (!argv.length) return;
    setBusy(true); setError("");
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ command: argv, workingDir, tty: true }) });
      if (!response.ok) throw new Error((await response.text()) || `Create failed (${response.status})`);
      setCommand(""); setCreateOpen(false);
      await refresh();
      router.refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create session"); }
    finally { setBusy(false); }
  }

  async function stop(id: string) {
    setBusy(true); setError("");
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Stop failed (${response.status})`);
      await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not stop session"); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-4">
    <div className="flex justify-end"><Button disabled={!enabled} onClick={() => setCreateOpen(true)}>Start process</Button></div>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent><DialogHeader><DialogTitle>Start a process session</DialogTitle><DialogDescription>Run a command under the sandbox supervisor. Enter one argument per line; spaces inside a line stay in that argument.</DialogDescription></DialogHeader><form onSubmit={create}><FieldGroup>
        <Field><FieldLabel htmlFor="session-command">Command and arguments</FieldLabel><Textarea id="session-command" value={command} onChange={(event) => setCommand(event.target.value)} placeholder={'/bin/sh\n-c\nprintf "hello\\n"'} rows={4} required disabled={!enabled}/><FieldDescription>The first line is the executable. A PTY is enabled for interactive commands.</FieldDescription></Field>
        <Field><FieldLabel htmlFor="session-directory">Working directory</FieldLabel><Input id="session-directory" value={workingDir} onChange={(event) => setWorkingDir(event.target.value)} required disabled={!enabled}/></Field>
        <Button type="submit" disabled={!enabled || busy}>{busy ? "Starting…" : "Start session"}</Button>
      </FieldGroup></form></DialogContent></Dialog>
    <Card>
      <CardHeader><CardTitle>Process sessions</CardTitle><CardDescription>Inspect output or stop a running process.</CardDescription></CardHeader>
      <CardContent>
        {sessions.length ? <div className="overflow-x-auto"><Table className="min-w-[640px]"><TableHeader><TableRow><TableHead>Command</TableHead><TableHead>State</TableHead><TableHead>Created</TableHead><TableHead className="text-right">Actions</TableHead></TableRow></TableHeader><TableBody>{sessions.map((session) => <TableRow key={session.id}>
          <TableCell><span className="block max-w-96 truncate font-mono text-xs">{session.command.join(" ")}</span><span className="text-xs text-muted-foreground">{session.workingDir} · {session.id}</span></TableCell>
          <TableCell><Badge variant={session.state === "running" ? "secondary" : "outline"}>{session.state}{session.exitCode !== undefined ? ` · ${session.exitCode}` : ""}</Badge></TableCell>
          <TableCell className="text-muted-foreground">{new Date(session.createdAt).toLocaleString()}</TableCell>
          <TableCell><div className="flex justify-end gap-2"><Button nativeButton={false} size="sm" variant="outline" render={<Link href={`/sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(session.id)}`}/>}>Open stream</Button>{["running", "pending"].includes(session.state) && <AlertDialog><AlertDialogTrigger render={<Button size="sm" variant="outline" disabled={busy}/>}>Stop</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Stop this process?</AlertDialogTitle><AlertDialogDescription>The process will be terminated inside the sandbox.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction onClick={() => void stop(session.id)}>Stop process</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog>}</div></TableCell>
        </TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No process sessions</EmptyTitle><EmptyDescription>Start a supervised command to see it here.</EmptyDescription></EmptyHeader></Empty>}
      </CardContent>
    </Card>
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}
