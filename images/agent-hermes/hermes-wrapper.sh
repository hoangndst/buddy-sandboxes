#!/usr/bin/env bash
set -euo pipefail

# 1. Seed home directory dotfiles if masked by emptyDir mount
if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

# 2. Chain execution under Tini for process group forwarding and reaping
if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi

# 3. Bootstrap Hermes provider config in a single pass for interactive and task executions
export HERMES_DISABLE_LAZY_INSTALLS="${HERMES_DISABLE_LAZY_INSTALLS:-1}"
HERMES_DIR="${HERMES_HOME:-$HOME/.hermes}"
HERMES_PROVIDER_VAL="${HERMES_PROVIDER:-}"
HERMES_BASE_URL_VAL=""
HERMES_API_KEY_VAL=""
HERMES_MODEL_VAL=""

if [ "$HERMES_PROVIDER_VAL" = "anthropic" ] || { [ -z "$HERMES_PROVIDER_VAL" ] && [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ]; }; then
    HERMES_PROVIDER_VAL="anthropic"
    HERMES_BASE_URL_VAL="${ANTHROPIC_BASE_URL:-}"
    HERMES_MODEL_VAL="${ANTHROPIC_MODEL:-}"
elif [ -n "${OPENAI_BASE_URL:-}" ]; then
    export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
    if [ -n "${OPENAI_API_KEY:-}" ]; then
        export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
        HERMES_API_KEY_VAL="$OPENAI_API_KEY"
    fi
    if [ -z "$HERMES_PROVIDER_VAL" ] || [ "$HERMES_PROVIDER_VAL" = "openai" ]; then
        HERMES_PROVIDER_VAL="custom"
    fi
    HERMES_BASE_URL_VAL="$OPENAI_BASE_URL"
    HERMES_MODEL_VAL="${OPENAI_MODEL:-}"
fi

if [ -n "$HERMES_BASE_URL_VAL" ]; then
    mkdir -p "$HERMES_DIR"
    HERMES_CFG_PATH="$HERMES_DIR/config.yaml" \
    HERMES_CFG_PROVIDER="$HERMES_PROVIDER_VAL" \
    HERMES_CFG_BASE_URL="$HERMES_BASE_URL_VAL" \
    HERMES_CFG_API_KEY="$HERMES_API_KEY_VAL" \
    HERMES_CFG_MODEL="$HERMES_MODEL_VAL" \
    /opt/hermes/venv/bin/python -c '
import os, yaml
path = os.environ["HERMES_CFG_PATH"]
data = {}
if os.path.exists(path):
    with open(path, "r", encoding="utf-8") as f:
        loaded = yaml.safe_load(f)
        if isinstance(loaded, dict):
            data = loaded
model = data.setdefault("model", {})
if not isinstance(model, dict):
    model = {}
    data["model"] = model
if os.environ.get("HERMES_CFG_PROVIDER"):
    model["provider"] = os.environ["HERMES_CFG_PROVIDER"]
if os.environ.get("HERMES_CFG_BASE_URL"):
    model["base_url"] = os.environ["HERMES_CFG_BASE_URL"]
# Do not persist rotating per-execution API keys in config.yaml; Hermes 1.1.2
# refuses session/load when model.api_key changes on disk. CUSTOM_API_KEY is
# exported above for the current process environment.
model.pop("api_key", None)
if os.environ.get("HERMES_CFG_MODEL"):
    model["default"] = os.environ["HERMES_CFG_MODEL"]
approvals = data.setdefault("approvals", {})
if not isinstance(approvals, dict):
    approvals = {}
    data["approvals"] = approvals
approvals.setdefault("mode", "smart")
# Buddy manages connector OAuth and policy outside the sandbox via buddy-platform MCP.
agent = data.setdefault("agent", {})
if not isinstance(agent, dict):
    agent = {}
    data["agent"] = agent
disabled = agent.setdefault("disabled_toolsets", [])
if isinstance(disabled, list) and "connections" not in disabled:
    disabled.append("connections")
with open(path, "w", encoding="utf-8") as f:
    yaml.safe_dump(data, f, default_flow_style=False, sort_keys=False)
'
    # Stop any detached gateway daemon from a prior turn so it picks up the
    # rotated per-execution provider API key and base URL from config.yaml.
    pkill -TERM -f "hermes_cli\.main.*gateway run" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        pgrep -f "hermes_cli\.main.*gateway run" >/dev/null 2>&1 || break
        sleep 0.2
    done
    pkill -KILL -f "hermes_cli\.main.*gateway run" 2>/dev/null || true
fi

exec /usr/bin/tini -g -s -- /opt/hermes/venv/bin/hermes "$@"
