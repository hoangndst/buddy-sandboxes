"use client";

import { useState } from "react";
import { Copy, DotsThree, XCircle } from "@phosphor-icons/react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useRefreshWhile } from "@/hooks/use-refresh-while";
import { apiGet, errorStatus } from "@/lib/api-client";
import { readGatewayError } from "@/lib/gateway-error";

export function TaskActions({
  id,
  status,
  terminal,
}: {
  id: string;
  status: string;
  terminal: boolean;
}) {
  const updates = useRefreshWhile(!terminal, async () => {
    try {
      return (await apiGet<{ status: string }>(`tasks/${encodeURIComponent(id)}`)).status !== status;
    } catch (cause) {
      // Let the page handle a lost session or a deleted task.
      if ([401, 404].includes(errorStatus(cause))) return true;
      throw cause;
    }
  });
  const [busy, setBusy] = useState(false);
  const [cancelOpen, setCancelOpen] = useState(false);

  async function copyId() {
    try {
      await navigator.clipboard.writeText(id);
      toast.add({ title: "Copied task ID", type: "success" });
    } catch {
      toast.add({ title: "Could not copy task ID", type: "error" });
    }
  }

  async function cancelTask() {
    setBusy(true);
    try {
      const response = await fetch(
        `/api/gateway/tasks/${encodeURIComponent(id)}/cancel`,
        { method: "POST" },
      );
      if (!response.ok) {
        throw new Error(await readGatewayError(response));
      }
      toast.add({ title: "Task cancellation requested", type: "success" });
      setCancelOpen(false);
      updates.resume();
    } catch (cause) {
      toast.add({
        title: "Could not cancel task",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              type="button"
              variant="outline"
              size="icon-sm"
              aria-label="More task actions"
              disabled={busy}
            />
          }
        >
          {busy ? <Spinner /> : <DotsThree aria-hidden="true" />}
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuItem onClick={() => void copyId()}>
              <Copy aria-hidden="true" />
              Copy ID
            </DropdownMenuItem>
          </DropdownMenuGroup>
          {!terminal && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem
                  variant="destructive"
                  onClick={() => setCancelOpen(true)}
                >
                  <XCircle aria-hidden="true" />
                  Cancel
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <AlertDialog
        open={cancelOpen}
        onOpenChange={(open) => {
          if (!open && !busy) setCancelOpen(false);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Cancel task {id}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              This stops the run. You can&apos;t resume it.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Keep running</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={() => void cancelTask()}
            >
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Cancelling…" : "Cancel task"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
