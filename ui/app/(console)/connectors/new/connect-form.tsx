"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { blankOAuthClient, OAuthClientFields, type OAuthClientDraft } from "@/components/connector-oauth";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { connectorGet, connectorSend, errorMessage, needsOAuthClient, oauthErrorMessage, startOAuth } from "@/lib/connector-client";
import {
  authTypeLabel,
  connectorHref,
  connectorKinds,
  denyAllRules,
  denyAllTools,
  kindLabel,
  shortSha,
  slugPattern,
  staticAuthTypes,
  upstreamError,
  type Connector,
  type ConnectorCatalogItem,
  type ConnectorCredential,
} from "@/lib/connector-types";

function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2">
      <Badge variant="outline" className="font-mono tabular-nums">{step}</Badge>
      {title}
    </FieldLegend>
  );
}

type Loaded = { template?: ConnectorCatalogItem; credentials: ConnectorCredential[] };

export function ConnectForm({ catalogSlug }: { catalogSlug?: string }) {
  const [loaded, setLoaded] = useState<Loaded>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [generation, setGeneration] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.all([
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", controller.signal),
      catalogSlug ? connectorGet<ConnectorCatalogItem>(`connector-catalog/${encodeURIComponent(catalogSlug)}`, controller.signal) : Promise.resolve(undefined),
    ]).then(([body, template]) => {
      if (controller.signal.aborted) return;
      setLoaded({ template, credentials: body.credentials ?? [] });
      setError("");
    }).catch((cause) => {
      if (!controller.signal.aborted) setError(errorMessage(cause));
    });
    return () => controller.abort();
  }, [catalogSlug, attempt]);

  if (error) return <LoadError title={catalogSlug ? "Could not load catalog template" : "Could not load credentials"} message={error} onRetry={() => { setError(""); setAttempt((n) => n + 1); }} />;
  if (!loaded) return <TableSkeleton label="Loading connector form" />;
  return (
    <ConnectFormBody
      key={generation}
      {...loaded}
      onDone={() => {
        setGeneration((n) => n + 1);
        setAttempt((n) => n + 1);
      }}
    />
  );
}

function ConnectFormBody({ template, credentials, onDone }: Loaded & { onDone: () => void }) {
  const router = useRouter();
  const defaultAuth = template && (staticAuthTypes as string[]).includes(template.defaultAuthType) ? template.defaultAuthType : "bearer";
  const [slug, setSlug] = useState(template?.slug ?? "");
  const [displayName, setDisplayName] = useState(template?.displayName ?? "");
  const [description, setDescription] = useState(template?.description ?? "");
  const [kind, setKind] = useState(template?.kind ?? "mcp");
  const [upstreamUrl, setUpstreamUrl] = useState(template?.defaultUpstreamUrl ?? "");
  const [enabled, setEnabled] = useState(true);
  const [rateLimit, setRateLimit] = useState("");
  const [method, setMethod] = useState<"static" | "oauth2">(template?.defaultAuthType === "oauth2" ? "oauth2" : "static");
  const [source, setSource] = useState<"new" | "existing">("new");
  const [credentialId, setCredentialId] = useState("");
  const [credName, setCredName] = useState("");
  const [authType, setAuthType] = useState(defaultAuth);
  const [secret, setSecret] = useState("");
  const [headerName, setHeaderName] = useState(template?.defaultHeaderName ?? "");
  const [queryParam, setQueryParam] = useState(template?.defaultQueryParam ?? "");
  const [username, setUsername] = useState("");
  const [oauthClient, setOAuthClient] = useState<OAuthClientDraft>(blankOAuthClient);
  const [showClient, setShowClient] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [submitted, setSubmitted] = useState(false);

  const oauth = method === "oauth2" && kind === "mcp";
  const reusable = credentials.filter((item) => (item.authType === "oauth2") === oauth);
  const useExisting = source === "existing" && reusable.length > 0;
  const existing = reusable.find((item) => item.id === credentialId);
  const effectiveAuth = useExisting ? existing?.authType : oauth ? "oauth2" : authType;
  const credentialName = credName.trim() || (slug.trim() ? `${slug.trim()}-${oauth ? "oauth" : "key"}` : "");
  const slugError = slugPattern.test(slug.trim()) ? "" : "Use lowercase letters, numbers, and hyphens.";
  const urlError = upstreamError(upstreamUrl, effectiveAuth);
  const rate = rateLimit.trim() ? Number(rateLimit) : 0;
  const rateError = Number.isInteger(rate) && rate >= 0 ? "" : "Enter a whole number of 0 or more.";
  const startsOAuth = oauth && !(useExisting && existing?.oauthStatus === "connected");
  const submitLabel = startsOAuth ? "Create and authorize" : "Create connector";

  function changeKind(next: string) {
    setKind(next);
    if (next !== "mcp" && method === "oauth2") {
      setMethod("static");
      setCredentialId("");
    }
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (busy) return;
    if (slugError || urlError || rateError) return setError(slugError || urlError || rateError);
    if (useExisting && !existing) return setError("Choose a connector credential.");
    setBusy(true);
    setError("");
    let createdCredential: string | undefined;
    try {
      let nextCredentialId = existing?.id ?? "";
      if (!useExisting) {
        const type = oauth ? "oauth2" : authType;
        const created = await connectorSend<ConnectorCredential>("connector-credentials", "POST", {
          name: credentialName,
          authType: type,
          value: oauth ? "" : secret,
          ...(type === "header" ? { headerName: headerName.trim() } : {}),
          ...(type === "query" ? { queryParam: queryParam.trim() } : {}),
          ...(type === "basic" ? { username: username.trim() } : {}),
        });
        if (!created?.id) throw new Error("Credential was created without an id.");
        createdCredential = nextCredentialId = created.id;
      }
      const guardRules = Boolean(template?.suggestedRules?.length);
      const guardTools = Boolean(template?.suggestedAllowedTools?.length);
      const created = await connectorSend<Connector>("connectors", "POST", {
        slug: slug.trim(),
        displayName: displayName.trim(),
        description: description.trim(),
        kind,
        upstreamUrl: upstreamUrl.trim(),
        credentialId: nextCredentialId,
        enabled: oauth ? true : enabled,
        ...(rate ? { rateLimitRps: rate } : {}),
        ...(template ? { catalogSlug: template.slug } : {}),
        rules: guardRules ? denyAllRules : [],
        allowedTools: guardTools ? denyAllTools : [],
      });
      createdCredential = undefined;
      const connectorSlug = created?.slug || slug.trim();
      if (guardRules || guardTools) {
        await connectorSend(`connectors/${encodeURIComponent(connectorSlug)}`, "PATCH", {
          ...(guardRules ? { rules: [] } : {}),
          ...(guardTools ? { allowedTools: [] } : {}),
        }).catch(() => undefined);
      }
      const href = connectorHref(connectorSlug);
      if (startsOAuth) {
        try {
          await startOAuth(connectorSlug, oauthClient);
          return;
        } catch (cause) {
          toast.add({
            title: "Connector created, but OAuth did not start",
            description: needsOAuthClient(cause) ? "This provider needs a client ID. Choose Use own client to continue." : oauthErrorMessage(cause),
            type: "error",
          });
          router.push(href);
          onDone();
          return;
        }
      }
      toast.add({ title: "Connector created", description: kind === "mcp" ? "Choose the tools this connector may call." : "Add the requests this connector may make.", type: "success" });
      router.push(`${href}?setup=1`);
      onDone();
    } catch (cause) {
      if (createdCredential) await connectorSend(`connector-credentials/${encodeURIComponent(createdCredential)}`, "DELETE").catch(() => undefined);
      setError(oauth ? oauthErrorMessage(cause) : errorMessage(cause));
      setBusy(false);
    }
  }

  const summaryRows: [string, string][] = [
    ["Kind", kindLabel(kind)],
    ["Upstream", upstreamUrl.trim() || "-"],
    ["Auth", effectiveAuth ? authTypeLabel(effectiveAuth) : "-"],
    ["Credential", (useExisting ? existing?.name : credentialName) || "-"],
    ["Rate limit", rate ? `${rate} rps` : "Default"],
    ["Policy", "Deny all"],
  ];

  return (
    <form onSubmit={(event) => void submit(event)} className="grid min-w-0 gap-8 pb-20 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <FieldGroup className="min-w-0">
        {template && (
          <Card size="sm">
            <CardContent className="flex min-w-0 items-start gap-3">
              <ConnectorIcon iconKey={template.iconKey} iconUrl={template.iconUrl} size="lg" />
              <div className="flex min-w-0 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium">{template.displayName}</span>
                  <Badge variant="outline">{kindLabel(template.kind)}</Badge>
                  {template.plugin?.version && <Badge variant="secondary" className="font-mono">v{template.plugin.version.replace(/^v/, "")}</Badge>}
                  {template.plugin?.commitSha && <Badge variant="muted" className="font-mono">{shortSha(template.plugin.commitSha)}</Badge>}
                </div>
                {template.description && <p className="line-clamp-2 text-muted-foreground">{template.description}</p>}
              </div>
            </CardContent>
          </Card>
        )}

        <FieldSet className="min-w-0">
          <SectionLegend step={1} title="Connector" />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="connector-name">Display name</FieldLabel>
              <Input id="connector-name" autoComplete="off" value={displayName} disabled={busy} placeholder="Linear" onChange={(event) => setDisplayName(event.target.value)} />
            </Field>
            <Field data-invalid={submitted && slugError ? true : undefined}>
              <FieldLabel htmlFor="connector-slug">Slug</FieldLabel>
              <Input id="connector-slug" autoComplete="off" className="font-mono" required value={slug} disabled={busy} placeholder="linear" aria-invalid={submitted && slugError ? true : undefined} onChange={(event) => setSlug(event.target.value)} />
              {submitted && slugError ? <FieldError>{slugError}</FieldError> : <FieldDescription>Used by agents to reach this connector.</FieldDescription>}
            </Field>
            <Field data-disabled={template ? true : undefined}>
              <FieldLabel htmlFor="connector-kind">Kind</FieldLabel>
              <OptionSelect id="connector-kind" value={kind} disabled={busy || Boolean(template)} options={connectorKinds.map((value) => ({ value, label: kindLabel(value) }))} onChange={changeKind} />
            </Field>
            <Field data-invalid={submitted && rateError ? true : undefined}>
              <FieldLabel htmlFor="connector-rate">Rate limit (optional)</FieldLabel>
              <Input id="connector-rate" type="number" min="0" step="1" inputMode="numeric" value={rateLimit} disabled={busy} placeholder="Default" onChange={(event) => setRateLimit(event.target.value)} />
              {submitted && rateError ? <FieldError>{rateError}</FieldError> : <FieldDescription>Requests per second.</FieldDescription>}
            </Field>
          </div>
          <Field data-invalid={submitted && urlError ? true : undefined}>
            <FieldLabel htmlFor="connector-url">Upstream URL</FieldLabel>
            <Input
              id="connector-url"
              autoComplete="off"
              className="font-mono"
              required
              value={upstreamUrl}
              disabled={busy}
              placeholder={kind === "mcp" ? "https://mcp.example.com/mcp" : kind === "git" ? "https://github.com" : "https://api.example.com"}
              aria-invalid={submitted && urlError ? true : undefined}
              onChange={(event) => setUpstreamUrl(event.target.value)}
            />
            {submitted && urlError ? <FieldError>{urlError}</FieldError> : <FieldDescription>{effectiveAuth === "path_token" ? "Include {token} once in the path." : "A public HTTPS endpoint on port 443."}</FieldDescription>}
          </Field>
          <Field>
            <FieldLabel htmlFor="connector-description">Description (optional)</FieldLabel>
            <Textarea id="connector-description" value={description} disabled={busy} onChange={(event) => setDescription(event.target.value)} />
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={2} title="Authentication" />
          {kind === "mcp" && (
            <ToggleGroup
              aria-label="Authentication method"
              variant="outline"
              spacing={0}
              className="max-w-full"
              disabled={busy}
              value={[method]}
              onValueChange={(values) => {
                const next = values[0];
                if (next === "static" || next === "oauth2") { setMethod(next); setCredentialId(""); setSource("new"); }
              }}
            >
              <ToggleGroupItem value="static">API key or token</ToggleGroupItem>
              <ToggleGroupItem value="oauth2">OAuth 2.1</ToggleGroupItem>
            </ToggleGroup>
          )}
          {template?.defaultAuthType === "none" && (
            <Alert><AlertDescription>This template lists no default auth, but every connector needs a credential.</AlertDescription></Alert>
          )}
          {reusable.length > 0 && (
            <ToggleGroup
              aria-label="Credential source"
              variant="outline"
              size="sm"
              spacing={0}
              disabled={busy}
              value={[source]}
              onValueChange={(values) => { const next = values[0]; if (next === "new" || next === "existing") setSource(next); }}
            >
              <ToggleGroupItem value="new">New credential</ToggleGroupItem>
              <ToggleGroupItem value="existing">Existing credential</ToggleGroupItem>
            </ToggleGroup>
          )}
          {useExisting ? (
            <Field>
              <FieldLabel htmlFor="connector-credential">Credential</FieldLabel>
              <OptionSelect id="connector-credential" value={credentialId} disabled={busy} placeholder="Choose a credential" options={reusable.map((item) => ({ value: item.id, label: `${item.name} (${authTypeLabel(item.authType)})` }))} onChange={setCredentialId} />
            </Field>
          ) : (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="connector-cred-name">Credential name</FieldLabel>
                  <Input id="connector-cred-name" autoComplete="off" value={credName} disabled={busy} placeholder={credentialName || "linear-key"} onChange={(event) => setCredName(event.target.value)} />
                </Field>
                {!oauth && (
                  <Field>
                    <FieldLabel htmlFor="connector-auth">Auth type</FieldLabel>
                    <OptionSelect id="connector-auth" value={authType} disabled={busy} options={staticAuthTypes.map((value) => ({ value, label: authTypeLabel(value) }))} onChange={setAuthType} />
                  </Field>
                )}
              </div>
              {!oauth && authType === "header" && (
                <Field>
                  <FieldLabel htmlFor="connector-header">Header name</FieldLabel>
                  <Input id="connector-header" className="font-mono" required value={headerName} disabled={busy} placeholder="X-API-Key" onChange={(event) => setHeaderName(event.target.value)} />
                </Field>
              )}
              {!oauth && authType === "query" && (
                <Field>
                  <FieldLabel htmlFor="connector-query">Query parameter</FieldLabel>
                  <Input id="connector-query" className="font-mono" required value={queryParam} disabled={busy} placeholder="api_key" onChange={(event) => setQueryParam(event.target.value)} />
                </Field>
              )}
              {!oauth && authType === "basic" && (
                <Field>
                  <FieldLabel htmlFor="connector-user">Username</FieldLabel>
                  <Input id="connector-user" autoComplete="off" required value={username} disabled={busy} onChange={(event) => setUsername(event.target.value)} />
                </Field>
              )}
              {!oauth && (
                <Field>
                  <FieldLabel htmlFor="connector-secret">Secret value</FieldLabel>
                  <Input id="connector-secret" type="password" autoComplete="new-password" required value={secret} disabled={busy} onChange={(event) => setSecret(event.target.value)} />
                  <FieldDescription>Stored encrypted and never shown again.</FieldDescription>
                </Field>
              )}
            </>
          )}
          {startsOAuth && (
            <>
              <FieldDescription>After the connector is created, you will be sent to the provider to authorize access.</FieldDescription>
              {showClient ? (
                <OAuthClientFields value={oauthClient} onChange={setOAuthClient} disabled={busy} />
              ) : (
                <Button type="button" variant="outline" size="sm" className="self-start" disabled={busy} onClick={() => setShowClient(true)}>Use own OAuth client</Button>
              )}
            </>
          )}
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={3} title="Next steps" />
          <FieldDescription>
            {kind === "mcp"
              ? "The connector starts with no tools allowed. Next you will discover tools, choose which to allow, and bind agents."
              : "The connector starts with every request denied. Next you will add allow rules and bind agents."}
          </FieldDescription>
        </FieldSet>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-4">
        <Card>
          <CardHeader>
            <CardTitle>Summary</CardTitle>
            <CardAction className="max-w-32 truncate font-mono text-xs text-muted-foreground">{slug.trim() || "unnamed"}</CardAction>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere font-mono sm:text-right" title={value}>{value}</dd>
                </div>
              ))}
            </dl>
            {!oauth && (
              <>
                <Separator />
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="connector-enabled">Enabled</FieldLabel>
                  <Switch id="connector-enabled" checked={enabled} disabled={busy} onCheckedChange={setEnabled} />
                </Field>
              </>
            )}
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || !slug.trim()}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Creating…" : submitLabel}
            </Button>
            <Button className="w-full" variant="outline" nativeButton={false} render={<Link href="/connectors" />}>Cancel</Button>
          </CardFooter>
        </Card>
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 py-3 backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || !slug.trim()}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Creating…" : submitLabel}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href="/connectors" />}>Cancel</Button>
        </div>
      </div>
    </form>
  );
}
