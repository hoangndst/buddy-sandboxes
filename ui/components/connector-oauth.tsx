"use client";

import { useState } from "react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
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
        <Input id="oauth-client-id" className="font-mono" autoComplete="off" value={value.clientId} disabled={disabled} required={requireClient} onChange={(event) => onChange({ ...value, clientId: event.target.value })} />
        {!requireClient && <FieldDescription>Leave blank to register a client automatically when the provider supports it.</FieldDescription>}
      </Field>
      <Field>
        <FieldLabel htmlFor="oauth-client-secret">Client secret (optional)</FieldLabel>
        <Input id="oauth-client-secret" type="password" autoComplete="new-password" value={value.clientSecret} disabled={disabled} onChange={(event) => onChange({ ...value, clientSecret: event.target.value })} />
      </Field>
      <Field>
        <FieldLabel htmlFor="oauth-scope">Scope (optional)</FieldLabel>
        <Input id="oauth-scope" className="font-mono" autoComplete="off" value={value.scope} disabled={disabled} placeholder="Provider default" onChange={(event) => onChange({ ...value, scope: event.target.value })} />
      </Field>
    </FieldGroup>
  );
}

export function OAuthActions({
  connector,
  credential,
  onChanged,
  size = "default",
}: {
  connector?: Connector;
  credential: ConnectorCredential;
  onChanged: () => void | Promise<void>;
  size?: "default" | "sm";
}) {
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const [requireClient, setRequireClient] = useState(false);
  const [client, setClient] = useState<OAuthClientDraft>(blankOAuthClient);
  const [error, setError] = useState("");
  const status = credential.oauthStatus;
  const label = status === "connected" || status === "expired" ? "Reconnect" : "Connect";
  const canStart = Boolean(connector && connector.kind === "mcp" && connector.enabled);

  async function start(options: OAuthClientDraft) {
    if (!connector) return;
    setBusy(true);
    setError("");
    try {
      await startOAuth(connector.slug, options);
    } catch (cause) {
      setBusy(false);
      if (needsOAuthClient(cause)) {
        setRequireClient(true);
        setOpen(true);
        setError("This provider does not support automatic client registration. Enter a client ID.");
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
    <div className="flex flex-wrap gap-2">
      {connector && (
        <>
          <Button type="button" size={size} variant={status === "connected" ? "outline" : "default"} disabled={busy || !canStart} onClick={() => void start(blankOAuthClient)}>
            {busy && !open && <Spinner data-icon="inline-start" />}
            {label}
          </Button>
          <Button type="button" size={size} variant="ghost" disabled={busy || !canStart} onClick={() => { setError(""); setRequireClient(false); setOpen(true); }}>
            Use own client
          </Button>
        </>
      )}
      {(status === "connected" || status === "expired") && (
        <AlertDialog>
          <AlertDialogTrigger render={<Button type="button" size={size} variant="outline" disabled={busy} />}>Disconnect</AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Disconnect {credential.name}?</AlertDialogTitle>
              <AlertDialogDescription>Stored OAuth tokens are cleared. Connectors using this credential stop working until you reconnect.</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancel</AlertDialogCancel>
              <AlertDialogAction variant="destructive" onClick={() => void disconnect()}>Disconnect</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
      <Dialog open={open} onOpenChange={(next) => { if (!busy) setOpen(next); }}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle>OAuth client</DialogTitle>
            <DialogDescription>You will be sent to the provider to authorize this connector.</DialogDescription>
          </DialogHeader>
          <form className="flex flex-col gap-4" onSubmit={(event) => { event.preventDefault(); void start(client); }}>
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
            <OAuthClientFields value={client} onChange={setClient} disabled={busy} requireClient={requireClient} />
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy || (requireClient && !client.clientId.trim())}>
                {busy && <Spinner data-icon="inline-start" />}
                Continue to provider
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
