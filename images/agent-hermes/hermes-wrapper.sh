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

# 3. Resolve provider env for this execution
export HERMES_DISABLE_LAZY_INSTALLS="${HERMES_DISABLE_LAZY_INSTALLS:-1}"
HERMES_DIR="${HERMES_HOME:-$HOME/.hermes}"
HERMES_DEFAULTS_PATH="${BUDDY_HERMES_CONFIG_PATH:-/etc/buddy/hermes/config.yaml}"
HERMES_PROVIDER_VAL="${HERMES_PROVIDER:-}"
HERMES_BASE_URL_VAL=""
HERMES_MODEL_VAL=""

if [ "$HERMES_PROVIDER_VAL" = "anthropic" ] || { [ -z "$HERMES_PROVIDER_VAL" ] && [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ]; }; then
    HERMES_PROVIDER_VAL="anthropic"
    HERMES_BASE_URL_VAL="${ANTHROPIC_BASE_URL:-}"
    HERMES_MODEL_VAL="${ANTHROPIC_MODEL:-}"
elif [ -n "${OPENAI_BASE_URL:-}" ]; then
    export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
    if [ -n "${OPENAI_API_KEY:-}" ]; then
        export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
    fi
    if [ -z "$HERMES_PROVIDER_VAL" ] || [ "$HERMES_PROVIDER_VAL" = "openai" ]; then
        HERMES_PROVIDER_VAL="custom"
    fi
    HERMES_BASE_URL_VAL="$OPENAI_BASE_URL"
    HERMES_MODEL_VAL="${OPENAI_MODEL:-}"
fi

# 4. Merge /etc/buddy/hermes/config.yaml defaults and runtime provider overrides
# into $HERMES_DIR/config.yaml without wiping existing user settings on the PVC.
if [ -f "$HERMES_DEFAULTS_PATH" ] || [ -n "$HERMES_BASE_URL_VAL" ]; then
    mkdir -p "$HERMES_DIR"
    HERMES_CFG_PATH="$HERMES_DIR/config.yaml" \
    HERMES_DEFAULTS_PATH="$HERMES_DEFAULTS_PATH" \
    HERMES_CFG_PROVIDER="$HERMES_PROVIDER_VAL" \
    HERMES_CFG_BASE_URL="$HERMES_BASE_URL_VAL" \
    HERMES_CFG_MODEL="$HERMES_MODEL_VAL" \
    /opt/hermes/venv/bin/python -c '
import os, yaml

def load_yaml_dict(path):
    if not path or not os.path.exists(path):
        return {}
    with open(path, "r", encoding="utf-8") as f:
        loaded = yaml.safe_load(f)
    return loaded if isinstance(loaded, dict) else {}

def apply_defaults(target, defaults):
    for key, val in defaults.items():
        if isinstance(val, dict):
            cur = target.get(key)
            if not isinstance(cur, dict):
                cur = {}
                target[key] = cur
            apply_defaults(cur, val)
        elif isinstance(val, list):
            cur = target.get(key)
            if not isinstance(cur, list):
                target[key] = list(val)
            else:
                for item in val:
                    if item not in cur:
                        cur.append(item)
        else:
            target[key] = val

cfg_path = os.environ["HERMES_CFG_PATH"]
defaults = load_yaml_dict(os.environ.get("HERMES_DEFAULTS_PATH"))
data = load_yaml_dict(cfg_path)
if defaults:
    apply_defaults(data, defaults)

if os.environ.get("HERMES_CFG_BASE_URL"):
    model = data.setdefault("model", {})
    if not isinstance(model, dict):
        model = {}
        data["model"] = model
    if os.environ.get("HERMES_CFG_PROVIDER"):
        model["provider"] = os.environ["HERMES_CFG_PROVIDER"]
    model["base_url"] = os.environ["HERMES_CFG_BASE_URL"]
    # Keep rotating per-execution API keys out of config.yaml; Hermes 1.1.2
    # refuses session/load when model.api_key changes on disk.
    model.pop("api_key", None)
    if os.environ.get("HERMES_CFG_MODEL"):
        model["default"] = os.environ["HERMES_CFG_MODEL"]

with open(cfg_path, "w", encoding="utf-8") as f:
    yaml.safe_dump(data, f, default_flow_style=False, sort_keys=False)
'
fi

# 5. Stop any detached gateway daemon from a prior turn so it picks up the
# rotated per-execution provider API key from the environment.
if [ -n "$HERMES_BASE_URL_VAL" ]; then
    pkill -TERM -f "hermes_cli\.main.*gateway run" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        pgrep -f "hermes_cli\.main.*gateway run" >/dev/null 2>&1 || break
        sleep 0.2
    done
    pkill -KILL -f "hermes_cli\.main.*gateway run" 2>/dev/null || true
fi

exec /usr/bin/tini -g -s -- /opt/hermes/venv/bin/hermes "$@"
