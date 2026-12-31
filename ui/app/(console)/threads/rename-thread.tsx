"use client";

import { useState, useSyncExternalStore } from "react";
import { BreadcrumbPage } from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { forgetPendingGets, onClientCacheReset } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { clearThreadRenames, getThreadRenames, maxThreadTitleBytes, recordThreadRename, subscribeThreadRenames, threadTitle, threadTitleBytes, threadTitleError, withRename, type ThreadRenames } from "@/lib/thread-list";

type Named = { id: string; title?: string; updatedAt?: string };

onClientCacheReset(clearThreadRenames);
const none: ThreadRenames = new Map();

export function useThreadRenames() {
  return useSyncExternalStore(subscribeThreadRenames, getThreadRenames, () => none);
}

export function ThreadBreadcrumbTitle({ thread }: { thread: Named }) {
  const title = threadTitle(withRename(thread, useThreadRenames()).title);
  return <BreadcrumbPage className="truncate" title={title}>{title}</BreadcrumbPage>;
}

function RenameForm({ thread, busy, setBusy, onDone }: { thread: Named; busy: boolean; setBusy: (busy: boolean) => void; onDone: () => void }) {
  const [value, setValue] = useState(thread.title?.trim() ?? "");
  const [failure, setFailure] = useState("");
  const title = value.trim();
  const tooLong = threadTitleError(title);
  const bytes = threadTitleBytes(title);
  const valid = Boolean(title) && !tooLong && title !== thread.title?.trim();

  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setFailure("");
    try {
      const response = await fetch(`/api/gateway/threads/${encodeURIComponent(thread.id)}`, {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ title }),
      });
      if (response.status === 403) throw new Error("You don't have permission to rename this thread.");
      if (response.status === 404) throw new Error("This thread no longer exists.");
      if (!response.ok) throw new Error(await readGatewayError(response));
      const saved = (await response.json()) as Named;
      forgetPendingGets();
      recordThreadRename(thread.id, { title: saved.title ?? title, updatedAt: saved.updatedAt ?? new Date().toISOString() });
      toast.add({ title: "Thread renamed", type: "success" });
      onDone();
    } catch (cause) {
      setFailure(cause instanceof Error ? cause.message : "Could not rename thread.");
    } finally {
      setBusy(false);
    }
  }

  const error = tooLong || failure;
  return (
    <form noValidate className="grid gap-4" onSubmit={save}>
      <Field data-invalid={Boolean(error) || undefined}>
        <div className="flex items-center justify-between gap-3">
          <FieldLabel htmlFor="rename-thread-title">Title</FieldLabel>
          {bytes > maxThreadTitleBytes * 0.75 && <span className="font-mono text-xs text-muted-foreground tabular-nums">{bytes} / {maxThreadTitleBytes}</span>}
        </div>
        <Input
          id="rename-thread-title"
          required
          autoComplete="off"
          value={value}
          readOnly={busy}
          aria-invalid={Boolean(error) || undefined}
          aria-describedby={error ? "rename-thread-error" : undefined}
          onFocus={(event) => event.currentTarget.select()}
          onChange={(event) => { setValue(event.target.value); setFailure(""); }}
        />
        {error && <FieldError id="rename-thread-error">{error}</FieldError>}
      </Field>
      <DialogFooter>
        <Button type="button" variant="outline" disabled={busy} onClick={onDone}>Cancel</Button>
        <Button type="submit" disabled={!valid || busy}>
          {busy && <Spinner data-icon="inline-start" />}
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}

// The API lets anyone who can open a thread rename it.
export function RenameThreadDialog({ thread, open, onOpenChange }: { thread?: Named; open: boolean; onOpenChange: (open: boolean) => void }) {
  const [busy, setBusy] = useState(false);
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent>
        <DialogHeader><DialogTitle>Rename thread</DialogTitle></DialogHeader>
        {thread && <RenameForm key={thread.id} thread={thread} busy={busy} setBusy={setBusy} onDone={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  );
}
