#!/usr/bin/env bash
set -euo pipefail

if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ] && [ -x /opt/buddy/bin/buddy-runner ]; then
    /opt/buddy/bin/buddy-runner bootstrap --harness codex
fi

if [ -n "${BUDDY_CODEX_SKIP_EXEC:-}" ]; then
    exit 0
fi
if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi
exec /usr/bin/tini -g -s -- /opt/codex/node_modules/.bin/codex "$@"
