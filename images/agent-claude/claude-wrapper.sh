#!/usr/bin/env bash
set -euo pipefail

if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi

# Mirror of harness.json staticEnv for interactive PTY runs, which do not go
# through buddy-runner's manifest.ApplyEnv. Keep in sync (enforced by test).
if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ]; then
    export CLAUDE_CODE_DISABLE_BACKGROUND_TASKS="${CLAUDE_CODE_DISABLE_BACKGROUND_TASKS:-1}"
    export CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND="${CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND:-1}"
fi

RUNNER_BIN="${BUDDY_RUNNER_BIN:-/opt/buddy/bin/buddy-runner}"
if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ] && [ -x "$RUNNER_BIN" ]; then
    "$RUNNER_BIN" bootstrap --harness claude
fi

exec /usr/bin/tini -g -s -- /opt/claude/node_modules/.bin/claude "$@"
