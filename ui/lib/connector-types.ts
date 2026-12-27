export type ConnectorKind = "http" | "mcp";
export type ConnectorAuthType = "none" | "bearer" | "header" | "query" | "basic" | "path_token";
export type CredentialAuthType = "bearer" | "header" | "query" | "basic" | "path_token";
export type RuleEffect = "allow" | "deny";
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

export type ConnectorCatalogItem = {
  id: string;
  slug: string;
  displayName: string;
  description?: string;
  iconUrl?: string;
  category: string;
  kind: ConnectorKind | string;
  defaultUpstreamUrl?: string;
  defaultAuthType: ConnectorAuthType | string;
  defaultHeaderName?: string;
  defaultQueryParam?: string;
  suggestedRules?: ConnectorRule[] | null;
  suggestedAllowedTools?: ToolRule[] | null;
  plugin?: CatalogPlugin;
  enabled: boolean;
  builtIn: boolean;
  createdAt: string;
  updatedAt: string;
};

export type ConnectorCredential = {
  id: string;
  namespace: string;
  name: string;
  authType: CredentialAuthType | string;
  headerName?: string;
  queryParam?: string;
  username?: string;
  keyVersion: number;
  lastUsedAt?: string;
  createdAt: string;
  updatedAt: string;
};

export type Connector = {
  id: string;
  namespace: string;
  slug: string;
  displayName?: string;
  description?: string;
  upstreamUrl: string;
  credentialId: string;
  catalogSlug?: string;
  kind: ConnectorKind | string;
  rules: ConnectorRule[] | null;
  allowedTools: ToolRule[] | null;
  enabled: boolean;
  rateLimitRps?: number;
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
  annotations?: {
    readOnlyHint?: boolean;
    destructiveHint?: boolean;
    idempotentHint?: boolean;
    openWorldHint?: boolean;
  };
};

export const slugPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

export const httpMethods = ["*", "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"] as const;

export const credentialAuthTypes: CredentialAuthType[] = ["bearer", "header", "query", "basic", "path_token"];

export const catalogAuthTypes: ConnectorAuthType[] = ["none", "bearer", "header", "query", "basic", "path_token"];

export function connectorLabel(connector: Pick<Connector, "displayName" | "slug">) {
  return connector.displayName?.trim() || connector.slug;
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
    default:
      return authType;
  }
}

export function kindLabel(kind: string) {
  return kind === "mcp" ? "MCP" : "HTTP";
}
