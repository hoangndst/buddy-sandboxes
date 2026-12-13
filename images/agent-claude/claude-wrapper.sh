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

# 3. Ensure Claude Code skips interactive first-run onboarding
CLAUDE_STATE_FILE="${HOME}/.claude.json"
if [ -f "$CLAUDE_STATE_FILE" ]; then
    jq '.hasCompletedOnboarding = true' "$CLAUDE_STATE_FILE" > "${CLAUDE_STATE_FILE}.tmp" && mv "${CLAUDE_STATE_FILE}.tmp" "$CLAUDE_STATE_FILE"
else
    printf '{"hasCompletedOnboarding":true}\n' > "$CLAUDE_STATE_FILE"
fi

exec /usr/bin/tini -g -s -- /opt/claude/node_modules/.bin/claude "$@"
