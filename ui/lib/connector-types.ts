export type ConnectorKind = "http" | "mcp" | "git";
export type CatalogKind = "http" | "mcp";
export type ConnectorAuthType = "none" | "bearer" | "header" | "query" | "basic" | "path_token" | "oauth2";
export type CredentialAuthType = "bearer" | "header" | "query" | "basic" | "path_token" | "oauth2";
export type OAuthStatus = "pending" | "connected" | "expired" | "disconnected";
export type RuleEffect = "allow" | "ask" | "deny";
export type BindingTargetType = "agent" | "task" | "sandbox" | "thread";
export type AuditDecision = "allow" | "deny" | "error";

export type ConnectorRule = {
  methods: string[];
  pathPattern: string;
  effect: RuleEffect | string;
};

export type ToolRule = {
  name: string;
  effect: RuleEffect | string;
};

export type CatalogPlugin = {
  sourceRepo: string;
  commitSha: string;
  subpath?: string;
  version?: string;
  importedAt?: string;
};

export type CatalogSkill = {
  name: string;
  description?: string;
};

export type ConnectorCatalogItem = {
  id: string;
  slug: string;
  displayName: string;
  description?: string;
  iconKey?: string;
  iconUrl?: string;
  authorName?: string;
  authorUrl?: string;
  homepageUrl?: string;
  license?: string;
  category: string;
  kind: CatalogKind | string;
  defaultUpstreamUrl?: string;
  defaultAuthType: ConnectorAuthType | string;
  defaultHeaderName?: string;
  defaultQueryParam?: string;
  defaultOAuthClientId?: string;
  defaultOAuthScope?: string;
  hasDefaultOAuthClientSecret?: boolean;
  suggestedRules?: ConnectorRule[] | null;
  suggestedAllowedTools?: ToolRule[] | null;
  plugin?: CatalogPlugin;
  discoveredSkills?: CatalogSkill[] | null;
  enabled: boolean;
  builtIn: boolean;
  createdAt: string;
  updatedAt: string;
};

export type PluginImportResult = {
  item: ConnectorCatalogItem;
  discoveredSkills: string[] | null;
  skippedPaths?: string[] | null;
};

export type PluginSyncResult = {
  item: ConnectorCatalogItem;
  updated: boolean;
  previousSha?: string;
  currentSha: string;
  discoveredSkills?: string[] | null;
  skippedPaths?: string[] | null;
};

export type DiscoveredConnectorPlugin = {
  slug: string;
  displayName?: string;
  description?: string;
  category?: string;
  sourceRepo: string;
  ref?: string;
  subpath?: string;
  iconUrl?: string;
  alreadyImported: boolean;
  updateAvailable: boolean;
  existingSha?: string;
};

export type DiscoverConnectorPluginsResult = {
  repoUrl: string;
  commitSha: string;
  items: DiscoveredConnectorPlugin[] | null;
};

export type BulkImportConnectorPluginItem = {
  slug: string;
  category?: string;
  iconKey?: string;
  iconUrl?: string;
  repoUrl: string;
  commitSha?: string;
  ref?: string;
  subpath?: string;
};

export type BulkImportConnectorPluginResult = {
  slug: string;
  repoUrl?: string;
  subpath?: string;
  status: "imported" | "updated" | "skipped" | "failed" | string;
  error?: string;
  item?: ConnectorCatalogItem;
  discoveredSkills?: string[] | null;
  skippedPaths?: string[] | null;
};

export type BulkImportConnectorPluginsResult = {
  results: BulkImportConnectorPluginResult[] | null;
};

export const bulkImportMaxItems = 50;

export function discoveredPluginStatus(item: Pick<DiscoveredConnectorPlugin, "alreadyImported" | "updateAvailable">) {
  if (item.updateAvailable) return "Update available";
  if (item.alreadyImported) return "Up to date";
  return "New";
}

export function bulkImportPin(item: Pick<DiscoveredConnectorPlugin, "sourceRepo" | "ref">, discovered: Pick<DiscoverConnectorPluginsResult, "repoUrl" | "commitSha">) {
  const sourceRepo = item.sourceRepo.trim();
  const scannedRepo = discovered.repoUrl.trim();
  if (!sourceRepo || sourceRepo.toLowerCase() === scannedRepo.toLowerCase()) {
    return { commitSha: discovered.commitSha };
  }
  const ref = item.ref?.trim() ?? "";
  if (/^[0-9a-f]{40}$/i.test(ref)) return { commitSha: ref.toLowerCase() };
  if (ref) return { ref };
  return {};
}

export type ConnectorCredential = {
  id: string;
  namespace: string;
  name: string;
  authType: CredentialAuthType | string;
  headerName?: string;
  queryParam?: string;
  username?: string;
  keyVersion: number;
  oauthStatus?: OAuthStatus | string;
  oauthExpiresAt?: string;
  oauthScope?: string;
  lastUsedAt?: string;
  createdBy?: string;
  updatedBy?: string;
  createdAt: string;
  updatedAt: string;
};

export type Connector = {
  id: string;
  namespace: string;
  slug: string;
  displayName?: string;
  description?: string;
  iconKey?: string;
  iconUrl?: string;
  upstreamUrl: string;
  credentialId: string;
  catalogSlug?: string;
  kind: ConnectorKind | string;
  rules: ConnectorRule[] | null;
  allowedTools: ToolRule[] | null;
  enabled: boolean;
  rateLimitRps?: number;
  createdBy?: string;
  updatedBy?: string;
  createdAt: string;
  updatedAt: string;
};

export type ConnectorBinding = {
  id: string;
  namespace: string;
  connectorId: string;
  connectorSlug: string;
  targetType: BindingTargetType | string;
  targetId: string;
  rules: ConnectorRule[] | null;
  allowedTools: ToolRule[] | null;
  createdBy?: string;
  createdAt: string;
};

export type ConnectorAuditEvent = {
  id: string;
  namespace: string;
  connectorSlug: string;
  taskId?: string;
  executionId?: string;
  method: string;
  path: string;
  decision: AuditDecision | string;
  statusCode: number;
  reason?: string;
  createdAt: string;
};

export type DiscoveredTool = {
  name: string;
  description?: string;
  inputSchema?: Record<string, unknown>;
  schemaDigest: string;
  suggestedEffect?: string;
  annotations?: {
    readOnlyHint?: boolean;
    destructiveHint?: boolean;
    idempotentHint?: boolean;
    openWorldHint?: boolean;
  };
};

export type StartOAuthRequest = {
  clientId?: string;
  clientSecret?: string;
  scope?: string;
  returnTo?: string;
};

export type StartOAuthResponse = {
  authorizationUrl: string;
  state: string;
  expiresAt: string;
};

export type ConnectorPolicy = {
  rules: ConnectorRule[];
  allowedTools: ToolRule[];
};

export const slugPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
export const iconKeyPattern = /^[a-z0-9_-]{1,64}$/;

export const httpMethods = ["*", "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"] as const;

export const connectorKinds: ConnectorKind[] = ["mcp", "http", "git"];
export const catalogKinds: CatalogKind[] = ["mcp", "http"];

export const staticAuthTypes: CredentialAuthType[] = ["bearer", "header", "query", "basic", "path_token"];
export const credentialAuthTypes: CredentialAuthType[] = [...staticAuthTypes, "oauth2"];

export const catalogAuthTypes: ConnectorAuthType[] = ["none", "bearer", "header", "query", "basic", "path_token"];

export const bindingTargetTypes: BindingTargetType[] = ["agent", "thread", "task", "sandbox"];

export function catalogSkills(item?: Pick<ConnectorCatalogItem, "discoveredSkills">) {
  return (Array.isArray(item?.discoveredSkills) ? item.discoveredSkills : []).filter((skill) => skill?.name);
}

export function iconError(iconKey: string, iconUrl: string) {
  if (iconKey && !iconKeyPattern.test(iconKey)) return "Icon key can use lowercase letters, numbers, hyphens, and underscores.";
  if (iconUrl && !iconUrl.startsWith("https://")) return "Icon URL must use https://.";
  return "";
}

export function connectorLabel(connector: Pick<Connector, "displayName" | "slug">) {
  return connector.displayName?.trim() || connector.slug;
}

export function connectorOptionLabel(connector: Pick<Connector, "displayName" | "slug">) {
  const label = connectorLabel(connector);
  return label === connector.slug ? label : `${label} (${connector.slug})`;
}

export function uniqueName(base: string, taken: Iterable<string>, maxLength = Infinity) {
  const used = new Set(taken);
  if (!used.has(base)) return base;
  for (let n = 2; ; n++) {
    const suffix = `-${n}`;
    const candidate = `${base.slice(0, maxLength - suffix.length).replace(/-+$/, "")}${suffix}`;
    if (!used.has(candidate)) return candidate;
  }
}

export function defaultCredentialName(slug: string, oauth: boolean, taken: Iterable<string>, catalogSlug?: string) {
  const value = slug.trim();
  if (!value) return "";
  const base = catalogSlug && (value === catalogSlug || (value.startsWith(`${catalogSlug}-`) && /^\d+$/.test(value.slice(catalogSlug.length + 1)))) ? catalogSlug : value;
  return uniqueName(`${base}-${oauth ? "oauth" : "key"}`, taken);
}

export function connectorHref(slug: string) {
  return `/connectors/${encodeURIComponent(slug)}`;
}

export function authTypeLabel(authType: string) {
  switch (authType) {
    case "none":
      return "None";
    case "bearer":
      return "Bearer";
    case "header":
      return "Header";
    case "query":
      return "Query";
    case "basic":
      return "Basic";
    case "path_token":
      return "Path token";
    case "oauth2":
      return "OAuth 2.1";
    default:
      return authType;
  }
}

export function kindLabel(kind: string) {
  if (kind === "mcp") return "MCP";
  if (kind === "git") return "Git";
  return "HTTP";
}

export function targetTypeLabel(type: string) {
  switch (type) {
    case "agent":
      return "Agent";
    case "thread":
      return "Thread";
    case "task":
      return "Task";
    case "sandbox":
      return "Sandbox";
    default:
      return type;
  }
}

export function shortSha(sha?: string) {
  return sha ? sha.slice(0, 7) : "";
}

export function credentialDetail(credential: ConnectorCredential) {
  if (credential.authType === "header") return credential.headerName ?? "";
  if (credential.authType === "query") return credential.queryParam ?? "";
  if (credential.authType === "basic") return credential.username ?? "";
  return "";
}

export function upstreamError(raw: string, authType?: string) {
  const value = raw.trim();
  if (!value) return "Enter an upstream URL.";
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "Enter a valid HTTPS URL.";
  }
  if (url.protocol !== "https:") return "Upstream URL must use https://.";
  if (url.username || url.password) return "Upstream URL cannot include credentials.";
  if (url.port && url.port !== "443") return "Upstream URL must use port 443.";
  if (value.includes("?") || value.includes("#")) return "Upstream URL cannot include a query or fragment.";
  const tokens = value.split("{token}").length - 1;
  if (authType === "path_token" && tokens !== 1) return "Path token auth needs exactly one {token} in the upstream path.";
  if (authType && authType !== "path_token" && tokens > 0) return "Remove {token} from the upstream URL or choose path token auth.";
  return "";
}

export function ruleError(rule: ConnectorRule) {
  if (!rule.methods?.length) return "Choose at least one method.";
  if (!rule.pathPattern.startsWith("/")) return "Path must start with /.";
  if (rule.effect !== "allow" && rule.effect !== "deny") return "Choose allow or deny.";
  return "";
}

export function toolNameError(name: string) {
  if (!name) return "Enter a tool name.";
  if (/[\s\x00-\x20\x7f]/.test(name)) return "Tool names cannot contain spaces.";
  const star = name.indexOf("*");
  if (star >= 0 && star !== name.length - 1) return "A wildcard * is only allowed at the end.";
  return "";
}

export function matchTool(pattern: string, name: string) {
  if (pattern === "*") return true;
  if (pattern.endsWith("*")) return name.startsWith(pattern.slice(0, -1));
  return pattern === name;
}

export function toolEffect(rules: ToolRule[], name: string): "allow" | "ask" | "deny" {
  let effect: "allow" | "ask" | "deny" = "deny";
  for (const rule of rules) {
    if (!matchTool(rule.name, name)) continue;
    if (rule.effect === "deny") return "deny";
    if (rule.effect === "ask") effect = "ask";
    else if (rule.effect === "allow" && effect !== "ask") effect = "allow";
  }
  return effect;
}

export function toolAllowed(rules: ToolRule[], name: string) {
  return toolEffect(rules, name) === "allow";
}

export function setToolEffect(rules: ToolRule[], name: string, effect: "allow" | "ask" | "deny"): ToolRule[] {
  const rest = rules.filter((rule) => rule.name !== name);
  if (toolEffect(rest, name) === effect) return rest;
  return [...rest, { name, effect }];
}

export function setToolAllowed(rules: ToolRule[], name: string, allow: boolean): ToolRule[] {
  return setToolEffect(rules, name, allow ? "allow" : "deny");
}

export function setToolsAllowed(rules: ToolRule[], names: string[], allow: boolean): ToolRule[] {
  const targets = new Set(names);
  const rest = rules.filter((rule) => !targets.has(rule.name));
  const added: ToolRule[] = [];
  for (const name of targets) {
    const effect = allow ? "allow" : "deny";
    if (toolEffect(rest, name) !== effect) added.push({ name, effect });
  }
  return [...rest, ...added];
}

export function suggestedToolEffect(value?: string): "allow" | "ask" | undefined {
  return value === "allow" || value === "ask" ? value : undefined;
}

export function toolIncluded(rules: ToolRule[], name: string) {
  const effect = toolEffect(rules, name);
  return effect === "allow" || effect === "ask";
}

export function applyDiscoverDefaults(saved: ToolRule[], discovered: { name: string; suggestedEffect?: string }[]): ToolRule[] {
  let next = saved.map((rule) => ({ ...rule }));
  for (const tool of discovered) {
    if (saved.some((rule) => matchTool(rule.name, tool.name))) continue;
    const suggested = suggestedToolEffect(tool.suggestedEffect);
    if (suggested) next = setToolEffect(next, tool.name, suggested);
  }
  return next;
}

export function includeTools(rules: ToolRule[], tools: { name: string; suggestedEffect?: string }[]): ToolRule[] {
  let next = rules;
  for (const tool of tools) {
    if (toolIncluded(next, tool.name)) continue;
    next = setToolEffect(next, tool.name, suggestedToolEffect(tool.suggestedEffect) ?? "allow");
  }
  return next;
}

export function followToolSuggestions(rules: ToolRule[], names: string[], discovered: { name: string; suggestedEffect?: string }[]): ToolRule[] {
  const suggestions = new Map(discovered.map((tool) => [tool.name, suggestedToolEffect(tool.suggestedEffect)]));
  let next = rules;
  for (const name of names) {
    const suggested = suggestions.get(name);
    if (suggested) next = setToolEffect(next, name, suggested);
  }
  return next;
}

export function setToolsEffect(rules: ToolRule[], names: string[], effect: "allow" | "ask" | "deny"): ToolRule[] {
  let next = rules;
  for (const name of names) next = setToolEffect(next, name, effect);
  return next;
}

export const connectorMaxBodyBytes = 256 * 1024;

export function policyTooLarge(body: object) {
  return new TextEncoder().encode(JSON.stringify(body)).length > connectorMaxBodyBytes;
}

export function policyOf(source: { kind?: string; rules?: ConnectorRule[] | null; allowedTools?: ToolRule[] | null }): ConnectorPolicy {
  return {
    rules: (source.rules ?? []).map((rule) => ({ ...rule, methods: [...(rule.methods ?? [])] })),
    allowedTools: (source.allowedTools ?? []).map((rule) => ({ ...rule })),
  };
}

export function allowCount(kind: string, policy: { rules?: ConnectorRule[] | null; allowedTools?: ToolRule[] | null }) {
  const list: { effect: string }[] = kind === "mcp" ? policy.allowedTools ?? [] : policy.rules ?? [];
  return list.filter((rule) => rule.effect === "allow").length;
}

export function policySummary(kind: string, policy: { rules?: ConnectorRule[] | null; allowedTools?: ToolRule[] | null }) {
  const count = allowCount(kind, policy);
  const asks = kind === "mcp" ? (policy.allowedTools ?? []).filter((rule) => rule.effect === "ask").length : 0;
  if (count === 0 && asks === 0) return "Deny all";
  const parts = [];
  if (count > 0) parts.push(`${count} allow ${count === 1 ? "rule" : "rules"}`);
  if (asks > 0) parts.push(`${asks} ask ${asks === 1 ? "rule" : "rules"}`);
  return parts.join(", ");
}

export function bindingPolicyBody(kind: string, policy: ConnectorPolicy) {
  return kind === "mcp" ? { rules: [], allowedTools: policy.allowedTools } : { rules: policy.rules, allowedTools: [] };
}

// The gateway copies catalog suggestions into an empty create policy, so a
// deny-all placeholder keeps a new connector closed until the admin opts in.
export const denyAllRules: ConnectorRule[] = [{ methods: ["*"], pathPattern: "/**", effect: "deny" }];
export const denyAllTools: ToolRule[] = [{ name: "*", effect: "deny" }];

export function gitReadOnlyRules(repo: string): ConnectorRule[] {
  const base = `/${repo.replace(/^\/+|\/+$/g, "")}`;
  return [
    { methods: ["GET"], pathPattern: `${base}/info/refs`, effect: "allow" },
    { methods: ["POST"], pathPattern: `${base}/git-upload-pack`, effect: "allow" },
  ];
}

export function oauthScopes(scope?: string) {
  return [...new Set((scope ?? "").split(/[\s,]+/).filter(Boolean))];
}

export type CatalogOAuthDefaults = {
  clientId: string;
  clientSecret: string;
  scope: string;
  clearSecret: boolean;
};

export function catalogOAuthDefaultsPatch(defaults: CatalogOAuthDefaults) {
  return {
    defaultOAuthClientId: defaults.clientId.trim(),
    defaultOAuthScope: oauthScopes(defaults.scope).join(" "),
    ...(defaults.clientSecret
      ? { defaultOAuthClientSecret: defaults.clientSecret }
      : defaults.clearSecret ? { defaultOAuthClientSecret: "" } : {}),
  };
}

export function oauthStartBody(slug: string, options: Omit<StartOAuthRequest, "returnTo"> = {}): StartOAuthRequest {
  const body: StartOAuthRequest = { returnTo: connectorHref(slug) };
  if (options.clientId?.trim()) body.clientId = options.clientId.trim();
  if (options.clientSecret) body.clientSecret = options.clientSecret;
  if (options.scope?.trim()) body.scope = options.scope.trim();
  return body;
}

export function oauthReasonMessage(reason?: string | null) {
  switch (reason) {
    case "access_denied":
      return "Access was denied on the provider's authorization page.";
    case "missing_code":
      return "The provider did not return an authorization code.";
    case "token_exchange_failed":
      return "The provider rejected the token exchange.";
    case "token_save_failed":
      return "The OAuth token could not be saved.";
    default:
      return "The OAuth connection did not finish.";
  }
}
