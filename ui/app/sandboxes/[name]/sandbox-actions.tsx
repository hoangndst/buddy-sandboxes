"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";

export function SandboxActions({ name }: { name: string }) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  async function download() {
    setBusy(true); setMessage("");
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/download?workspaceRoot=true`);
      if (!response.ok) throw new Error(`Download failed (${response.status})`);
      const blob = await response.blob(); const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a"); anchor.href = url; anchor.download = `${name}-workspace.tar`; anchor.click(); URL.revokeObjectURL(url);
    } catch (error) { setMessage(error instanceof Error ? error.message : "Download failed"); }
    finally { setBusy(false); }
  }
  async function upload(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); const form = event.currentTarget; const data = new FormData(form); const file = data.get("archive");
    if (!(file instanceof File) || !file.size) return;
    setBusy(true); setMessage("");
    try {
      const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/upload?path=${encodeURIComponent(String(data.get("path") || "/workspace"))}`, { method: "POST", headers: { "content-type": "application/x-tar" }, body: file });
      if (!response.ok) throw new Error(`Upload failed (${response.status})`);
      setMessage("Archive uploaded."); form.reset();
    } catch (error) { setMessage(error instanceof Error ? error.message : "Upload failed"); }
    finally { setBusy(false); }
  }
  return <div className="grid gap-4 lg:grid-cols-2"><Card><CardHeader><CardTitle>Download workspace</CardTitle><CardDescription>Download the workspace as a tar archive. Archive contents stay intact.</CardDescription></CardHeader><CardContent><Button variant="outline" disabled={busy} onClick={download}>{busy ? "Working…" : "Download workspace.tar"}</Button></CardContent></Card><Card><CardHeader><CardTitle>Upload archive</CardTitle><CardDescription>Upload a .tar archive to the sandbox workspace.</CardDescription></CardHeader><CardContent><form onSubmit={upload} className="grid gap-4"><Field><FieldLabel htmlFor="archive">Tar archive</FieldLabel><Input id="archive" name="archive" type="file" accept=".tar,application/x-tar" required/><FieldDescription>Archive is extracted by Buddy into the selected directory.</FieldDescription></Field><Field><FieldLabel htmlFor="path">Destination directory</FieldLabel><Input id="path" name="path" defaultValue="/workspace"/></Field><Button type="submit" variant="outline" disabled={busy}>{busy ? "Working…" : "Upload archive"}</Button>{message && <p aria-live="polite" className="text-sm text-muted-foreground">{message}</p>}</form></CardContent></Card>{message && <p aria-live="polite" className="text-sm text-muted-foreground lg:col-span-2">{message}</p>}</div>;
}
