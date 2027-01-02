# Harness Contract

Every agent image under `images/agent-<name>/` implements the same container contract so `buddy-runner` can schedule and manage harnesses without duplicating per-harness logic.

## 1. Static Manifest (`/etc/buddy/harness.json`)

Each image ships `/etc/buddy/harness.json` matching `cmd/buddy-runner/contract.Manifest` (`schemaVersion: 1`):

```json
{
  "schemaVersion": 1,
  "name": "hermes",
  "protocol": "acp",
  "acpVersion": 1,
  "entrypoint": "/usr/local/bin/buddy-harness",
  "args": ["acp"],
  "staticEnv": {
    "HERMES_DISABLE_LAZY_INSTALLS": "1"
  },
  "envAlias": {
    "CUSTOM_BASE_URL": "OPENAI_BASE_URL",
    "CUSTOM_API_KEY": "OPENAI_API_KEY"
  },
  "capabilities": {
    "mcp": true,
    "skillsDir": "/home/sandbox/.hermes/skills"
  }
}
```

Required fields:

- `schemaVersion`: must be `1`.
- `name`: lowercase harness identifier.
- `protocol`: `"acp"` or `"native"`.
- `entrypoint`: executable invoked by `buddy-runner`.
- `capabilities`: `mcp` (boolean) and `skillsDir` (target path inside the container where `/run/buddy/skills` is synced).

Optional fields:

- `acpVersion`: protocol version for `"acp"` images (currently `1`).
- `args`: arguments passed to `entrypoint` (for `"acp"`, avoids duplicating `"acp"`).
- `staticEnv`: default environment variables applied by `manifest.ApplyEnv` when not already set.
- `envAlias`: copies existing env var values into harness-specific alias names when unset.

All manifests are validated automatically by `TestImageManifestsValidate`.

## 2. Bootstrap & Wrapper Scripts

- `/usr/local/bin/buddy-harness` is the execution entrypoint invoked by `buddy-runner`.
- `buddy-runner bootstrap --harness <name>` renders harness-native config files from runtime environment variables (never embedding raw secrets in argv or durable config files).
- Interactive PTY runs do not go through `manifest.ApplyEnv`. Any `staticEnv` or `envAlias` entry declared in `harness.json` must be mirrored in `images/agent-<name>/<name>-wrapper.sh` under `if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ]`. Drift is rejected by `TestWrapperStaticEnvParity`.

## 3. Protocol Dispatch

- **`protocol: "acp"`**: uses the shared ACP driver (`cmd/buddy-runner/drivers/acp/`). Adding a new ACP harness requires only the image, `harness.json`, and bootstrap logic.
- **`protocol: "native"`**: used only when an upstream CLI does not yet ship a stable ACP server (currently `claude` and `codex`). Requires an event translator under `cmd/buddy-runner/drivers/<name>/`.

## 4. Turn Lifecycle & Credential Invariants

Buddy mints short-lived, per-execution credentials for the LLM proxy and Platform MCP and revokes them when the turn finishes:

- **Process cleanup**: every driver runs inside its own process group (`drivers.StartProcessGroup`) and kills the group on cancel and after `Wait()`.
- **Turn-scoped subagents**: subagents are allowed and encouraged, but must finish within the parent turn before credentials are revoked.
  - Hermes: `delegation.gateway_mode: inline` and `auxiliary.background_review.enabled: false` in `images/agent-hermes/config.yaml`.
  - Claude Code: `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` and `CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND=1` in `images/agent-claude/harness.json` (mirrored in `claude-wrapper.sh`).
- **No raw secrets on disk or argv**: credentials stay in process env vars and are referenced by env var name (`env_http_headers`, `{env:...}`).

## 5. Adding a New Harness

1. Create `images/agent-<name>/Dockerfile`, `harness.json`, `buddy-harness`, and `<name>-wrapper.sh`.
2. Add config rendering in `cmd/buddy-runner/bootstrap/` (or inside the image's `buddy-harness`).
3. If the harness does not speak ACP, add a driver under `cmd/buddy-runner/drivers/<name>/` and set `"protocol": "native"`.
4. Run `go test -race ./cmd/buddy-runner/...` and verify `TestImageManifestsValidate` and `TestWrapperStaticEnvParity` pass.
5. Add the image to `.github/workflows/agent-images.yml` (and the `acp-smoke` matrix if `protocol: "acp"`).
