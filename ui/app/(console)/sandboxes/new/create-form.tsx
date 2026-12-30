"use client";

import { CredentialSelect } from "@/components/credential-select";
import type { ProviderCredential } from "@/lib/credential-label";
import { ControlSkeleton } from "@/components/loading-content";
import { useEffect, useState } from "react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { readGatewayError } from "@/lib/gateway-error";
import { useRouter } from "next/navigation";
import Link from "next/link";
import Image from "next/image";
import { CaretDown, Cube, Plus, Trash } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { toast } from "@/components/ui/toast";

const images = {
  codex: "ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0",
  claude: "ghcr.io/hoangndst/buddy-sandboxes-claude-code:2.1.335",
  opencode: "ghcr.io/hoangndst/buddy-sandboxes-opencode:1.19.6",
  hermes: "ghcr.io/hoangndst/buddy-sandboxes-hermes:0.19.0",
};

type KeyValue = { key: string; value: string };
type MCPServerInput = {
  name: string;
  image: string;
  port: string;
  command: string;
  args: string;
  env: KeyValue[];
  requests: KeyValue[];
  limits: KeyValue[];
  mountWorkspace: boolean;
  mountWorkspaceReadOnly: boolean;
};

function keyValueMap(rows: KeyValue[], field: string): Record<string, string> {
  const values = rows.map(({ key, value }) => ({ key: key.trim(), value: value.trim() }));
  if (values.some(({ key, value }) => (key === "") !== (value === ""))) {
    throw new Error(`Enter both a name and value for each ${field} entry.`);
  }
  return Object.fromEntries(values.filter(({ key, value }) => key && value).map(({ key, value }) => [key, value]));
}

function lines(value: string): string[] {
  return value.split("\n").map((line) => line.trim()).filter(Boolean);
}

function envEntries(rows: KeyValue[], field: string): { name: string; value: string }[] {
  const values = rows.map(({ key, value }) => ({ name: key.trim(), value: value.trim() }));
  if (values.some(({ name, value }) => name === "" && value !== "")) {
    throw new Error(`Enter a name for each ${field} entry.`);
  }
  return values.filter(({ name }) => name);
}

function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2.5">
      <span data-step="" className="flex size-6 shrink-0 items-center justify-center rounded-full bg-accent text-xs font-semibold tabular-nums text-primary">{step}</span>
      {title}
    </FieldLegend>
  );
}

export function CreateSandboxForm({ namespace = "" }: { namespace?: string }) {
  const [name, setName] = useState("");
  const [imageChoice, setImageChoice] = useState("codex");
  const [customImage, setCustomImage] = useState("");
  const [provider, setProvider] = useState("openai");
  const [providerCredentials, setProviderCredentials] = useState<ProviderCredential[]>();
  const [credentialId, setCredentialId] = useState("");
  const [gitUrl, setGitUrl] = useState("");
  const [revision, setRevision] = useState("");
  const [mountPath, setMountPath] = useState("/workspace");
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [creationID, setCreationID] = useState("");
  const [model, setModel] = useState("");
  const [runtimeClassName, setRuntimeClassName] = useState("");
  const [shareProcessNamespace, setShareProcessNamespace] = useState("");
  const [maxDurationSeconds, setMaxDurationSeconds] = useState("");
  const [env, setEnv] = useState<KeyValue[]>([]);
  const [labels, setLabels] = useState<KeyValue[]>([]);
  const [requests, setRequests] = useState<KeyValue[]>([]);
  const [limits, setLimits] = useState<KeyValue[]>([]);
  const [network, setNetwork] = useState({
    allowAPIBroker: false,
    allowInternetWeb: true,
    allowDNS: true,
    blockClusterInternal: true,
    blockMetadataService: true,
  });
  const [networkChanged, setNetworkChanged] = useState(false);
  const [allowedDomains, setAllowedDomains] = useState<string[]>([]);
  const [mcpServers, setMcpServers] = useState<MCPServerInput[]>([]);
  const [busy, setBusy] = useState(false);
  const router = useRouter();
  const image = imageChoice === "custom" ? customImage : images[imageChoice as keyof typeof images];
  const availableCredentials = (providerCredentials ?? []).filter((item) => item.service === provider && item.scope !== "sandbox" && Boolean(item.id));

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/credentials", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: ProviderCredential[] }>;
    }).then((data) => { if (current) setProviderCredentials(data.items ?? []); }).catch((cause: unknown) => { if (!current) return; setProviderCredentials([]); toast.add({ title: "Could not load provider credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, []);
  function updateNetwork(key: keyof typeof network, value: string) {
    setNetwork((current) => ({ ...current, [key]: value === "true" }));
    setNetworkChanged(true);
  }

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (provider !== "none" && !credentialId) {
      toast.add({ title: "Choose a provider credential", description: "Select a credential or change the model provider to None.", type: "error" });
      return;
    }
    setBusy(true);
    try {
      const envValues = envEntries(env, "environment variable");
      const labelValues = keyValueMap(labels, "label");
      const resourceRequests = keyValueMap(requests, "resource request");
      const resourceLimits = keyValueMap(limits, "resource limit");
      const serverInputs = mcpServers.filter((server) => server.name.trim() || server.image.trim() || server.port.trim());
      const mcpValues = serverInputs.map((server) => {
        const port = Number(server.port);
        if (!server.name.trim() || !server.image.trim() || !Number.isInteger(port) || port < 1 || port > 65535) {
          throw new Error("Complete each MCP server name, image, and port, or remove the unfinished server.");
        }
        const serverEnv = envEntries(server.env, "MCP environment variable");
        const serverRequests = keyValueMap(server.requests, "MCP resource request");
        const serverLimits = keyValueMap(server.limits, "MCP resource limit");
        return {
          name: server.name.trim(), image: server.image.trim(), port,
          ...(lines(server.command).length ? { command: lines(server.command) } : {}),
          ...(lines(server.args).length ? { args: lines(server.args) } : {}),
          ...(serverEnv.length ? { env: serverEnv } : {}),
          ...(Object.keys(serverRequests).length || Object.keys(serverLimits).length ? { resources: { ...(Object.keys(serverRequests).length ? { requests: serverRequests } : {}), ...(Object.keys(serverLimits).length ? { limits: serverLimits } : {}) } } : {}),
          ...(server.mountWorkspace ? { mountWorkspace: true } : {}),
          ...(server.mountWorkspaceReadOnly ? { mountWorkspaceReadOnly: true } : {}),
        };
      });
      if (maxDurationSeconds && (!Number.isSafeInteger(Number(maxDurationSeconds)) || Number(maxDurationSeconds) < 1)) {
        throw new Error("Maximum duration must be a positive whole number of seconds.");
      }
      const resourceValues = Object.keys(resourceRequests).length || Object.keys(resourceLimits).length
        ? { resources: { ...(Object.keys(resourceRequests).length ? { requests: resourceRequests } : {}), ...(Object.keys(resourceLimits).length ? { limits: resourceLimits } : {}) } }
        : {};
      const options = {
        ...(creationID.trim() ? { creationID: creationID.trim() } : {}),
        ...(provider.trim() && provider !== "none" ? { provider: provider.trim() } : {}),
        ...(model.trim() ? { model: model.trim() } : {}),
        ...(runtimeClassName.trim() ? { runtimeClassName: runtimeClassName.trim() } : {}),
        ...(shareProcessNamespace ? { shareProcessNamespace: shareProcessNamespace === "true" } : {}),
        ...(maxDurationSeconds ? { maxDurationSeconds: Number(maxDurationSeconds) } : {}),
        ...(resourceValues.resources ? resourceValues : {}),
        ...(envValues.length ? { env: envValues } : {}),
        ...(Object.keys(labelValues).length ? { labels: labelValues } : {}),
        ...(networkChanged || allowedDomains.some((domain) => domain.trim()) ? { network: { ...network, ...(allowedDomains.some((domain) => domain.trim()) ? { allowedDomains: allowedDomains.map((domain) => domain.trim()).filter(Boolean) } : {}) } } : {}),
        ...(mcpValues.length ? { mcpServers: mcpValues } : {}),
      };
      const body = {
        ...options,
        name,
        image,
        ...(provider !== "none" ? { credentialId } : {}),
        command: ["/bin/sh", "-c"],
        args: ["trap : TERM INT; sleep infinity & wait"],
        workingDir: mountPath.trim() || "/workspace",
        workspace: {
          ephemeral: true,
          mountPath: mountPath.trim() || "/workspace",
          ...(gitUrl ? { git: { url: gitUrl, ...(revision ? { revision } : {}) } } : {}),
        },
      };
      const response = await fetch("/api/gateway/sandboxes", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
      if (!response.ok) { const result = await response.json().catch(() => ({})); throw new Error(result.error || result.detail || `Could not create sandbox (${response.status})`); }
      const result = await response.json();
      toast.add({ title: "Sandbox created", type: "success" });
      router.push(`/sandboxes/${encodeURIComponent(result.name || name)}`); router.refresh();
    } catch (cause) { toast.add({ title: "Could not create sandbox", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  const shortImage = image ? shortSandboxImage(image) : "Not set";
  const selectedCredential = availableCredentials.find((item) => item.id === credentialId);
  const networkSummary = [network.allowInternetWeb && "Web", network.allowDNS && "DNS"].filter(Boolean).join(", ") || "Isolated";
  const summaryRows: [string, string][] = [
    ["Image", shortImage ?? "Not set"],
    ["Storage", `Ephemeral, ${mountPath.trim() || "/workspace"}`],
    ["Credential", provider === "none" ? "None" : selectedCredential?.name ?? "Not selected"],
    ["Network", networkSummary],
  ];

  return (
    <form onSubmit={submit} className="grid min-w-0 gap-8 pb-[calc(5rem+env(safe-area-inset-bottom))] xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <FieldGroup className="min-w-0">
        <FieldSet>
          <SectionLegend step={1} title="Image" />
          <Field>
            <FieldLabel htmlFor="name">Sandbox name</FieldLabel>
            <Input id="name" autoComplete="off" required pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?" maxLength={63} value={name} onChange={(event) => setName(event.target.value)} placeholder="payments-dev"/>
            <FieldDescription>Lowercase letters, numbers, and hyphens.</FieldDescription>
          </Field>
            <ToggleGroup aria-label="Agent image" value={[imageChoice]} onValueChange={(values) => { const choice = values[0]; if (!choice) return; setImageChoice(choice); setCredentialId(""); if (choice === "codex" || choice === "opencode" || choice === "hermes") setProvider("openai"); if (choice === "claude") setProvider("anthropic"); if (choice === "custom") setProvider("none"); }} orientation="horizontal" variant="outline" spacing={2} className="grid w-full grid-cols-2 gap-2 sm:grid-cols-3">
              <ToggleGroupItem value="codex" className="h-14 justify-start gap-3 px-3"><Image className="dark:invert" src="/codex.svg" alt="" width={22} height={22} unoptimized/><span className="flex flex-col items-start"><span>Codex</span><span className="text-muted-foreground">OpenAI</span></span></ToggleGroupItem>
              <ToggleGroupItem value="claude" className="h-14 justify-start gap-3 px-3"><Image src="/claude.svg" alt="" width={22} height={22} unoptimized/><span className="flex flex-col items-start"><span>Claude Code</span><span className="text-muted-foreground">Anthropic</span></span></ToggleGroupItem>
              <ToggleGroupItem value="opencode" className="h-14 justify-start gap-3 px-3"><Image className="dark:invert" src="/opencode.svg" alt="" width={18} height={22} unoptimized/><span className="flex flex-col items-start"><span>OpenCode</span><span className="text-muted-foreground">OpenAI</span></span></ToggleGroupItem>
              <ToggleGroupItem value="hermes" className="h-14 justify-start gap-3 px-3"><Image className="dark:invert" src="/hermes.svg" alt="" width={22} height={22} unoptimized/><span className="flex flex-col items-start"><span>Hermes</span><span className="text-muted-foreground">OpenAI</span></span></ToggleGroupItem>
              <ToggleGroupItem value="custom" className="h-14 justify-start gap-3 px-3"><Cube data-icon="inline-start" aria-hidden="true"/><span className="flex flex-col items-start"><span>Custom</span><span className="text-muted-foreground">Your image</span></span></ToggleGroupItem>
            </ToggleGroup>
            <FieldDescription>{imageChoice === "codex" ? "Buddy Codex image v0.173.0" : imageChoice === "claude" ? "Buddy Claude Code image v2.1.335" : imageChoice === "opencode" ? "Buddy OpenCode image v1.19.6" : imageChoice === "hermes" ? "Buddy Hermes image v0.19.0" : "Provide an image reference from your registry."}</FieldDescription>
            {imageChoice === "custom" && <Field><FieldLabel htmlFor="image">Container image reference</FieldLabel><Input id="image" autoComplete="off" required value={customImage} onChange={(event) => setCustomImage(event.target.value)} placeholder="registry.example.com/team/image:tag"/></Field>}
        </FieldSet>

        <Separator />

        <FieldSet>
          <SectionLegend step={2} title="Workspace" />
          <FieldDescription>Storage is ephemeral.</FieldDescription>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="mount-path">Mount path</FieldLabel>
              <Input id="mount-path" autoComplete="off" className="font-mono" value={mountPath} onChange={(event) => setMountPath(event.target.value)} placeholder="/workspace"/>
              <FieldDescription>Also the working directory.</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="git">Repository URL</FieldLabel>
              <Input id="git" type="url" autoComplete="url" value={gitUrl} onChange={(event) => setGitUrl(event.target.value)} placeholder="https://github.com/team/project.git"/>
              <FieldDescription>Cloned into the mount path.</FieldDescription>
            </Field>
            {gitUrl && <Field><FieldLabel htmlFor="revision">Branch or revision</FieldLabel><Input id="revision" autoComplete="off" value={revision} onChange={(event) => setRevision(event.target.value)} placeholder="main"/></Field>}
          </div>
        </FieldSet>

        <Separator />

        <FieldSet>
          <SectionLegend step={3} title="Credential" />
            <Field><FieldLabel htmlFor="provider">Model provider</FieldLabel><Select value={provider} onValueChange={(value) => { if (value) { setProvider(value); setCredentialId(""); } }}><SelectTrigger id="provider" className="w-full sm:max-w-sm"><SelectValue>{provider === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : provider === "openai" ? <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</> : "None (no provider)"}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="openai"><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</SelectItem><SelectItem value="anthropic"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</SelectItem><SelectItem value="none">None (no provider)</SelectItem></SelectGroup></SelectContent></Select></Field>
            {provider !== "none" && <Field><FieldLabel htmlFor="credential-id">Provider credential</FieldLabel>{providerCredentials === undefined ? <ControlSkeleton id="credential-id" label="Loading credentials" /> : (
          <CredentialSelect
            id="credential-id"
            value={credentialId}
            onChange={setCredentialId}
            credentials={availableCredentials}
            className="w-full sm:max-w-sm"
          />
        )}</Field>}
        </FieldSet>

        <Separator />

        <FieldSet>
          <SectionLegend step={4} title="Network" />
          <FieldDescription>More rules under Advanced options.</FieldDescription>
          <Field orientation="horizontal">
            <FieldContent>
              <FieldLabel htmlFor="network-web">Web access</FieldLabel>
              <FieldDescription>Outbound HTTP and HTTPS.</FieldDescription>
            </FieldContent>
            <Switch id="network-web" checked={network.allowInternetWeb} onCheckedChange={(checked) => updateNetwork("allowInternetWeb", String(checked))}/>
          </Field>
          <Field orientation="horizontal">
            <FieldContent>
              <FieldLabel htmlFor="network-dns">DNS</FieldLabel>
            </FieldContent>
            <Switch id="network-dns" checked={network.allowDNS} onCheckedChange={(checked) => updateNetwork("allowDNS", String(checked))}/>
          </Field>
        </FieldSet>

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" aria-expanded={advancedOpen}/>}>Advanced options <CaretDown data-icon="inline-end" aria-hidden="true"/></CollapsibleTrigger>
          <CollapsibleContent className="mt-5 flex flex-col gap-5">
          <Separator />
          <FieldGroup>
          <FieldSet>
            <FieldLegend>Runtime</FieldLegend>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field><FieldLabel htmlFor="creation-id">Creation ID</FieldLabel><Input id="creation-id" value={creationID} onChange={(event) => setCreationID(event.target.value)} placeholder="Optional idempotency key"/></Field>
              <Field><FieldLabel htmlFor="max-duration">Maximum duration (seconds)</FieldLabel><Input id="max-duration" type="number" min="1" step="1" value={maxDurationSeconds} onChange={(event) => setMaxDurationSeconds(event.target.value)} placeholder="3600"/></Field>
              <Field><FieldLabel htmlFor="model">Model</FieldLabel><Input id="model" value={model} onChange={(event) => setModel(event.target.value)} placeholder="Model name"/></Field>
              <Field><FieldLabel htmlFor="runtime-class">Runtime class</FieldLabel><Input id="runtime-class" value={runtimeClassName} onChange={(event) => setRuntimeClassName(event.target.value)} placeholder="Default runtime"/></Field>
              <Field><FieldLabel htmlFor="share-process-namespace">Process namespace</FieldLabel><Select items={{ default: "Image default", false: "Isolated", true: "Shared" }} value={shareProcessNamespace || "default"} onValueChange={(value) => setShareProcessNamespace(value === "default" ? "" : value ?? "")}><SelectTrigger id="share-process-namespace" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="default">Image default</SelectItem><SelectItem value="false">Isolated</SelectItem><SelectItem value="true">Shared</SelectItem></SelectGroup></SelectContent></Select></Field>
            </div>
          </FieldSet>
          <FieldSet>
            <FieldLegend>Environment variables</FieldLegend>
            {env.map((row, index) => <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" key={`env-${index}`}><Field><FieldLabel htmlFor={`env-name-${index}`}>Name</FieldLabel><Input id={`env-name-${index}`} value={row.key} onChange={(event) => setEnv((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, key: event.target.value } : item))}/></Field><Field><FieldLabel htmlFor={`env-value-${index}`}>Value</FieldLabel><Input id={`env-value-${index}`} value={row.value} onChange={(event) => setEnv((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, value: event.target.value } : item))}/></Field><Button type="button" size="icon" variant="ghost" aria-label="Remove environment variable" onClick={() => setEnv((current) => current.filter((_, itemIndex) => itemIndex !== index))}><Trash aria-hidden="true"/></Button></div>)}
            <div><Button type="button" variant="outline" size="sm" onClick={() => setEnv((current) => [...current, { key: "", value: "" }])}><Plus data-icon="inline-start" aria-hidden="true"/>Add variable</Button></div>
          </FieldSet>

          <FieldSet>
            <FieldLegend>Labels</FieldLegend>
            {labels.map((row, index) => <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" key={`label-${index}`}><Field><FieldLabel htmlFor={`label-key-${index}`}>Key</FieldLabel><Input id={`label-key-${index}`} value={row.key} onChange={(event) => setLabels((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, key: event.target.value } : item))}/></Field><Field><FieldLabel htmlFor={`label-value-${index}`}>Value</FieldLabel><Input id={`label-value-${index}`} value={row.value} onChange={(event) => setLabels((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, value: event.target.value } : item))}/></Field><Button type="button" size="icon" variant="ghost" aria-label="Remove label" onClick={() => setLabels((current) => current.filter((_, itemIndex) => itemIndex !== index))}><Trash aria-hidden="true"/></Button></div>)}
            <div><Button type="button" variant="outline" size="sm" onClick={() => setLabels((current) => [...current, { key: "", value: "" }])}><Plus data-icon="inline-start" aria-hidden="true"/>Add label</Button></div>
          </FieldSet>

          <FieldSet>
            <FieldLegend>Resources</FieldLegend>
            {([ ["Requests", requests, setRequests], ["Limits", limits, setLimits] ] as const).map(([title, rows, setRows]) => <FieldGroup key={title}><FieldLabel>{title}</FieldLabel>{rows.map((row, index) => <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" key={`${title}-${index}`}><Field><FieldLabel htmlFor={`${title}-resource-${index}`}>Resource</FieldLabel><Input id={`${title}-resource-${index}`} value={row.key} onChange={(event) => setRows((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, key: event.target.value } : item))} placeholder="cpu"/></Field><Field><FieldLabel htmlFor={`${title}-value-${index}`}>Quantity</FieldLabel><Input id={`${title}-value-${index}`} value={row.value} onChange={(event) => setRows((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, value: event.target.value } : item))} placeholder="500m"/></Field><Button type="button" size="icon" variant="ghost" aria-label={`Remove ${title.toLowerCase()} resource`} onClick={() => setRows((current) => current.filter((_, itemIndex) => itemIndex !== index))}><Trash aria-hidden="true"/></Button></div>)}<div><Button type="button" variant="outline" size="sm" onClick={() => setRows((current) => [...current, { key: "", value: "" }])}><Plus data-icon="inline-start" aria-hidden="true"/>Add resource</Button></div></FieldGroup>)}
          </FieldSet>

          <FieldSet>
            <FieldLegend>Network policy</FieldLegend>
            <div className="grid gap-4 sm:grid-cols-2">
              {([
                ["allowAPIBroker", "API broker", network.allowAPIBroker, "Blocked", "Allowed"],
                ["blockClusterInternal", "Cluster internal access", network.blockClusterInternal, "Allowed", "Blocked"],
                ["blockMetadataService", "Metadata service", network.blockMetadataService, "Allowed", "Blocked"],
              ] as const).map(([key, label, value, falseLabel, trueLabel]) => <Field key={key}><FieldLabel htmlFor={`network-${key}`}>{label}</FieldLabel><Select items={{ false: falseLabel, true: trueLabel }} value={String(value)} onValueChange={(next) => { if (next) updateNetwork(key, next); }}><SelectTrigger id={`network-${key}`} className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="false">{falseLabel}</SelectItem><SelectItem value="true">{trueLabel}</SelectItem></SelectGroup></SelectContent></Select></Field>)}
            </div>
            <FieldGroup><FieldLabel>Allowed domains</FieldLabel>{allowedDomains.map((domain, index) => <div className="flex gap-2" key={`domain-${index}`}><Field><FieldLabel className="sr-only" htmlFor={`domain-${index}`}>Domain</FieldLabel><Input id={`domain-${index}`} value={domain} onChange={(event) => setAllowedDomains((current) => current.map((item, itemIndex) => itemIndex === index ? event.target.value : item))} placeholder="example.com"/></Field><Button type="button" size="icon" variant="ghost" aria-label="Remove allowed domain" onClick={() => setAllowedDomains((current) => current.filter((_, itemIndex) => itemIndex !== index))}><Trash aria-hidden="true"/></Button></div>)}<div><Button type="button" variant="outline" size="sm" onClick={() => setAllowedDomains((current) => [...current, ""])}><Plus data-icon="inline-start" aria-hidden="true"/>Add domain</Button></div></FieldGroup>
          </FieldSet>

          <FieldSet>
            <FieldLegend>MCP servers</FieldLegend>
            {mcpServers.map((server, index) => <FieldGroup key={`mcp-${index}`}><Separator />
              <div className="flex items-center justify-between gap-2"><FieldLabel>Server {index + 1}</FieldLabel><Button type="button" size="sm" variant="ghost" onClick={() => setMcpServers((current) => current.filter((_, itemIndex) => itemIndex !== index))}><Trash data-icon="inline-start" aria-hidden="true"/>Remove server</Button></div>
              <div className="grid gap-3 sm:grid-cols-3"><Field><FieldLabel htmlFor={`mcp-name-${index}`}>Name</FieldLabel><Input id={`mcp-name-${index}`} value={server.name} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, name: event.target.value } : item))}/></Field><Field><FieldLabel htmlFor={`mcp-image-${index}`}>Image</FieldLabel><Input id={`mcp-image-${index}`} value={server.image} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, image: event.target.value } : item))}/></Field><Field><FieldLabel htmlFor={`mcp-port-${index}`}>Port</FieldLabel><Input id={`mcp-port-${index}`} type="number" min="1" max="65535" value={server.port} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, port: event.target.value } : item))}/></Field></div>
              <div className="grid gap-3 sm:grid-cols-2"><Field><FieldLabel htmlFor={`mcp-command-${index}`}>Command</FieldLabel><Textarea id={`mcp-command-${index}`} value={server.command} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, command: event.target.value } : item))} rows={3}/><FieldDescription>One argument per line.</FieldDescription></Field><Field><FieldLabel htmlFor={`mcp-args-${index}`}>Arguments</FieldLabel><Textarea id={`mcp-args-${index}`} value={server.args} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, args: event.target.value } : item))} rows={3}/><FieldDescription>One argument per line.</FieldDescription></Field></div>
              <FieldGroup><FieldLabel>Environment</FieldLabel>{server.env.map((row, rowIndex) => <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" key={`mcp-env-${rowIndex}`}><Field><FieldLabel className="sr-only" htmlFor={`mcp-env-name-${index}-${rowIndex}`}>Name</FieldLabel><Input id={`mcp-env-name-${index}-${rowIndex}`} value={row.key} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, env: item.env.map((entry, entryIndex) => entryIndex === rowIndex ? { ...entry, key: event.target.value } : entry) } : item))} placeholder="Name"/></Field><Field><FieldLabel className="sr-only" htmlFor={`mcp-env-value-${index}-${rowIndex}`}>Value</FieldLabel><Input id={`mcp-env-value-${index}-${rowIndex}`} value={row.value} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, env: item.env.map((entry, entryIndex) => entryIndex === rowIndex ? { ...entry, value: event.target.value } : entry) } : item))} placeholder="Value"/></Field><Button type="button" size="icon" variant="ghost" aria-label="Remove MCP environment variable" onClick={() => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, env: item.env.filter((_, entryIndex) => entryIndex !== rowIndex) } : item))}><Trash aria-hidden="true"/></Button></div>)}<div><Button type="button" size="sm" variant="outline" onClick={() => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, env: [...item.env, { key: "", value: "" }] } : item))}><Plus data-icon="inline-start" aria-hidden="true"/>Add variable</Button></div></FieldGroup>
              <FieldSet><FieldLegend>Resources</FieldLegend>{([["Requests", "requests"], ["Limits", "limits"]] as const).map(([title, key]) => { const rows = server[key]; return <FieldGroup key={`${index}-${key}`}><FieldLabel>{title}</FieldLabel>{rows.map((row, rowIndex) => <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" key={`${key}-${rowIndex}`}><Field><FieldLabel className="sr-only" htmlFor={`mcp-${key}-name-${index}-${rowIndex}`}>Resource</FieldLabel><Input id={`mcp-${key}-name-${index}-${rowIndex}`} value={row.key} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: item[key].map((entry, entryIndex) => entryIndex === rowIndex ? { ...entry, key: event.target.value } : entry) } : item))} placeholder="Resource (for example, cpu)"/></Field><Field><FieldLabel className="sr-only" htmlFor={`mcp-${key}-value-${index}-${rowIndex}`}>Quantity</FieldLabel><Input id={`mcp-${key}-value-${index}-${rowIndex}`} value={row.value} onChange={(event) => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: item[key].map((entry, entryIndex) => entryIndex === rowIndex ? { ...entry, value: event.target.value } : entry) } : item))} placeholder="Quantity (for example, 500m)"/></Field><Button type="button" size="icon" variant="ghost" aria-label={`Remove MCP resource ${title.toLowerCase()}`} onClick={() => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: item[key].filter((_, entryIndex) => entryIndex !== rowIndex) } : item))}><Trash aria-hidden="true"/></Button></div>)}<div><Button type="button" size="sm" variant="outline" onClick={() => setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: [...item[key], { key: "", value: "" }] } : item))}><Plus data-icon="inline-start" aria-hidden="true"/>Add resource</Button></div></FieldGroup>;})}</FieldSet>
              <div className="grid gap-3 sm:grid-cols-2">{([["mountWorkspace", "Mount workspace"], ["mountWorkspaceReadOnly", "Mount workspace read-only"]] as const).map(([key, label]) => <Field key={key}><FieldLabel htmlFor={`mcp-${key}-${index}`}>{label}</FieldLabel><Select items={{ false: "No", true: "Yes" }} value={String(server[key])} onValueChange={(value) => { if (value) setMcpServers((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: value === "true" } : item)); }}><SelectTrigger id={`mcp-${key}-${index}`} className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="false">No</SelectItem><SelectItem value="true">Yes</SelectItem></SelectGroup></SelectContent></Select></Field>)}</div>
            </FieldGroup>)}
            <div><Button type="button" variant="outline" size="sm" onClick={() => setMcpServers((current) => [...current, { name: "", image: "", port: "", command: "", args: "", env: [], requests: [], limits: [], mountWorkspace: false, mountWorkspaceReadOnly: false }])}><Plus data-icon="inline-start" aria-hidden="true"/>Add MCP server</Button></div>
          </FieldSet>
          </FieldGroup>
          </CollapsibleContent>
        </Collapsible>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-18">
        <Card className="max-xl:has-data-[slot=card-footer]:pb-4">
          <CardHeader>
            <CardTitle>Summary</CardTitle>
            <CardAction className="max-w-32 truncate font-mono text-xs text-muted-foreground">{name || "unnamed"}</CardAction>
          </CardHeader>
          <CardContent>
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere font-mono sm:text-right" title={value}>{value}</dd>
                </div>
              ))}
            </dl>
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || !image || (provider !== "none" && !credentialId)}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Creating sandbox…" : "Create sandbox"}
            </Button>
            <Button className="w-full" nativeButton={false} variant="outline" render={<Link href="/sandboxes"/>}>Cancel</Button>
          </CardFooter>
        </Card>
        {namespace && <p className="truncate text-center font-mono text-xs text-muted-foreground">Creates in {namespace}</p>}
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || !image || (provider !== "none" && !credentialId)}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Creating sandbox…" : "Create sandbox"}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href="/sandboxes"/>}>Cancel</Button>
        </div>
      </div>
    </form>
  );
}
