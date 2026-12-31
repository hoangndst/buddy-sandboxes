"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { TrashIcon } from "@phosphor-icons/react";
import { CopyButton } from "@/components/copy-button";
import { MarkdownContent } from "@/components/markdown-content";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { keepLineBreaks } from "@/lib/agent-context";
import { readGatewayError } from "@/lib/gateway-error";
import { DeleteAgentDialog } from "@/app/(console)/agents/delete-agent-dialog";

export function AgentMarkdownCard({ title, content, source = false, preserveBreaks = false }: { title: string; content: string; source?: boolean; preserveBreaks?: boolean }) {
  const [mode, setMode] = useState<"rendered" | "source">("rendered");
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="self-center">{title}</CardTitle>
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
          <MarkdownContent content={preserveBreaks ? keepLineBreaks(content) : content} />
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
  const [saved, setSaved] = useState(initial);
  if (saved !== initial) {
    setSaved(initial);
    setEnabled(initial);
  }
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

export function DeleteAgentButton({ id, name }: { id: string; name: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  return (
    <DeleteAgentDialog
      agent={{ id, name }}
      open={open}
      onOpenChange={setOpen}
      onDeleted={() => {
        router.push("/agents");
        router.refresh();
      }}
      trigger={<Button variant="destructive" className="w-full"><TrashIcon data-icon="inline-start" aria-hidden="true" />Delete agent</Button>}
    />
  );
}
