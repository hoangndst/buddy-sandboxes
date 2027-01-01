#!/usr/bin/env bash
set -euo pipefail

# Seed home directory dotfiles if masked by emptyDir mount
if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi

export HERMES_DISABLE_LAZY_INSTALLS="${HERMES_DISABLE_LAZY_INSTALLS:-1}"
if [ -n "${OPENAI_BASE_URL:-}" ]; then
    export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
    if [ -n "${OPENAI_API_KEY:-}" ]; then
        export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
    fi
fi

if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ] && [ -x /opt/buddy/bin/buddy-runner ]; then
    /opt/buddy/bin/buddy-runner bootstrap --harness hermes
fi

exec /usr/bin/tini -g -s -- /opt/hermes/venv/bin/hermes "$@"
