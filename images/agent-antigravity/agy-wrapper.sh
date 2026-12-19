#!/bin/sh
set -eu

# Headless Linux containers have no desktop OS keyring; rely on persisted $HOME
# on the v2 workspace PVC or supported API key / headless environment auth.
if [ -x /opt/buddy/bin/buddy-runner ] && [ -d /run/buddy/skills ]; then
    /opt/buddy/bin/buddy-runner sync-skills \
        --source /run/buddy/skills \
        --target "${HOME:-/home/sandbox}/.agents/skills" >/dev/null 2>&1 || true
fi

if [ -x /opt/antigravity/bin/agy ]; then
    exec /opt/antigravity/bin/agy "$@"
fi

if command -v agy-real >/dev/null 2>&1; then
    exec agy-real "$@"
fi

echo "antigravity CLI binary not installed in image (/opt/antigravity/bin/agy)" >&2
exit 127
