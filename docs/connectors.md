# Declarative Connector Gateway

The declarative connector gateway lets sandboxed agents call external HTTPS APIs (such as GitHub, GitLab, and Linear) without ever receiving raw upstream credentials inside the sandbox container. Operators define encrypted credentials, declarative connector specs, policy rules, and target bindings through `buddy-api`. At runtime, `buddy-connector-gateway` authenticates short-lived capability tokens, evaluates method and path policies, injects upstream authentication headers or query parameters, records append-only audit events, and forwards requests over HTTPS.

## Architecture Overview

Connector traffic is split across three components with distinct trust boundaries:

| Component | Role | Responsibilities |
| --- | --- | --- |
| `buddy-api` | Control plane | Manages connector credentials, connector definitions, bindings, and audit event queries. Encrypts secrets at rest with envelope keyset encryption (AAD bound to `namespace` and `credentialId`). Issues and revokes short-lived sandbox capability tokens tied to a sandbox creation ID and UID. |
| `buddy-connector-gateway` | Data plane | Standalone HTTP proxy serving `/c/<slug>/<upstream-path>` for HTTP connectors, `/mcp/<slug>` for remote Streamable HTTP MCP connectors, and `/git/<slug>/<repo-path>` for Smart-HTTP Git connectors. Validates capability tokens, resolves matching connector and binding records, enforces default-deny policies (`rules` for HTTP and Git, `allowedTools` for MCP), isolates `Mcp-Session-Id` per execution in PostgreSQL, injects outbound credentials, enforces per-connector rate limits, writes fail-closed audit events, and forwards requests to validated public HTTPS upstreams. |
| `buddy-egress-gateway` | Network egress boundary | Controls general outbound HTTP/HTTPS egress from sandbox pods based on sandbox network policy and domain allowlists. Independent from authenticated connector proxying; connector requests route directly to `buddy-connector-gateway` over cluster-internal networking when `spec.network.allowAPIBroker` is enabled. |

```mermaid
flowchart LR
    Agent["Sandbox Pod (Agent)"] -->|"POST /c/{slug}/{path} + BUDDY_BROKER_TOKEN"| CG["buddy-connector-gateway (Data Plane)"]
    User["Operator / Client"] -->|"CRUD /api/v1/connector-*"| API["buddy-api (Control Plane)"]
    API -->|"Encrypted creds, specs, bindings, capabilities"| DB[("PostgreSQL")]
    CG -->|"Auth token, resolve policy, decrypt secret, write audit"| DB
    CG -->|"HTTPS:443 + injected auth"| Upstream["External HTTPS API"]
    Agent -.->|"General egress (if allowed)"| EG["buddy-egress-gateway"]
```

### Request Security Model

- Upstream URLs must use `https` on port `443` with a public fully qualified DNS hostname. Raw IP literals, userinfo, query strings, fragments, and internal suffixes (`.local`, `.internal`, `.svc`, `.cluster.local`, `.localhost`, `.arpa`, `.home.arpa`) are rejected.
- Request paths must start with `/c/<slug>/` for HTTP connectors, match `/mcp/<slug>` exactly (no extra segments or trailing slash) for MCP connectors, or match a Smart-HTTP Git endpoint under `/git/<slug>/<repo>` (`GET /<repo>/info/refs?service=git-upload-pack|git-receive-pack`, `POST /<repo>/git-upload-pack`, `POST /<repo>/git-receive-pack`) for Git connectors. Encoded slashes (`%2f`, `%5c`), dot segments (`.` or `..`), backslashes, double slashes, control characters, and fragments are rejected.
- Calling a connector through the wrong route prefix (`/c/`, `/mcp/`, or `/git/`) returns `403 Forbidden` and writes an audit event with `reason: "connector_kind_mismatch"`.
- Outbound redirects are disabled (`http.ErrUseLastResponse`) so injected credentials are never forwarded to a redirect target.
- Only an explicit allowlist of request headers is forwarded upstream: `Accept`, `Accept-Encoding` (forced to `identity` on `/mcp/`), `Content-Type`, `User-Agent`, `If-None-Match`, `If-Modified-Since`, and `X-Request-Id`. On `/mcp/`, `Mcp-Protocol-Version`, verified `Mcp-Session-Id`, and validated `Last-Event-ID` (on `GET`) are also forwarded. On `/git/`, only `Content-Type`, `Accept`, `Accept-Encoding`, `Git-Protocol`, and `User-Agent` are forwarded.
- Secrets are scrubbed from error logs before logging.
- Policy rules are evaluated with AND semantics: both the connector's policy and the binding's policy must allow the request (`rules` for HTTP connectors, `allowedTools` for MCP connectors). Evaluation is default-deny, and any matching `deny` rule overrides all `allow` rules.

## Namespace RBAC

All connector endpoints are scoped to the caller's active namespace.

| Role | Allowed Operations |
| --- | --- |
| `owner`, `admin` | Create, update, and delete connector credentials, connectors, and connector bindings. All read operations. |
| `member` | List connector credentials (metadata only; secret values and ciphertext are never returned), list and get connectors, list connector bindings, and list connector audit events. |

Unauthenticated requests return `401 Unauthorized`. Mutation attempts by a `member` return `403 Forbidden`.

## API Endpoints

All endpoints are served by `buddy-api` under `/api/v1`:

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/api/v1/connector-credentials` | List connector credential metadata |
| `POST` | `/api/v1/connector-credentials` | Create an encrypted connector credential |
| `PATCH` | `/api/v1/connector-credentials/{id}` | Update metadata or rotate secret value |
| `DELETE` | `/api/v1/connector-credentials/{id}` | Delete an unreferenced credential |
| `GET` | `/api/v1/connectors` | List connectors |
| `POST` | `/api/v1/connectors` | Create a connector |
| `GET` | `/api/v1/connectors/{slug}` | Get a connector by slug |
| `PATCH` | `/api/v1/connectors/{slug}` | Update a connector |
| `DELETE` | `/api/v1/connectors/{slug}` | Delete a connector |
| `GET` | `/api/v1/connector-bindings` | List bindings (`?targetType=&targetId=`) |
| `POST` | `/api/v1/connector-bindings` | Bind a connector to a target |
| `DELETE` | `/api/v1/connector-bindings/{id}` | Delete a binding |
| `GET` | `/api/v1/connector-audit-events` | List audit events (`?slug=&taskId=&decision=&limit=&cursor=`) |

### Supported Enum Values

- Credential `authType`: `bearer`, `header`, `query`, `basic`, `path_token`, `oauth2`.
  - `bearer`: injects `Authorization: Bearer <value>`.
  - `header`: injects `<headerName>: <value>` (no prefix is added). Forbidden headers include `Host`, `Cookie`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Forwarded`, `X-Forwarded-*`, and `X-Buddy-Connector-Token`.
  - `query`: appends `<queryParam>=<value>` to the upstream query string.
  - `basic`: injects HTTP Basic auth using `username` and `value`.
  - `path_token`: substitutes a single `{token}` placeholder in the connector `upstreamUrl` path with the URL-escaped secret value. The `{token}` placeholder is forbidden in scheme, host, port, query, fragment, and caller request paths.
  - `oauth2`: managed OAuth 2.1 + PKCE (`S256`) credential for remote MCP connectors. Access tokens are injected as `Authorization: Bearer <access_token>`. Manual secret rotation and changing `authType` to or from `oauth2` are rejected.
- Connector `kind`: `http` (default), `mcp`, `git`.
- Tool rule `effect`: `allow`, `deny`. Each rule matches an exact tool name, `*`, or a single trailing `*` prefix wildcard (for example, `get_*`). Empty `allowedTools` denies all tools.
- Binding `targetType`: `agent`, `task`, `sandbox`, `thread`.
- Rule `effect`: `allow`, `deny`.
- Rule `methods`: `*`, `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`.
- Audit `decision`: `allow`, `deny`, `error`.

### Audit Event Pagination

`GET /api/v1/connector-audit-events` uses cursor pagination:

- `limit`: integer from `1` to `200` (default `50`).
- `cursor`: opaque base64url-encoded pipe-delimited string encoding `createdAt|id`, where `createdAt` is a UTC `RFC3339Nano` timestamp and `id` is the numeric event ID. Pass the `nextCursor` value from the previous response unchanged.

## Example Connector Configurations

The examples below use `curl` with `BUDDY_API_URL` and `BUDDY_TOKEN` set for a namespace `owner` or `admin`.

### GitHub (Bearer Auth)

1. Create the credential:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-credentials" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "github-bot-token",
    "authType": "bearer",
    "value": "ghp_replace_with_token"
  }'
```

2. Create a read-mostly connector allowing issues and pull requests while denying deletions:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connectors" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "slug": "github",
    "displayName": "GitHub REST API",
    "description": "Access issues and pull requests for selected repositories.",
    "upstreamUrl": "https://api.github.com",
    "credentialId": "ccred_replace_with_id",
    "enabled": true,
    "rateLimitRps": 20,
    "rules": [
      {
        "methods": ["GET"],
        "pathPattern": "/repos/acme/*/issues",
        "effect": "allow"
      },
      {
        "methods": ["GET", "POST"],
        "pathPattern": "/repos/acme/*/pulls/**",
        "effect": "allow"
      },
      {
        "methods": ["DELETE"],
        "pathPattern": "/**",
        "effect": "deny"
      }
    ]
  }'
```

3. Bind the connector to an agent (narrowing permissions further):

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-bindings" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "connectorSlug": "github",
    "targetType": "agent",
    "targetId": "agent_replace_with_id",
    "rules": [
      {
        "methods": ["GET"],
        "pathPattern": "/repos/acme/**",
        "effect": "allow"
      }
    ]
  }'
```

### GitLab (`PRIVATE-TOKEN` Header Auth)

GitLab accepts personal and project access tokens via the `PRIVATE-TOKEN` header. Use `authType: "header"` with `headerName: "PRIVATE-TOKEN"`.

1. Create the credential:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-credentials" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "gitlab-read-token",
    "authType": "header",
    "headerName": "PRIVATE-TOKEN",
    "value": "glpat_replace_with_token"
  }'
```

2. Create the connector:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connectors" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "slug": "gitlab",
    "displayName": "GitLab API v4",
    "upstreamUrl": "https://gitlab.com/api/v4",
    "credentialId": "ccred_replace_with_id",
    "enabled": true,
    "rules": [
      {
        "methods": ["GET"],
        "pathPattern": "/projects/*/merge_requests",
        "effect": "allow"
      },
      {
        "methods": ["GET"],
        "pathPattern": "/projects/*/issues",
        "effect": "allow"
      }
    ]
  }'
```

### Linear (`Authorization` Header Auth)

Linear API keys are passed directly in the `Authorization` header without a `Bearer ` prefix. Use `authType: "header"` with `headerName: "Authorization"`. (For Linear OAuth tokens that require a `Bearer ` prefix, use `authType: "bearer"` instead.)

1. Create the credential:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-credentials" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "linear-api-key",
    "authType": "header",
    "headerName": "Authorization",
    "value": "lin_api_replace_with_key"
  }'
```

2. Create the connector:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connectors" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "slug": "linear",
    "displayName": "Linear GraphQL API",
    "upstreamUrl": "https://api.linear.app",
    "credentialId": "ccred_replace_with_id",
    "enabled": true,
    "rules": [
      {
        "methods": ["POST"],
        "pathPattern": "/graphql",
        "effect": "allow"
      }
    ]
  }'
```

### Telegram (`path_token` Auth)

Telegram Bot API embeds the bot token directly in the URL path (`https://api.telegram.org/bot<token>/<method>`). Use `authType: "path_token"` with a single `{token}` placeholder in `upstreamUrl`.

1. Create the credential:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-credentials" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "telegram-bot-token",
    "authType": "path_token",
    "value": "123456:replace_with_bot_token"
  }'
```

2. Create the connector:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connectors" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "slug": "telegram",
    "displayName": "Telegram Bot API",
    "upstreamUrl": "https://api.telegram.org/bot{token}",
    "credentialId": "ccred_replace_with_id",
    "enabled": true,
    "rules": [
      {
        "methods": ["POST"],
        "pathPattern": "/sendMessage",
        "effect": "allow"
      }
    ]
  }'
```

From inside a sandbox pod, call `/c/telegram/sendMessage`. The gateway substitutes `{token}` only on the outbound upstream request and scrubs both raw and URL-escaped token forms from transport errors, logs, and upstream 4xx/5xx error bodies.

## Sandbox Pod Environment Contract

When a sandbox execution has one or more bound connectors, `buddy-api` enables `spec.network.allowAPIBroker: true`, issues a short-lived execution-bounded capability token, and injects the following environment variables into the sandbox pod:

| Variable | Description |
| --- | --- |
| `BUDDY_BROKER_URL` | Base URL of the `buddy-connector-gateway` service (default `http://buddy-connector-gateway.buddy-sandboxes-system.svc:8080`, configurable via `CONNECTOR_GATEWAY_URL`). |
| `BUDDY_BROKER_TOKEN` | Short-lived capability token bound to the sandbox execution. Send it as `X-Buddy-Connector-Token` (or `Authorization: Bearer <token>`) on every request to `BUDDY_BROKER_URL`. |
| `BUDDY_CONNECTOR_SLUGS` | Sorted, comma-separated list of connector slugs bound to the execution (for example, `github,gitlab,linear`). |

Example call from inside a sandbox pod:

```bash
curl -sS "$BUDDY_BROKER_URL/c/github/repos/acme/app/issues" \
  -H "X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN"
```

When the execution finishes, exceeds its budget, or is swept after expiration, `buddy-api` revokes the capability token so it cannot be reused.

## Remote MCP Connectors (`/mcp/<slug>`)

Register a remote Streamable HTTP MCP server by setting `kind: "mcp"` and declaring `allowedTools` on both the connector and any binding:

- `POST /mcp/<slug>`: accepts a single `application/json` JSON-RPC object (rejects `Content-Encoding`, batch arrays, and duplicate JSON keys). Filters `tools/list` responses (both `application/json` and `text/event-stream`) and gates `tools/call` against the logical AND of connector and binding `allowedTools`. Denied tool calls return HTTP `200` with JSON-RPC error `-32003` and record an audit row with `reason: "tool_denied"`.
- `GET /mcp/<slug>`: proxies unbuffered server-initiated SSE streams (`http.Flusher`, `X-Accel-Buffering: no`) with a `5m` idle timeout and `30m` total timeout. Passes validated `Last-Event-ID` when session ownership passes.
- `DELETE /mcp/<slug>`: requires an owned `Mcp-Session-Id`, forwards termination upstream, and revokes the session row in PostgreSQL across all gateway replicas.
- `Mcp-Session-Id` values are stored as SHA-256 hashes in `connector_mcp_sessions` scoped to `(execution_key, connector_id)` and swept periodically by `buddy-api`.

## Smart-HTTP Git Connectors (`/git/<slug>/*`)

Register a Smart-HTTP Git upstream (for example GitHub or GitLab) by setting `kind: "git"` and scoping repository access with `rules` on both the connector and each binding:

- Allowed endpoints are strictly `GET /<repo>/info/refs?service=git-upload-pack`, `GET /<repo>/info/refs?service=git-receive-pack`, `POST /<repo>/git-upload-pack`, and `POST /<repo>/git-receive-pack`. All other paths, methods, and query parameters are rejected.
- On `GET /<repo>/info/refs?service=<svc>`, policy rules are evaluated for both `GET /<repo>/info/refs` and `POST /<repo>/<svc>`. A read-only rule set that allows only `GET` and `POST /<repo>/git-upload-pack` blocks pushes on both `POST /<repo>/git-receive-pack` and `GET /<repo>/info/refs?service=git-receive-pack`.
- Streaming limits default to `32 MiB` request bodies, `64 MiB` response bodies, and a `5m` request timeout. HTTP/2 is disabled and redirects are not followed. Secrets are scrubbed from logs, response headers (including `Location`), and `4xx`/`5xx` bodies.

Create a GitHub PAT credential using HTTP Basic auth (`x-access-token` as username):

```bash
CRED_ID=$(curl -sS -X POST "$BUDDY_API_URL/api/v1/connector-credentials" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "github-git-pat",
    "authType": "basic",
    "username": "x-access-token",
    "value": "ghp_replace_with_token"
  }' | jq -r '.id')
```

Read-only connector and binding for `acme/app.git`:

```bash
curl -sS -X POST "$BUDDY_API_URL/api/v1/connectors" \
  -H "Authorization: Bearer $BUDDY_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{
    \"slug\": \"github-git\",
    \"displayName\": \"GitHub Git\",
    \"kind\": \"git\",
    \"upstreamUrl\": \"https://github.com\",
    \"credentialId\": \"$CRED_ID\",
    \"rules\": [
      {\"methods\": [\"GET\"], \"pathPattern\": \"/acme/app.git/info/refs\", \"effect\": \"allow\"},
      {\"methods\": [\"POST\"], \"pathPattern\": \"/acme/app.git/git-upload-pack\", \"effect\": \"allow\"}
    ]
  }"
```

To grant read-write access (clone and push) to `acme/app.git`, allow `GET` and `POST` on `/acme/app.git/**`:

```json
{
  "rules": [
    {"methods": ["GET", "POST"], "pathPattern": "/acme/app.git/**", "effect": "allow"}
  ]
}
```

Inside a sandbox bound to `github-git`, clone via the gateway proxy URL with `X-Buddy-Connector-Token`:

```bash
git -c http.extraHeader="X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN" \
  clone "$BUDDY_BROKER_URL/git/github-git/acme/app.git"
```

## Connector Catalog, Plugin Bundles, and Tool Discovery

Platform admins manage secret-free connector templates under `/api/v1/admin/connector-catalog`, and any authenticated user can browse enabled templates under `/api/v1/connector-catalog`:

- `GET /api/v1/connector-catalog` (optional `?category=` filter) and `GET /api/v1/connector-catalog/{slug}`.
- `POST /api/v1/admin/connector-catalog`, `PATCH /api/v1/admin/connector-catalog/{slug}`, and `DELETE /api/v1/admin/connector-catalog/{slug}`. Deleting a template leaves existing connectors running (`catalog_slug` is set to `NULL`).
- `POST /api/v1/admin/connector-catalog/import` imports a declarative Git plugin bundle (`plugin.json`, optional `mcp.json`, and `skills/*/SKILL.md`). It also recognizes standard fallback manifest paths (`.plugin/plugin.json`, `.claude-plugin/plugin.json`, `.cursor-plugin/plugin.json`, `.antigravity-plugin/plugin.json`, `.codex-plugin/plugin.json`, `.kimi-plugin/plugin.json`) and MCP config paths (`mcp.json`, `.mcp.json`, `mcp_config.json`) in priority order. Pass either a full lowercase 40-character `commitSha` or a `ref` that `buddy-api` resolves to an immutable SHA before downloading the tarball. Executable hooks (`hooks/**`), `.git/**`, and `node_modules/**` are skipped; stdio MCP entries (`command`/`args`) are rejected; hardcoded secret header values are stripped.
- Catalog entries and connectors support optional `iconKey` (1-64 lowercase alphanumeric, dash, or underscore characters) and HTTPS-only `iconUrl` fields (rejecting `http://`, `data:`, `javascript:`, userinfo, control characters, whitespace, backslashes, quotes, and angle brackets). Connectors created with `catalogSlug` inherit `iconKey` and `iconUrl` from the template when omitted.
- Set `CONNECTORS_REQUIRE_CATALOG=true` (default `false`) to restrict namespaces to enabled catalog templates. When enabled, `POST /api/v1/connectors` requires an enabled `catalogSlug` and derives or enforces `kind`, `upstreamUrl`, and credential `authType` from the template; `PATCH /api/v1/connectors/{slug}` forbids changing `upstreamUrl`, `kind`, or `catalogSlug`.
- `POST /api/v1/admin/connector-catalog/{slug}/sync` checks for a newer commit SHA using conditional `ETag` requests and refreshes the cached archive only when the SHA changes.
- `POST /api/v1/connectors/{slug}/discover-tools` (namespace `owner` or `admin` only, `kind: "mcp"`) runs an ephemeral `initialize`, `tools/list`, and `DELETE` sequence using the connector's decrypted credential. It returns each tool's full `description`, `inputSchema`, untrusted annotations as UI labels only, and a SHA-256 `schemaDigest`. Discovery never modifies `allowedTools`.

When fetching plugin archives, `buddy-api` enforces HTTPS on port 443, `BUDDY_PLUGIN_ALLOWED_HOSTS` (default `api.github.com,github.com,codeload.github.com,gitlab.com`), IP pinning on every redirect hop (max 3 redirects, 30s timeout), and strict tarball extraction limits (`16 MiB` compressed, `64 MiB` uncompressed, `1 MiB` per file, `512` files, depth `8`, no symlinks/hardlinks/devices/setuid). Verified archives are stored on disk under `BUDDY_PLUGIN_CACHE_DIR`.

## Scoped Skills and Harness Sync

Skills default to `defaultForNamespace: false` (no backfill for existing rows). On every task execution and warm-thread turn, `buddy-api` delivers the deduplicated union of enabled skills matching:

1. Explicit bindings in `agent_skills` (`GET/PUT/DELETE /api/v1/agents/{id}/skills[/{skillId}]`).
2. Skills whose `connectorSlug` matches a connector bound to the current run.
3. Opt-in namespace defaults (`defaultForNamespace: true`).

Precedence for name collisions is explicit `agent_skills` > `connectorSlug` > `defaultForNamespace`. Skills are staged into `/run/buddy/skills/buddy-<name>/SKILL.md` (with `manifest.json` keeping the unprefixed `name`), and `BUDDY_SKILLS_TARGET_DIR` is set to `/workspace/.claude/skills` for Claude Code and `/workspace/.agents/skills` for Codex, OpenCode, Gemini, Grok, Cursor, Cline, and Hermes so `buddy-runner` replaces only `buddy-*` entries on each turn.

## Current Limitations

- **No GraphQL operation filtering**: HTTP policy rules match on HTTP method and path pattern only. For GraphQL connectors such as Linear (`/graphql`), the gateway cannot distinguish queries from mutations inside the request body.
- **Fail-closed audit writes (`503 Service Unavailable`)**: `buddy-connector-gateway` persists each audit event before returning the response. If the database audit write fails, the gateway fails closed with HTTP `503` instead of returning the upstream response or proceeding silently.
- **`BytesOut` is always `0`**: Because the fail-closed audit record is written before the upstream response body is streamed to the caller, the `bytesOut` audit field is recorded as `0`.

## Internal Platform MCP (v1 Read-Only)

`buddy-api` hosts a separate internal JSON-RPC 2.0 MCP endpoint on `:8082` (`POST /mcp`) configured with `--platform-mcp-addr` / `PLATFORM_MCP_ADDR` and `PLATFORM_MCP_URL` (default `http://buddy-api.buddy-sandboxes-system.svc:8082/mcp`). Setting `PLATFORM_MCP_ADDR` to empty disables the listener.

- **Listener isolation:** `:8082` serves only `POST /mcp` outside `/api/v1`, `AuthMiddleware`, and `SessionRoutePolicy`. All other paths return `404`; non-POST methods return `405`.
- **Network restriction:** Kubernetes NetworkPolicy allows TCP `:8082` ingress on `buddy-api` only from tenant pods labeled `sandboxes.buddy.io/api-broker: "true"`. Tenant sandboxes with `spec.network.allowAPIBroker: true` allow egress to `buddy-api:8082`.
- **Token separation:** Executions receive a dedicated `bmcp_` token in `BUDDY_PLATFORM_MCP_TOKEN` sent via `X-Buddy-Platform-MCP-Token`. Only the SHA-256 hash is stored in `platform_mcp_capabilities` (`055_platform_mcp.sql`). User, session, CLI, and `BUDDY_BROKER_TOKEN` credentials are rejected with `401` on `:8082`; `bmcp_` tokens are rejected with `401` on `:8080`.
- **Lifecycle:** Capabilities are issued in `pending` state before launch, activated with `sandbox_uid` once the sandbox UID is known, and revoked on release across dedicated, warm thread, and pool scratch runners as well as budget cleanup, orphan reaping, execution sweeps, and sandbox invalidation.
- **Read-only tools:** v1 exposes `list_connectors`, `describe_connector`, and `list_schedules`. Outputs omit secrets, credential IDs, upstream URLs, and schedule prompts. Audit events are recorded in append-only `platform_mcp_audit_events`; audit write failures fail closed with HTTP `503`.
- **Startup index:** Bound connectors are rendered as a sanitized `## Bound Connectors` Markdown section (capped at 4 KiB) appended to `plan.SystemPromptText` after `agents.PlanWithExecution` so `SessionFingerprint` remains invariant for warm threads. The same summary list is written to `/run/buddy/connectors.json`.

## OAuth 2.1 + PKCE for Remote MCP Connectors

Remote MCP connectors can authenticate with `authType: "oauth2"`. Secrets are never returned in API responses; credential metadata exposes only read-only `oauthStatus` (`pending`, `connected`, `expired`, `disconnected`), `oauthExpiresAt`, and `oauthScope`.

### Endpoints

- `POST /api/v1/connectors/{slug}/oauth/start` (namespace `owner` or `admin`): runs RFC 9728 protected resource metadata discovery (path-aware then origin root), RFC 8414 authorization server metadata discovery requiring `S256` in `code_challenge_methods_supported`, and optional RFC 7591 dynamic client registration when no `clientId` is supplied. Stores SHA-256(`state`) and AAD-encrypted `code_verifier` with a 10-minute TTL in `connector_oauth_states`, initializes `connector_oauth_tokens` to `pending` if absent, and returns `{ authorizationUrl, state, expiresAt }` with `Cache-Control: no-store`.
- `GET /api/v1/connectors/oauth/callback` (unauthenticated, outside `SessionRoutePolicy`): sets `Cache-Control: no-store` and `Referrer-Policy: no-referrer`, atomically consumes the single-use unexpired `state`, never reads `namespace`, `credential_id`, or `redirect_uri` from query parameters, exchanges the authorization code over SSRF-pinned HTTPS, stores encrypted tokens, and redirects `302` strictly to `OAUTH_UI_REDIRECT_URL` plus a validated relative `returnTo` path (must start with `/`, not `//`, and contain no `\`).
- `POST /api/v1/connector-credentials/{id}/oauth/disconnect` (namespace `owner` or `admin`): wipes all encrypted token ciphertexts and sets `status: "disconnected"`.

### Configuration

- `OAUTH_CALLBACK_URL`: public callback URL pointing to `GET /api/v1/connectors/oauth/callback`.
- `OAUTH_UI_REDIRECT_URL`: fallback base UI URL used for post-callback `302` redirects.
- `OAUTH_UI_REDIRECT_ALLOWLIST`: optional comma-separated HTTP(S) origins (exact or single-wildcard host, defaults to `BUDDY_WS_ALLOWED_ORIGINS`) permitted to receive post-callback `302` redirects based on the `/oauth/start` request's `Origin` header.

### Multi-Replica Token Refresh

Every outbound request uses `Store.ResolveSecret`:

1. **Fast path (no lock):** if `status == "connected"` and `expires_at > now() + 60s`, decrypt and return `access_token`.
2. **Refresh path:** begin a 15-second PostgreSQL transaction with `SELECT ... FROM connector_oauth_tokens WHERE namespace=$1 AND credential_id=$2 FOR UPDATE`. Re-check expiry after acquiring the lock so only one replica refreshes when tokens expire concurrently.
3. On `200 OK`, encrypt and store the new `access_token` and rotated `refresh_token` (preserving the prior refresh token if omitted), update `expires_at` and `last_refreshed_at`, and commit.
4. On `400`/`401` (such as `invalid_grant`), wipe encrypted token ciphertexts, set `status = "expired"` and `refresh_error = "refresh_rejected"`, commit, and return unauthorized.
5. On `5xx`, timeout, or network failure, roll back so the existing refresh token is preserved.

All discovery, dynamic client registration, code exchange, and refresh requests enforce `ValidateUpstreamURL` (HTTPS port 443, public FQDN), pinned DNS dialing (`egressgateway.DialPinnedIP`), TLS 1.2+, HTTP/2 disabled, no redirects (`http.ErrUseLastResponse`), bounded timeouts, and a 64 KiB response body cap.
