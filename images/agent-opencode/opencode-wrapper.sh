#!/usr/bin/env bash
set -euo pipefail

if [ ! -f /home/sandbox/.bashrc ] && [ -d /etc/skel ]; then
    cp -rn /etc/skel/. /home/sandbox/ 2>/dev/null || true
fi

if [ "$#" -gt 0 ] && [ "$1" = "sleep" ]; then
    exec /usr/bin/tini -g -s -- "$@"
fi

# Normalize --model prefix for brokered OpenAI/Anthropic routes.
NORMALIZED_ARGS=()
EXPECT_MODEL=0
normalize_model_arg() {
    local raw="$1"
    NORMALIZED_MODEL="$raw"
    if [ -n "${OPENAI_BASE_URL:-}" ] && { [ -z "${ANTHROPIC_BASE_URL:-}" ] || [[ "$raw" != anthropic/* ]]; }; then
        local stripped="${raw#openai/}"
        stripped="${stripped#buddy-openai/}"
        NORMALIZED_MODEL="buddy-openai/${stripped}"
    elif [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ] && [[ "$raw" != anthropic/* ]]; then
        NORMALIZED_MODEL="anthropic/${raw}"
    fi
}
for arg in "$@"; do
    if [ "$EXPECT_MODEL" -eq 1 ]; then
        normalize_model_arg "$arg"
        NORMALIZED_ARGS+=("$NORMALIZED_MODEL")
        EXPECT_MODEL=0
    elif [ "$arg" = "--model" ] || [ "$arg" = "-m" ]; then
        NORMALIZED_ARGS+=("$arg")
        EXPECT_MODEL=1
    elif [[ "$arg" == --model=* ]]; then
        normalize_model_arg "${arg#--model=}"
        NORMALIZED_ARGS+=("--model=${NORMALIZED_MODEL}")
    else
        NORMALIZED_ARGS+=("$arg")
    fi
done

RUNNER_BIN="${BUDDY_RUNNER_BIN:-/opt/buddy/bin/buddy-runner}"
if [ "${BUDDY_HARNESS_BOOTSTRAPPED:-}" != "1" ] && [ -x "$RUNNER_BIN" ]; then
    "$RUNNER_BIN" bootstrap --harness opencode
fi

exec /usr/bin/tini -g -s -- /opt/opencode/node_modules/.bin/opencode "${NORMALIZED_ARGS[@]}"
