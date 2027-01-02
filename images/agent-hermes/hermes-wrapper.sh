#!/usr/bin/env bash
set -euo pipefail

# Seed home directory dotfiles if masked by emptyDir mount
if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi

# Mirror of harness.json staticEnv/envAlias for interactive PTY runs, which do not
# go through buddy-runner's manifest.ApplyEnv. Keep in sync (enforced by test).
if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ]; then
    export HERMES_DISABLE_LAZY_INSTALLS="${HERMES_DISABLE_LAZY_INSTALLS:-1}"
    if [ -n "${OPENAI_BASE_URL:-}" ]; then
        export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
        if [ -n "${OPENAI_API_KEY:-}" ]; then
            export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
        fi
    fi
fi

RUNNER_BIN="${BUDDY_RUNNER_BIN:-/opt/buddy/bin/buddy-runner}"
if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ] && [ -x "$RUNNER_BIN" ]; then
    "$RUNNER_BIN" bootstrap --harness hermes
fi

exec /usr/bin/tini -g -s -- /opt/hermes/venv/bin/hermes "$@"
