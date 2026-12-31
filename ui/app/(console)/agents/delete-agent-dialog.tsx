"use client";

import { useState, type ReactElement } from "react";
import { WarningCircleIcon } from "@phosphor-icons/react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { refreshLiveOverview } from "@/hooks/use-live-overview";
import { agentDeleteError, agentDeleteMessage, agentDeleteOutcome, type AgentDeleteOutcome, type AgentDeleteResponse } from "@/lib/agent-delete";
import { apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import { markThreadListStale } from "@/lib/thread-list";

export function DeleteAgentDialog({ agent, open, onOpenChange, onDeleted, trigger }: {
  agent?: { id: string; name: string };
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDeleted: (id: string, outcome: AgentDeleteOutcome) => void;
  trigger?: ReactElement;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) setError("");
  }

  async function remove() {
    if (!agent) return;
    setBusy(true);
    setError("");
    try {
      const body = await apiSend<AgentDeleteResponse>(`agents/${encodeURIComponent(agent.id)}`, "DELETE");
      // Deleting also changes threads, schedules, and sandboxes.
      markThreadListStale();
      void refreshLiveOverview();
      toast.add({ ...agentDeleteMessage(body), type: "success" });
      onOpenChange(false);
      onDeleted(agent.id, agentDeleteOutcome(body));
    } catch (cause) {
      setError(agentDeleteError(errorStatus(cause), errorMessage(cause)));
    } finally {
      setBusy(false);
    }
  }

  return (
    <AlertDialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      {trigger && <AlertDialogTrigger render={trigger} />}
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">Delete {agent?.name}?</AlertDialogTitle>
          <AlertDialogDescription>
            An agent with task history is disabled and its schedules are paused, so you can still review past runs. An agent without task history is permanently deleted along with its schedules and memories, and its threads are detached. In both cases, idle sandboxes kept warm for its threads are deleted.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error && (
          <Alert variant="destructive">
            <WarningCircleIcon aria-hidden="true" />
            <AlertTitle>Could not delete agent</AlertTitle>
            <AlertDescription className="wrap-anywhere">{error}</AlertDescription>
          </Alert>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Keep agent</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Deleting…" : "Delete agent"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
