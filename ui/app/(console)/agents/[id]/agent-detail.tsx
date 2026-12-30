"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { TrashIcon } from "@phosphor-icons/react";
import { CopyButton } from "@/components/copy-button";
import { MarkdownContent } from "@/components/markdown-content";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { readGatewayError } from "@/lib/gateway-error";

export function AgentMarkdownCard({ title, content, source = false }: { title: string; content: string; source?: boolean }) {
  const [mode, setMode] = useState<"rendered" | "source">("rendered");
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardAction className="flex items-center gap-1">
          {source && (
            <ToggleGroup
              aria-label={`${title} view`}
              value={[mode]}
              onValueChange={(values) => { const next = values[0]; if (next === "rendered" || next === "source") setMode(next); }}
              variant="outline"
              size="sm"
              spacing={0}
            >
              <ToggleGroupItem value="rendered">Preview</ToggleGroupItem>
              <ToggleGroupItem value="source">Source</ToggleGroupItem>
            </ToggleGroup>
          )}
          <CopyButton value={content} label={title} />
        </CardAction>
      </CardHeader>
      <CardContent>
        {mode === "rendered" ? (
          <MarkdownContent content={content} />
        ) : (
          <pre className="overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-xs leading-relaxed">{content}</pre>
        )}
      </CardContent>
    </Card>
  );
}

export function AgentEnabledSwitch({ id, enabled: initial }: { id: string; enabled: boolean }) {
  const router = useRouter();
  const [enabled, setEnabled] = useState(initial);
  const [saving, setSaving] = useState(false);
  async function toggle(next: boolean) {
    setSaving(true);
    setEnabled(next);
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(id)}`, {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ enabled: next }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: next ? "Agent enabled" : "Agent disabled", type: "success" });
      router.refresh();
    } catch (cause) {
      setEnabled(!next);
      toast.add({ title: "Could not update agent", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setSaving(false);
    }
  }
  return (
    <Field orientation="horizontal">
      <FieldLabel htmlFor="agent-detail-enabled">Enabled</FieldLabel>
      <Switch id="agent-detail-enabled" checked={enabled} disabled={saving} onCheckedChange={(next) => void toggle(next)} />
    </Field>
  );
}

export function RemoveAgentButton({ id, name }: { id: string; name: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  async function remove() {
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: "Agent removed or disabled", type: "success" });
      // An agent with task history is only disabled, so this page can come back.
      setOpen(false);
      router.push("/agents");
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not remove agent", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusy(false);
    }
  }
  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <AlertDialogTrigger render={<Button variant="destructive-outline" className="w-full" disabled={busy} />}>
        <TrashIcon data-icon="inline-start" aria-hidden="true" />
        Remove agent
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Remove {name}?</AlertDialogTitle>
          <AlertDialogDescription>Agents with task history are disabled so you can still review past runs.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Keep agent</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>
            {busy && <Spinner data-icon="inline-start" />}
            Remove agent
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
