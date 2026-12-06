"use client";

import { useState, type ReactNode } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { TerminalWindow } from "@phosphor-icons/react";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

export function SandboxDetail({ name, phase, suspend, suspensionPhase, canSuspend, logsUrl, overview, workspace, sessions, configuration }: { name: string; phase?: string; suspend?: boolean; suspensionPhase?: string; canSuspend: boolean; logsUrl: string; overview: ReactNode; workspace: ReactNode; sessions: ReactNode; configuration: ReactNode }) {
  const [output, setOutput] = useState(""); const [busy, setBusy] = useState(false); const [deleteOpen, setDeleteOpen] = useState(false); const [tab, setTab] = useState<string | null>("overview"); const router = useRouter();
  async function action(kind: "suspend" | "resume" | "delete") {
    setBusy(true); setOutput("");
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}${kind === "delete" ? "" : `/${kind}`}`, { method: kind === "delete" ? "DELETE" : "POST" });
      if (!response.ok) throw new Error(`${kind} failed (${response.status})`);
      if (kind === "delete") router.replace("/sandboxes"); else { setOutput(`Sandbox ${kind} requested.`); router.refresh(); }
    } catch (error) { setOutput(error instanceof Error ? error.message : "Request failed"); }
    finally { setBusy(false); }
  }
  async function getLogs() {
    setBusy(true);
    try { const response = await fetch(logsUrl); const text = await response.text(); if (!response.ok) throw new Error(text || `Logs failed (${response.status})`); setOutput(text || "No logs returned."); }
    catch (error) { setOutput(error instanceof Error ? error.message : "Could not load logs"); }
    finally { setBusy(false); }
  }
  const suspended = suspensionPhase?.toLowerCase() === "suspended";
  const suspending = suspend && !suspended;
  const resuming = suspensionPhase?.toLowerCase() === "resuming";
  return <Tabs value={tab} onValueChange={setTab}>
    <TabsList className="w-full justify-start overflow-x-auto"><TabsTrigger value="overview">Overview</TabsTrigger><TabsTrigger value="runtime" onClick={() => { if (!output) void getLogs(); }}>Runtime</TabsTrigger><TabsTrigger value="workspace">Workspace</TabsTrigger><TabsTrigger value="sessions">Sessions</TabsTrigger><TabsTrigger value="configuration">Configuration</TabsTrigger></TabsList>
    <TabsContent value="overview" className="grid gap-6 pt-5">
      <Card><CardHeader><CardTitle>Sandbox operations</CardTitle><CardDescription>Manage its lifecycle or open an interactive terminal.</CardDescription></CardHeader><CardContent className="grid gap-3"><div className="flex flex-wrap gap-2">{suspended ? <Button disabled={busy} onClick={() => void action("resume")}>Resume</Button> : suspending ? <Button variant="outline" disabled>Suspending…</Button> : resuming ? <Button variant="outline" disabled>Resuming…</Button> : <Button variant="outline" disabled={busy || !canSuspend || phase?.toLowerCase() !== "running"} onClick={() => void action("suspend")}>Suspend</Button>}<Button nativeButton={false} variant="outline" render={<Link href={`/sandboxes/${encodeURIComponent(name)}/terminal`}/>}><TerminalWindow data-icon="inline-start" aria-hidden="true"/>Terminal</Button><AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}><AlertDialogTrigger render={<Button variant="destructive" disabled={busy}/>}>Delete</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Delete {name}?</AlertDialogTitle><AlertDialogDescription>This permanently deletes the sandbox and its workspace.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction onClick={() => { setDeleteOpen(false); void action("delete"); }}>Delete sandbox</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog></div>{!canSuspend && !suspended && !suspending && !resuming && <p className="text-xs text-muted-foreground">Suspension requires a writable persistent PVC workspace.</p>}</CardContent></Card>
      {overview}
    </TabsContent>
    <TabsContent value="runtime" className="pt-5"><Card><CardHeader><CardTitle>Container logs</CardTitle><CardDescription>Recent output from the sandbox container.</CardDescription></CardHeader><CardContent><div className="mb-3 flex justify-end"><Button variant="outline" size="sm" disabled={busy} onClick={() => void getLogs()}>Refresh logs</Button></div><pre className="max-h-[60vh] min-h-48 overflow-auto bg-muted p-4 font-mono text-xs leading-5">{output || "Select Runtime to load logs."}</pre></CardContent></Card></TabsContent>
    <TabsContent value="workspace" className="pt-5">{workspace}</TabsContent>
    <TabsContent value="sessions" className="grid gap-6 pt-5">{sessions}</TabsContent>
    <TabsContent value="configuration" className="pt-5">{configuration}</TabsContent>
    {output.startsWith("Sandbox ") && <p role="status" className="sr-only">{output}</p>}
  </Tabs>;
}
