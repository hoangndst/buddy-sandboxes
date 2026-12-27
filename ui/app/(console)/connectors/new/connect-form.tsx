"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend } from "@/lib/connector-client";
import { authTypeLabel, credentialAuthTypes, slugPattern, type Connector, type ConnectorCatalogItem, type ConnectorCredential } from "@/lib/connector-types";
import { inWorkspace, type Agent } from "@/app/(console)/agents/agent-types";

export function ConnectForm({ catalogSlug, namespace }: { catalogSlug?: string; namespace: string }) {
  const router = useRouter();
  const [template, setTemplate] = useState<ConnectorCatalogItem>();
  const [credentials, setCredentials] = useState<ConnectorCredential[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [loadError, setLoadError] = useState("");
  const [slug, setSlug] = useState(catalogSlug ?? "");
  const [displayName, setDisplayName] = useState("");
  const [description, setDescription] = useState("");
  const [kind, setKind] = useState("http");
  const [upstreamUrl, setUpstreamUrl] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [createCredential, setCreateCredential] = useState(false);
  const [credName, setCredName] = useState("");
  const [credAuth, setCredAuth] = useState("bearer");
  const [credValue, setCredValue] = useState("");
  const [headerName, setHeaderName] = useState("");
  const [queryParam, setQueryParam] = useState("");
  const [username, setUsername] = useState("");
  const [selectedAgents, setSelectedAgents] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    void Promise.all([
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", controller.signal),
      connectorGet<{ agents: Agent[] | null }>("agents", controller.signal),
      catalogSlug ? connectorGet<ConnectorCatalogItem>(`connector-catalog/${encodeURIComponent(catalogSlug)}`, controller.signal) : Promise.resolve(undefined),
    ]).then(([credBody, agentBody, catalogItem]) => {
      if (controller.signal.aborted) return;
      setCredentials(credBody.credentials ?? []);
      setAgents((agentBody.agents ?? []).filter((agent) => !namespace || inWorkspace(agent, namespace)));
      if (catalogItem) {
        setTemplate(catalogItem);
        setSlug(catalogItem.slug);
        setDisplayName(catalogItem.displayName);
        setDescription(catalogItem.description ?? "");
        setKind(catalogItem.kind);
        setUpstreamUrl(catalogItem.defaultUpstreamUrl ?? "");
        if (catalogItem.defaultAuthType && catalogItem.defaultAuthType !== "none") {
          setCredAuth(catalogItem.defaultAuthType);
        }
        setHeaderName(catalogItem.defaultHeaderName ?? "");
        setQueryParam(catalogItem.defaultQueryParam ?? "");
        setCredName(`${catalogItem.slug}-credential`);
        setCreateCredential((credBody.credentials ?? []).length === 0);
      }
    }).catch((cause) => {
      if (!controller.signal.aborted) setLoadError(cause instanceof Error ? cause.message : String(cause));
    });
    return () => controller.abort();
  }, [catalogSlug, namespace]);

  const credentialItems = useMemo(
    () => Object.fromEntries(credentials.map((item) => [item.id, `${item.name} (${authTypeLabel(item.authType)})`])),
    [credentials],
  );

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!slugPattern.test(slug.trim())) {
      setError("Use a lowercase slug with letters, numbers, and hyphens.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      let nextCredentialId = credentialId;
      const shouldCreateCredential = createCredential || credentials.length === 0;
      if (shouldCreateCredential) {
        const created = await connectorSend<ConnectorCredential>("connector-credentials", "POST", {
          name: credName.trim(),
          authType: credAuth,
          value: credValue,
          ...(credAuth === "header" ? { headerName: headerName.trim() } : {}),
          ...(credAuth === "query" ? { queryParam: queryParam.trim() } : {}),
          ...(credAuth === "basic" ? { username: username.trim() } : {}),
        });
        if (!created?.id) throw new Error("Credential was created without an id.");
        nextCredentialId = created.id;
      }
      if (!nextCredentialId) throw new Error("Choose or create a connector credential.");
      const created = await connectorSend<Connector>("connectors", "POST", {
        slug: slug.trim(),
        displayName: displayName.trim(),
        description: description.trim(),
        kind,
        upstreamUrl: upstreamUrl.trim(),
        credentialId: nextCredentialId,
        ...(template ? { catalogSlug: template.slug } : {}),
      });
      const connectorSlug = created?.slug || slug.trim();
      for (const agentId of selectedAgents) {
        await connectorSend("connector-bindings", "POST", {
          connectorSlug,
          targetType: "agent",
          targetId: agentId,
        });
      }
      toast.add({ title: "Connector created", type: "success" });
      router.push(`/connectors/${encodeURIComponent(connectorSlug)}`);
      router.refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
      setBusy(false);
    }
  }

  if (loadError) {
    return <Alert variant="destructive"><AlertDescription>{loadError}</AlertDescription></Alert>;
  }

  return (
    <form onSubmit={(event) => void submit(event)} className="grid min-w-0 gap-8">
      <FieldGroup>
        <FieldSet>
          <FieldLegend>Connector</FieldLegend>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="connect-slug">Slug</FieldLabel>
              <Input id="connect-slug" className="font-mono" value={slug} onChange={(event) => setSlug(event.target.value)} disabled={Boolean(template) || busy} required />
            </Field>
            <Field>
              <FieldLabel htmlFor="connect-name">Display name</FieldLabel>
              <Input id="connect-name" value={displayName} onChange={(event) => setDisplayName(event.target.value)} disabled={busy} />
            </Field>
          </div>
          <Field>
            <FieldLabel htmlFor="connect-description">Description</FieldLabel>
            <Textarea id="connect-description" value={description} onChange={(event) => setDescription(event.target.value)} disabled={busy} />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="connect-kind">Kind</FieldLabel>
              <Select items={{ http: "HTTP", mcp: "MCP" }} value={kind} onValueChange={(next) => { if (next) setKind(next); }} disabled={Boolean(template) || busy}>
                <SelectTrigger id="connect-kind" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="http">HTTP</SelectItem>
                    <SelectItem value="mcp">MCP</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="connect-url">Upstream URL</FieldLabel>
              <Input id="connect-url" value={upstreamUrl} onChange={(event) => setUpstreamUrl(event.target.value)} disabled={busy} required placeholder="https://api.example.com" />
            </Field>
          </div>
        </FieldSet>

        <FieldSet>
          <FieldLegend>Credential</FieldLegend>
          <FieldDescription>The API requires a credential on every connector, including catalog templates with auth type none.</FieldDescription>
          {credentials.length > 0 && (
            <Field orientation="horizontal">
              <FieldLabel htmlFor="connect-new-cred">Create a new credential</FieldLabel>
              <Checkbox id="connect-new-cred" checked={createCredential} onCheckedChange={(checked) => setCreateCredential(checked === true)} disabled={busy} />
            </Field>
          )}
          {!createCredential && credentials.length > 0 ? (
            <Field>
              <FieldLabel htmlFor="connect-credential">Existing credential</FieldLabel>
              <Select items={credentialItems} value={credentialId} onValueChange={(next) => { if (next) setCredentialId(next); }}>
                <SelectTrigger id="connect-credential" className="w-full"><SelectValue placeholder="Choose a credential" /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {credentials.map((item) => <SelectItem key={item.id} value={item.id}>{item.name}</SelectItem>)}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          ) : (
            <>
              <Field>
                <FieldLabel htmlFor="cred-name">Credential name</FieldLabel>
                <Input id="cred-name" value={credName} onChange={(event) => setCredName(event.target.value)} required />
              </Field>
              <Field>
                <FieldLabel htmlFor="cred-auth">Auth type</FieldLabel>
                <Select items={Object.fromEntries(credentialAuthTypes.map((value) => [value, authTypeLabel(value)]))} value={credAuth} onValueChange={(next) => { if (next) setCredAuth(next); }}>
                  <SelectTrigger id="cred-auth" className="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {credentialAuthTypes.map((value) => <SelectItem key={value} value={value}>{authTypeLabel(value)}</SelectItem>)}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              {credAuth === "header" && (
                <Field>
                  <FieldLabel htmlFor="cred-header">Header name</FieldLabel>
                  <Input id="cred-header" value={headerName} onChange={(event) => setHeaderName(event.target.value)} required />
                </Field>
              )}
              {credAuth === "query" && (
                <Field>
                  <FieldLabel htmlFor="cred-query">Query parameter</FieldLabel>
                  <Input id="cred-query" value={queryParam} onChange={(event) => setQueryParam(event.target.value)} required />
                </Field>
              )}
              {credAuth === "basic" && (
                <Field>
                  <FieldLabel htmlFor="cred-user">Username</FieldLabel>
                  <Input id="cred-user" value={username} onChange={(event) => setUsername(event.target.value)} required />
                </Field>
              )}
              <Field>
                <FieldLabel htmlFor="cred-value">Secret value</FieldLabel>
                <Input id="cred-value" type="password" autoComplete="new-password" value={credValue} onChange={(event) => setCredValue(event.target.value)} required />
                <FieldDescription>Stored encrypted. The value is never shown again.</FieldDescription>
              </Field>
            </>
          )}
        </FieldSet>

        <FieldSet>
          <FieldLegend>Bind agents</FieldLegend>
          <FieldDescription>Connectors deny by default. Bind only the agents that should use this connector.</FieldDescription>
          {agents.length === 0 ? (
            <p className="text-sm text-muted-foreground">No agents in this namespace yet.</p>
          ) : (
            <div className="flex flex-col gap-2">
              <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setSelectedAgents(agents.map((agent) => agent.id))}>
                Select all agents
              </Button>
              {agents.map((agent) => (
                <Field key={agent.id} orientation="horizontal">
                  <Checkbox
                    id={`agent-${agent.id}`}
                    checked={selectedAgents.includes(agent.id)}
                    onCheckedChange={(checked) => {
                      setSelectedAgents((current) => checked === true ? [...current, agent.id] : current.filter((id) => id !== agent.id));
                    }}
                  />
                  <FieldContent>
                    <FieldLabel htmlFor={`agent-${agent.id}`}>{agent.name}</FieldLabel>
                  </FieldContent>
                </Field>
              ))}
            </div>
          )}
        </FieldSet>
        {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
      </FieldGroup>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy}>
          {busy && <Spinner data-icon="inline-start" />}
          {template ? "Connect app" : "Create connector"}
        </Button>
        <Button variant="outline" nativeButton={false} render={<Link href="/connectors" />}>Cancel</Button>
      </div>
    </form>
  );
}
