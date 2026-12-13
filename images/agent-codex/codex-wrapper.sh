#!/usr/bin/env bash
set -euo pipefail

# 1. Seed home directory dotfiles if masked by emptyDir mount
if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

# 2. Configure Codex directory and broker config
mkdir -p "$HOME/.codex"
if [ "${BUDDY_PROVIDER_MODE:-}" = "broker" ]; then
    config_path="${BUDDY_CODEX_CONFIG_PATH:-/etc/buddy/codex/config.toml}"
    if [ -f "$config_path" ]; then
        cp "$config_path" "$HOME/.codex/config.toml"
        if [ -n "${OPENAI_MODEL:-}" ]; then
            safe_model=$(printf '%s\n' "$OPENAI_MODEL" | sed 's/[\/&]/\\&/g')
            sed -i "s/^model = .*/model = \"${safe_model}\"/" "$HOME/.codex/config.toml"
        fi
        if [ -n "${OPENAI_BASE_URL:-}" ]; then
            safe_base_url=$(printf '%s\n' "$OPENAI_BASE_URL" | sed 's/[\/&]/\\&/g')
            sed -i "s/^base_url = .*/base_url = \"${safe_base_url}\"/" "$HOME/.codex/config.toml"
        fi
    fi
fi

# 3. Chain execution under Tini for process group forwarding and reaping
if [ -n "${BUDDY_CODEX_SKIP_EXEC:-}" ]; then
    exit 0
fi
if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi
exec /usr/bin/tini -g -s -- /opt/codex/node_modules/.bin/codex "$@"
