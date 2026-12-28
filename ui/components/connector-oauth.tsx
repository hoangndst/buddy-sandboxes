"use client";

import { useState } from "react";
import { DotsThreeIcon } from "@phosphor-icons/react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { disconnectOAuth, needsOAuthClient, oauthErrorMessage, startOAuth } from "@/lib/connector-client";
import type { Connector, ConnectorCredential } from "@/lib/connector-types";

export type OAuthClientDraft = { clientId: string; clientSecret: string; scope: string };
export const blankOAuthClient: OAuthClientDraft = { clientId: "", clientSecret: "", scope: "" };

export function OAuthClientFields({ value, onChange, disabled, requireClient }: { value: OAuthClientDraft; onChange: (value: OAuthClientDraft) => void; disabled?: boolean; requireClient?: boolean }) {
  return (
    <FieldGroup>
      <Field>
        <FieldLabel htmlFor="oauth-client-id">Client ID{requireClient ? "" : " (optional)"}</FieldLabel>
        <Input id="oauth-client-id" className="font-mono" autoComplete="off" value={value.clientId} disabled={disabled} required={requireClient} placeholder={requireClient ? undefined : "Auto-register"} onChange={(event) => onChange({ ...value, clientId: event.target.value })} />
      </Field>
      <Field>
        <FieldLabel htmlFor="oauth-client-secret">Client secret (optional)</FieldLabel>
        <Input id="oauth-client-secret" type="password" autoComplete="new-password" value={value.clientSecret} disabled={disabled} onChange={(event) => onChange({ ...value, clientSecret: event.target.value })} />
      </Field>
      <Field>
        <FieldLabel htmlFor="oauth-scope">Scope (optional)</FieldLabel>
        <Input id="oauth-scope" className="font-mono" autoComplete="off" value={value.scope} disabled={disabled} placeholder="Default" onChange={(event) => onChange({ ...value, scope: event.target.value })} />
      </Field>
    </FieldGroup>
  );
}

export function OAuthActions({
  connector,
  credential,
  onChanged,
  promptClient = false,
}: {
  connector: Connector;
  credential: ConnectorCredential;
  onChanged: () => void | Promise<void>;
  promptClient?: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(promptClient);
  const [requireClient, setRequireClient] = useState(promptClient);
  const [confirming, setConfirming] = useState(false);
  const [client, setClient] = useState<OAuthClientDraft>(blankOAuthClient);
  const [error, setError] = useState("");
  const status = credential.oauthStatus;
  const linked = status === "connected" || status === "expired";
  const canStart = connector.kind === "mcp" && connector.enabled;

  async function start(options: OAuthClientDraft) {
    setBusy(true);
    setError("");
    try {
      await startOAuth(connector.slug, options);
    } catch (cause) {
      setBusy(false);
      if (needsOAuthClient(cause)) {
        setRequireClient(true);
        setOpen(true);
        return;
      }
      if (open) setError(oauthErrorMessage(cause));
      else toast.add({ title: "Could not start OAuth", description: oauthErrorMessage(cause), type: "error" });
    }
  }

  async function disconnect() {
    setBusy(true);
    try {
      await disconnectOAuth(credential.id);
      toast.add({ title: "OAuth disconnected", type: "success" });
      await onChanged();
    } catch (cause) {
      toast.add({ title: "Could not disconnect OAuth", description: oauthErrorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex gap-2">
      <Button type="button" variant="outline" disabled={busy || !canStart} onClick={() => void start(blankOAuthClient)}>
        {busy && !open && <Spinner data-icon="inline-start" />}
        {linked ? "Reconnect" : "Connect OAuth"}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger render={<Button type="button" variant="outline" size="icon" aria-label="OAuth options" disabled={busy || (!canStart && !linked)} />}>
          <DotsThreeIcon weight="bold" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuItem disabled={!canStart} onClick={() => { setError(""); setRequireClient(false); setOpen(true); }}>Custom client</DropdownMenuItem>
          </DropdownMenuGroup>
          {linked && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem variant="destructive" onClick={() => setConfirming(true)}>Disconnect</DropdownMenuItem>
              </DropdownMenuGroup>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Disconnect {credential.name}?</AlertDialogTitle>
            <AlertDialogDescription>Connectors using this credential stop working until you reconnect.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => { setConfirming(false); void disconnect(); }}>Disconnect</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Dialog open={open} onOpenChange={(next) => { if (!busy) setOpen(next); }}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle>OAuth client</DialogTitle>
          </DialogHeader>
          <form className="flex flex-col gap-4" onSubmit={(event) => { event.preventDefault(); void start(client); }}>
            <OAuthClientFields value={client} onChange={setClient} disabled={busy} requireClient={requireClient} />
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy || (requireClient && !client.clientId.trim())}>
                {busy && <Spinner data-icon="inline-start" />}
                Authorize
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
