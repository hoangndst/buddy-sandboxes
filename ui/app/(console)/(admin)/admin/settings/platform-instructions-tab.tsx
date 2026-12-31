"use client";

import { useEffect, useState } from "react";
import { ArrowCounterClockwiseIcon, LockSimpleIcon, PencilSimpleIcon } from "@phosphor-icons/react";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { MarkdownField } from "@/components/markdown-field";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { maxPlatformInstructionsBytes, type PlatformInstructions } from "@/lib/agent-context";
import { utf8Bytes } from "@/lib/bytes";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";

const path = "admin/platform-instructions";

function read(body: PlatformInstructions | undefined) {
  if (!body || typeof body.content !== "string") throw new Error("The API returned an unexpected response.");
  return body;
}

export function PlatformInstructionsTab({ viewer }: { viewer?: { id: string; name: string } }) {
  const [saved, setSaved] = useState<PlatformInstructions>();
  const [draft, setDraft] = useState("");
  const [error, setError] = useState<{ message: string; status: number }>();
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState<"" | "save" | "reset">("");
  const [confirmReset, setConfirmReset] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    apiGet<PlatformInstructions>(path, controller.signal).then(read).then((body) => {
      if (controller.signal.aborted) return;
      setSaved(body);
      setDraft(body.content);
    }).catch((cause: unknown) => {
      if (!controller.signal.aborted) setError({ message: errorMessage(cause), status: errorStatus(cause) });
    });
    return () => controller.abort();
  }, [attempt]);

  const content = draft.trim();
  const dirty = saved !== undefined && content !== saved.content.trim();
  const maxBytes = saved?.maxBytes || maxPlatformInstructionsBytes;
  const canSave = dirty && content !== "" && utf8Bytes(content) <= maxBytes && !busy;

  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  async function write(kind: "save" | "reset") {
    setBusy(kind);
    try {
      const body = read(kind === "save"
        ? await apiSend<PlatformInstructions>(path, "PUT", { content })
        : await apiSend<PlatformInstructions>(`${path}/reset`, "POST"));
      setSaved(body);
      setDraft(body.content);
      setConfirmReset(false);
      toast.add({ title: kind === "save" ? "Platform instructions saved" : "Default instructions restored", type: "success" });
    } catch (cause) {
      toast.add({ title: kind === "save" ? "Could not save instructions" : "Could not reset instructions", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy("");
    }
  }

  if (error?.status === 403) {
    return (
      <Empty className="border">
        <EmptyHeader>
          <EmptyMedia variant="icon"><LockSimpleIcon aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>Platform admin access required</EmptyTitle>
          <EmptyDescription>Only platform admins can view or change these instructions.</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }
  if (error) return <LoadError title="Could not load platform instructions" message={error.message} onRetry={() => { setError(undefined); setAttempt((n) => n + 1); }} />;
  if (!saved) return <Skeleton role="status" className="h-96 rounded-lg w-full" aria-label="Loading platform instructions" />;

  const editor = viewer && saved.updatedBy === viewer.id ? viewer.name : undefined;
  return (
    <Card className="min-w-0">
      <CardHeader>
        <div className="flex flex-wrap items-center gap-2">
          <CardTitle>Platform instructions</CardTitle>
          {saved.isDefault
            ? <Badge variant="muted">Default</Badge>
            : <Badge variant="secondary" className="text-primary"><PencilSimpleIcon data-icon="inline-start" aria-hidden="true" />Custom override</Badge>}
        </div>
        <CardDescription>Standing rules for every agent on the platform. Changes apply to new runs right away.</CardDescription>
        {!saved.isDefault && (editor || saved.updatedAt) && (
          <CardDescription className="wrap-anywhere">
            Updated
            {saved.updatedAt && <> <RelativeTime value={saved.updatedAt} /></>}
            {editor && <> by {editor}</>}
          </CardDescription>
        )}
      </CardHeader>
      <CardContent>
        <form id="platform-instructions-form" onSubmit={(event) => { event.preventDefault(); if (canSave) void write("save"); }}>
          <MarkdownField
            id="platform-instructions"
            label="Instructions"
            value={draft}
            onChange={setDraft}
            rows={22}
            maxBytes={maxBytes}
            disabled={Boolean(busy)}
            error={content === "" ? "Instructions can't be empty." : undefined}
            editorClassName="h-80 min-h-48 sm:h-[clamp(16rem,calc(100dvh-29rem),40rem)]"
            previewClassName="sm:max-h-[clamp(16rem,calc(100dvh-29rem),40rem)]"
          />
        </form>
      </CardContent>
      <CardFooter className="flex-col-reverse items-stretch gap-2 sm:flex-row sm:items-center">
        <Button variant="outline" className="sm:mr-auto" disabled={saved.isDefault || Boolean(busy)} onClick={() => setConfirmReset(true)}>
          <ArrowCounterClockwiseIcon data-icon="inline-start" aria-hidden="true" />
          Reset to default
        </Button>
        {dirty && <Button variant="ghost" disabled={Boolean(busy)} onClick={() => setDraft(saved.content)}>Discard changes</Button>}
        <Button type="submit" form="platform-instructions-form" disabled={!canSave}>
          {busy === "save" && <Spinner data-icon="inline-start" />}
          {busy === "save" ? "Saving…" : "Save instructions"}
        </Button>
      </CardFooter>
      <AlertDialog open={confirmReset} onOpenChange={(open) => { if (!busy) setConfirmReset(open); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Reset to default instructions?</AlertDialogTitle>
            <AlertDialogDescription>This deletes the custom override{dirty ? " and your unsaved changes" : ""}. Every agent goes back to the built-in instructions.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={Boolean(busy)}>Keep override</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={Boolean(busy)} onClick={() => void write("reset")}>
              {busy === "reset" && <Spinner data-icon="inline-start" />}
              Reset to default
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
