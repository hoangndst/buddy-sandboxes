"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { SlashWrap } from "@/components/slash-wrap";
import { blankOAuthClient, OAuthAdvanced, type OAuthClientDraft } from "@/components/connector-oauth";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend, errorMessage, needsOAuthClient, oauthErrorMessage, startOAuth } from "@/lib/connector-client";
import {
  authTypeLabel,
  connectorHref,
  connectorKinds,
  credentialAuthTypes,
  defaultCredentialName,
  denyAllRules,
  denyAllTools,
  kindLabel,
  slugPattern,
  staticAuthTypes,
  uniqueName,
  upstreamError,
  type Connector,
  type ConnectorCatalogItem,
  type ConnectorCredential,
} from "@/lib/connector-types";

function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2.5">
      <span data-step="" className="flex size-6 shrink-0 items-center justify-center rounded-full bg-accent text-xs font-semibold tabular-nums text-primary">{step}</span>
      {title}
    </FieldLegend>
  );
}

type Loaded = { template?: ConnectorCatalogItem; credentials: ConnectorCredential[]; slugs: string[] };

const NEW = "__new__";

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
      catalogSlug ? connectorGet<{ connectors: Connector[] | null }>("connectors", controller.signal) : Promise.resolve({ connectors: [] }),
    ]).then(([body, template, existing]) => {
      if (controller.signal.aborted) return;
      setLoaded({ template, credentials: body.credentials ?? [], slugs: (existing.connectors ?? []).map((item) => item.slug) });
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

function ConnectFormBody({ template, credentials, slugs, onDone }: Loaded & { onDone: () => void }) {
  const router = useRouter();
  const defaultAuth = template && (staticAuthTypes as string[]).includes(template.defaultAuthType) ? template.defaultAuthType : "bearer";
  const [slug, setSlug] = useState(() => (template ? uniqueName(template.slug, slugs, 63) : ""));
  const [displayName, setDisplayName] = useState(template?.displayName ?? "");
  const [description, setDescription] = useState(template?.description ?? "");
  const [kind, setKind] = useState(template?.kind ?? "mcp");
  const [upstreamUrl, setUpstreamUrl] = useState(template?.defaultUpstreamUrl ?? "");
  const [enabled, setEnabled] = useState(true);
  const [rateLimit, setRateLimit] = useState("");
  const [credentialId, setCredentialId] = useState(NEW);
  const [credName, setCredName] = useState<string>();
  const [authType, setAuthType] = useState(template?.defaultAuthType === "oauth2" && template.kind === "mcp" ? "oauth2" : defaultAuth);
  const [secret, setSecret] = useState("");
  const [headerName, setHeaderName] = useState(template?.defaultHeaderName ?? "");
  const [queryParam, setQueryParam] = useState(template?.defaultQueryParam ?? "");
  const [username, setUsername] = useState("");
  const [oauthClient, setOAuthClient] = useState<OAuthClientDraft>(blankOAuthClient);
  const [advanced, setAdvanced] = useState(false);
  const [pendingSlug, setPendingSlug] = useState("");
  const [busy, setBusy] = useState(false);
  const [submitted, setSubmitted] = useState(false);

  const reusable = credentials.filter((item) => kind === "mcp" || item.authType !== "oauth2");
  const existing = reusable.find((item) => item.id === credentialId);
  const useExisting = Boolean(existing);
  const effectiveAuth = existing?.authType ?? authType;
  const oauth = effectiveAuth === "oauth2";
  const suggestedCredential = defaultCredentialName(slug, oauth, credentials.map((item) => item.name), template?.slug);
  const credentialName = credName?.trim() || suggestedCredential;
  const slugError = !slugPattern.test(slug.trim()) ? "Use lowercase letters, numbers, and hyphens." : slugs.includes(slug.trim()) ? "This slug is already in use." : "";
  const urlError = upstreamError(upstreamUrl, effectiveAuth);
  const rate = rateLimit.trim() ? Number(rateLimit) : 0;
  const rateError = Number.isInteger(rate) && rate >= 0 ? "" : "Enter a whole number of 0 or more.";
  const startsOAuth = oauth && !(useExisting && existing?.oauthStatus === "connected");
  const locked = busy || Boolean(pendingSlug);
  const submitLabel = pendingSlug ? "Authorize" : startsOAuth ? "Create and authorize" : "Create connector";
  const busyLabel = pendingSlug ? "Authorizing…" : "Creating…";
  const cancelHref = pendingSlug ? connectorHref(pendingSlug) : "/connectors";
  const cancelLabel = pendingSlug ? "Skip" : "Cancel";

  function changeKind(next: string) {
    setKind(next);
    if (next !== "mcp" && oauth) {
      setAuthType(defaultAuth);
      setCredentialId(NEW);
    }
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (busy) return;
    if (pendingSlug) {
      if (!oauthClient.clientId.trim()) return setAdvanced(true);
      setBusy(true);
      try {
        await startOAuth(pendingSlug, oauthClient);
      } catch (cause) {
        toast.add({ title: "Could not start OAuth", description: oauthErrorMessage(cause), type: "error" });
        setBusy(false);
      }
      return;
    }
    if (slugError || urlError || rateError) return;
    setBusy(true);
    let createdCredential: string | undefined;
    try {
      let nextCredentialId = existing?.id ?? "";
      if (!useExisting) {
        const type = authType;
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
          if (needsOAuthClient(cause)) {
            setPendingSlug(connectorSlug);
            setAdvanced(true);
            setBusy(false);
            return;
          }
          toast.add({ title: "Connector created, OAuth failed", description: oauthErrorMessage(cause), type: "error" });
          router.push(href);
          onDone();
          return;
        }
      }
      toast.add({ title: "Connector created", type: "success" });
      router.push(`${href}?setup=1`);
      onDone();
    } catch (cause) {
      if (createdCredential) await connectorSend(`connector-credentials/${encodeURIComponent(createdCredential)}`, "DELETE").catch(() => undefined);
      toast.add({ title: "Could not create connector", description: oauth ? oauthErrorMessage(cause) : errorMessage(cause), type: "error" });
      setBusy(false);
    }
  }

  const summaryRows: [string, string][] = [
    ["Kind", kindLabel(kind)],
    ["Upstream", upstreamUrl.trim() || "-"],
    ["Auth", authTypeLabel(effectiveAuth)],
    ["Credential", (existing?.name ?? credentialName) || "-"],
    ["Rate limit", rate ? `${rate} req/s` : "Default"],
    ["Policy", "Deny all"],
  ];

  return (
    <form onSubmit={(event) => void submit(event)} className="grid min-w-0 gap-8 pb-[calc(5rem+env(safe-area-inset-bottom))] xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <FieldGroup className="min-w-0">
        <FieldSet className="min-w-0">
          <SectionLegend step={1} title="Connector" />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="connector-name">Display name</FieldLabel>
              <Input id="connector-name" autoComplete="off" value={displayName} disabled={locked} placeholder="Linear" onChange={(event) => setDisplayName(event.target.value)} />
            </Field>
            <Field data-invalid={submitted && slugError ? true : undefined}>
              <FieldLabel htmlFor="connector-slug">Slug</FieldLabel>
              <Input id="connector-slug" autoComplete="off" className="font-mono" required value={slug} disabled={locked} placeholder="linear" aria-invalid={submitted && slugError ? true : undefined} onChange={(event) => setSlug(event.target.value)} />
              {submitted && slugError && <FieldError>{slugError}</FieldError>}
            </Field>
            <Field data-disabled={template ? true : undefined}>
              <FieldLabel htmlFor="connector-kind">Kind</FieldLabel>
              <OptionSelect id="connector-kind" value={kind} disabled={locked || Boolean(template)} options={connectorKinds.map((value) => ({ value, label: kindLabel(value) }))} onChange={changeKind} />
            </Field>
            <Field data-invalid={submitted && rateError ? true : undefined}>
              <FieldLabel htmlFor="connector-rate">Rate limit (req/s)</FieldLabel>
              <Input id="connector-rate" type="number" min="0" step="1" inputMode="numeric" value={rateLimit} disabled={locked} placeholder="Default" aria-invalid={submitted && rateError ? true : undefined} onChange={(event) => setRateLimit(event.target.value)} />
              {submitted && rateError && <FieldError>{rateError}</FieldError>}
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
              disabled={locked}
              placeholder={kind === "mcp" ? "https://mcp.linear.app/mcp" : kind === "git" ? "https://github.com" : "https://api.cloudflare.com/client/v4"}
              aria-invalid={submitted && urlError ? true : undefined}
              onChange={(event) => setUpstreamUrl(event.target.value)}
            />
            {submitted && urlError ? <FieldError>{urlError}</FieldError> : effectiveAuth === "path_token" && <FieldDescription>Include {"{token}"} once in the path.</FieldDescription>}
          </Field>
          <Field>
            <FieldLabel htmlFor="connector-description">Description</FieldLabel>
            <Textarea id="connector-description" value={description} disabled={locked} onChange={(event) => setDescription(event.target.value)} />
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={2} title="Authentication" />
          <div className="grid gap-4 sm:grid-cols-2">
            {reusable.length > 0 && (
              <Field className={useExisting ? "min-w-0 sm:col-span-2" : "min-w-0"}>
                <FieldLabel htmlFor="connector-credential">Credential</FieldLabel>
                <OptionSelect
                  id="connector-credential"
                  value={existing?.id ?? NEW}
                  disabled={locked}
                  options={[{ value: NEW, label: "New credential" }, ...reusable.map((item) => ({ value: item.id, label: `${item.name} (${authTypeLabel(item.authType)})` }))]}
                  onChange={setCredentialId}
                />
              </Field>
            )}
            {!useExisting && (
              <Field>
                <FieldLabel htmlFor="connector-auth">Auth type</FieldLabel>
                <OptionSelect id="connector-auth" value={authType} disabled={locked} options={(kind === "mcp" ? credentialAuthTypes : staticAuthTypes).map((value) => ({ value, label: authTypeLabel(value) }))} onChange={setAuthType} />
              </Field>
            )}
          </div>
          {!useExisting && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field className={oauth ? "sm:col-span-2" : undefined}>
                <FieldLabel htmlFor="connector-cred-name">Credential name</FieldLabel>
                <Input id="connector-cred-name" autoComplete="off" value={credName ?? suggestedCredential} disabled={locked} placeholder={suggestedCredential || "linear-key"} onChange={(event) => setCredName(event.target.value)} />
              </Field>
              {authType === "header" && (
                <Field>
                  <FieldLabel htmlFor="connector-header">Header name</FieldLabel>
                  <Input id="connector-header" className="font-mono" required value={headerName} disabled={locked} placeholder="X-API-Key" onChange={(event) => setHeaderName(event.target.value)} />
                </Field>
              )}
              {authType === "query" && (
                <Field>
                  <FieldLabel htmlFor="connector-query">Query parameter</FieldLabel>
                  <Input id="connector-query" className="font-mono" required value={queryParam} disabled={locked} placeholder="api_key" onChange={(event) => setQueryParam(event.target.value)} />
                </Field>
              )}
              {authType === "basic" && (
                <Field>
                  <FieldLabel htmlFor="connector-user">Username</FieldLabel>
                  <Input id="connector-user" autoComplete="off" required value={username} disabled={locked} onChange={(event) => setUsername(event.target.value)} />
                </Field>
              )}
              {!oauth && (
                <Field className={["header", "query", "basic"].includes(authType) ? "sm:col-span-2" : undefined}>
                  <FieldLabel htmlFor="connector-secret">Secret</FieldLabel>
                  <Input id="connector-secret" type="password" autoComplete="new-password" required value={secret} disabled={locked} onChange={(event) => setSecret(event.target.value)} />
                </Field>
              )}
            </div>
          )}
          {startsOAuth && <OAuthAdvanced value={oauthClient} onChange={setOAuthClient} open={advanced} onOpenChange={setAdvanced} disabled={busy} requireClient={Boolean(pendingSlug)} template={template} />}
        </FieldSet>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-18">
        <Card className="max-xl:has-data-[slot=card-footer]:pb-4">
          <CardHeader>
            <CardTitle className="flex min-w-0 items-center gap-2">
              {template ? <><ConnectorIcon iconKey={template.iconKey} iconUrl={template.iconUrl} size="sm" /><span className="truncate">{template.displayName}</span></> : "Summary"}
            </CardTitle>
            <CardAction className="max-w-32 self-center truncate font-mono text-xs text-muted-foreground" title={slug.trim() || undefined}>{slug.trim() || "unnamed"}</CardAction>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 break-words font-mono sm:text-right" title={value}><SlashWrap value={value} /></dd>
                </div>
              ))}
            </dl>
            {!oauth && (
              <>
                <Separator />
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="connector-enabled">Enabled</FieldLabel>
                  <Switch id="connector-enabled" checked={enabled} disabled={locked} onCheckedChange={setEnabled} />
                </Field>
              </>
            )}
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || !slug.trim()}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? busyLabel : submitLabel}
            </Button>
            <Button className="w-full" variant="outline" nativeButton={false} render={<Link href={cancelHref} />}>{cancelLabel}</Button>
          </CardFooter>
        </Card>
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || !slug.trim()}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? busyLabel : submitLabel}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href={cancelHref} />}>{cancelLabel}</Button>
        </div>
      </div>
    </form>
  );
}
