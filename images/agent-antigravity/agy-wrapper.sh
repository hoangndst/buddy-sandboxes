#!/bin/sh
set -eu

# Headless Linux containers have no desktop OS keyring; rely on persisted $HOME
# on the v2 workspace PVC or Google Cloud ADC (AGY_ADC_AUTH=true).
if [ -x /opt/buddy/bin/buddy-runner ] && [ -d /run/buddy/skills ]; then
    /opt/buddy/bin/buddy-runner sync-skills \
        --source /run/buddy/skills \
        --target "${HOME:-/home/sandbox}/.agents/skills" >/dev/null 2>&1 || true
fi

if [ -x /opt/antigravity/bin/agy ]; then
    exec /opt/antigravity/bin/agy "$@"
fi

if [ -x "${HOME:-/home/sandbox}/.local/bin/agy" ]; then
    exec "${HOME:-/home/sandbox}/.local/bin/agy" "$@"
fi

echo "antigravity CLI binary not installed (/opt/antigravity/bin/agy)" >&2
exit 127
