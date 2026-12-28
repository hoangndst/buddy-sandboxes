"use client";

import { useEffect, useState } from "react";
import { CaretDownIcon, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { connectorGet, disconnectOAuth, needsOAuthClient, oauthErrorMessage, startOAuth } from "@/lib/connector-client";
import { oauthScopes, type Connector, type ConnectorCatalogItem, type ConnectorCredential } from "@/lib/connector-types";

export type OAuthClientDraft = { clientId: string; clientSecret: string; scope: string };
export const blankOAuthClient: OAuthClientDraft = { clientId: "", clientSecret: "", scope: "" };

export function OAuthAdvanced({
  value,
  onChange,
  open,
  onOpenChange,
  disabled,
  requireClient,
  template,
}: {
  value: OAuthClientDraft;
  onChange: (value: OAuthClientDraft) => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  disabled?: boolean;
  requireClient?: boolean;
  template?: ConnectorCatalogItem;
}) {
  const missing = Boolean(requireClient && !value.clientId.trim());
  const templateDefault = Boolean(template?.defaultOAuthClientId) && !requireClient;
  const usesDefault = templateDefault && !value.clientId.trim();
  return (
    <Collapsible open={open} onOpenChange={onOpenChange} className="flex min-w-0 flex-col gap-4">
      <CollapsibleTrigger render={<Button type="button" variant="ghost" size="sm" className="group -ml-2 self-start px-2" disabled={disabled} />}>
        Advanced
        <CaretDownIcon data-icon="inline-end" className="transition-transform group-data-panel-open:rotate-180" aria-hidden="true" />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <FieldGroup>
          <Field data-invalid={missing || undefined}>
            <FieldLabel htmlFor="oauth-client-id">Client ID{requireClient ? "" : " (optional)"}</FieldLabel>
            <Input id="oauth-client-id" className="font-mono" autoComplete="off" value={value.clientId} disabled={disabled} required={requireClient} aria-invalid={missing || undefined} placeholder={requireClient ? undefined : templateDefault ? "Template default" : "Auto-register"} onChange={(event) => onChange({ ...value, clientId: event.target.value })} />
            {missing && <FieldError>This provider requires a client ID.</FieldError>}
          </Field>
          <Field>
            <FieldLabel htmlFor="oauth-client-secret">Client secret (optional)</FieldLabel>
            <Input id="oauth-client-secret" type="password" autoComplete="new-password" value={value.clientSecret} disabled={disabled} placeholder={usesDefault && template?.hasDefaultOAuthClientSecret ? "Template default" : undefined} onChange={(event) => onChange({ ...value, clientSecret: event.target.value })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="oauth-scope">Scope (optional)</FieldLabel>
            <Input id="oauth-scope" className="font-mono" autoComplete="off" value={value.scope} disabled={disabled} placeholder={usesDefault && template?.defaultOAuthScope ? template.defaultOAuthScope : "Default"} onChange={(event) => onChange({ ...value, scope: event.target.value })} />
          </Field>
        </FieldGroup>
      </CollapsibleContent>
    </Collapsible>
  );
}

export function OAuthScopes({ scope, align = "end" }: { scope?: string; align?: "start" | "end" }) {
  const [query, setQuery] = useState("");
  const scopes = oauthScopes(scope);
  if (scopes.length === 0) return null;
  if (scopes.length === 1) return <span className="block truncate font-mono" title={scopes[0]}>{scopes[0]}</span>;
  const needle = query.trim().toLowerCase();
  const visible = needle ? scopes.filter((item) => item.toLowerCase().includes(needle)) : scopes;
  return (
    <Popover onOpenChange={(open) => { if (!open) setQuery(""); }}>
      <PopoverTrigger className="cursor-pointer whitespace-nowrap tabular-nums underline decoration-dotted underline-offset-4 hover:text-foreground hover:decoration-solid focus-visible:ring-1 focus-visible:ring-ring/50 focus-visible:outline-none">
        {scopes.length} scopes
      </PopoverTrigger>
      <PopoverContent align={align} className="max-h-(--available-height) w-80 max-w-[calc(100vw-2rem)]">
        <PopoverTitle className="flex items-center justify-between gap-2 text-xs">
          Scopes
          <span className="font-mono font-normal tabular-nums text-muted-foreground">{needle ? `${visible.length}/${scopes.length}` : scopes.length}</span>
        </PopoverTitle>
        <InputGroup>
          <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
          <InputGroupInput type="search" aria-label="Search scopes" placeholder="Search scopes" value={query} onChange={(event) => setQuery(event.target.value)} />
        </InputGroup>
        <ul className="flex max-h-64 min-h-0 flex-col divide-y overflow-y-auto border" aria-label="OAuth scopes">
          {visible.map((item) => <li key={item} className="px-2 py-1.5 font-mono wrap-anywhere">{item}</li>)}
          {visible.length === 0 && <li className="px-2 py-1.5 text-muted-foreground">No matching scopes</li>}
        </ul>
      </PopoverContent>
    </Popover>
  );
}

export function OAuthDialog({ slug, title, catalogSlug, template, onClose }: { slug: string; title: string; catalogSlug?: string; template?: ConnectorCatalogItem; onClose: () => void }) {
  const [loaded, setLoaded] = useState<ConnectorCatalogItem>();
  const [client, setClient] = useState<OAuthClientDraft>(blankOAuthClient);
  const [advanced, setAdvanced] = useState(false);
  const [requireClient, setRequireClient] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!advanced || !catalogSlug || template || loaded) return;
    const controller = new AbortController();
    void connectorGet<{ items: ConnectorCatalogItem[] | null }>("connector-catalog", controller.signal)
      .then((body) => { if (!controller.signal.aborted) setLoaded(body.items?.find((item) => item.slug === catalogSlug)); })
      .catch(() => undefined);
    return () => controller.abort();
  }, [advanced, catalogSlug, template, loaded]);

  async function start(event: React.FormEvent) {
    event.preventDefault();
    if (requireClient && !client.clientId.trim()) return setAdvanced(true);
    setBusy(true);
    setError("");
    try {
      await startOAuth(slug, client);
    } catch (cause) {
      setBusy(false);
      if (needsOAuthClient(cause)) {
        setRequireClient(true);
        setAdvanced(true);
        return;
      }
      setError(oauthErrorMessage(cause));
    }
  }

  return (
    <Dialog open onOpenChange={(next) => { if (!next && !busy) onClose(); }}>
      <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="wrap-anywhere">Authorize <span className="font-mono">{slug}</span> with its provider.</DialogDescription>
        </DialogHeader>
        <form className="flex min-w-0 flex-col gap-4" noValidate onSubmit={(event) => void start(event)}>
          <OAuthAdvanced value={client} onChange={setClient} open={advanced} onOpenChange={setAdvanced} disabled={busy} requireClient={requireClient} template={template ?? loaded} />
          {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={busy}>
              {busy && <Spinner data-icon="inline-start" />}
              Authorize
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function OAuthActions({
  connector,
  credential,
  template,
  onChanged,
}: {
  connector: Connector;
  template?: ConnectorCatalogItem;
  credential: ConnectorCredential;
  onChanged: () => void | Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const status = credential.oauthStatus;
  const linked = status === "connected" || status === "expired";
  const label = linked ? "Reconnect" : "Connect OAuth";
  const canStart = connector.kind === "mcp" && connector.enabled;

  async function disconnect() {
    setBusy(true);
    try {
      await disconnectOAuth(credential.id);
      setConfirming(false);
      toast.add({ title: "OAuth disconnected", type: "success" });
      await onChanged();
    } catch (cause) {
      toast.add({ title: "Could not disconnect OAuth", description: oauthErrorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Button type="button" variant="outline" disabled={busy || !canStart} onClick={() => setOpen(true)}>{label}</Button>
      {linked && (
        <AlertDialog open={confirming} onOpenChange={setConfirming}>
          <AlertDialogTrigger render={<Button type="button" variant="outline" disabled={busy} />}>Disconnect</AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle className="max-w-full wrap-anywhere">Disconnect {credential.name}?</AlertDialogTitle>
              <AlertDialogDescription>Connectors using this credential stop working until you reconnect.</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancel</AlertDialogCancel>
              <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void disconnect()}>Disconnect</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
      {open && <OAuthDialog slug={connector.slug} title={label} catalogSlug={connector.catalogSlug} template={template} onClose={() => setOpen(false)} />}
    </>
  );
}
