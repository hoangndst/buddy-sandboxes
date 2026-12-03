#!/usr/bin/env bash
set -euo pipefail

TASK_FILE="${BUDDY_TASK_FILE:-/run/buddy/task.json}"
if [ ! -f "$TASK_FILE" ]; then
    echo "Task specification file not found: $TASK_FILE" >&2
    exit 1
fi

PROMPT_FILE="${BUDDY_PROMPT_FILE:-/run/buddy/prompt.txt}"
if [ -f "$PROMPT_FILE" ]; then
    PROMPT=$(cat "$PROMPT_FILE")
else
    PROMPT=$(jq -r '.prompt // empty' "$TASK_FILE")
fi

if [ -z "$PROMPT" ]; then
    echo "Empty prompt in task specification: $TASK_FILE" >&2
    exit 1
fi

SYS_PROMPT_FILE="${BUDDY_SYSTEM_PROMPT_FILE:-/run/buddy/system-prompt.txt}"
if [ -f "$SYS_PROMPT_FILE" ]; then
    SYSTEM_PROMPT=$(cat "$SYS_PROMPT_FILE")
else
    SYSTEM_PROMPT=$(jq -r '.system_prompt // empty' "$TASK_FILE")
fi

MODEL=$(jq -r '.model // empty' "$TASK_FILE")
PROVIDER=$(jq -r '.provider // empty' "$TASK_FILE")
MAX_STEPS="${BUDDY_MAX_STEPS:-$(jq -r '.max_steps // empty' "$TASK_FILE")}"

HERMES_DIR="${HERMES_HOME:-$HOME/.hermes}"
mkdir -p "$HERMES_DIR"

if [ -f "$SYS_PROMPT_FILE" ]; then
    cp "$SYS_PROMPT_FILE" "$HERMES_DIR/SOUL.md"
elif [ -n "$SYSTEM_PROMPT" ]; then
    printf '%s\n' "$SYSTEM_PROMPT" > "$HERMES_DIR/SOUL.md"
fi

HERMES_PROVIDER="$PROVIDER"
if [ "$PROVIDER" = "anthropic" ] || { [ -z "$PROVIDER" ] && [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ]; }; then
    HERMES_PROVIDER="anthropic"
    if [ -n "${ANTHROPIC_BASE_URL:-}" ]; then
        /usr/local/bin/hermes config set model.provider anthropic >/dev/null
        /usr/local/bin/hermes config set model.base_url "$ANTHROPIC_BASE_URL" >/dev/null
    fi
elif [ -n "${OPENAI_BASE_URL:-}" ]; then
    export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
    if [ -z "$HERMES_PROVIDER" ] || [ "$HERMES_PROVIDER" = "openai" ]; then
        HERMES_PROVIDER="custom"
    fi
    /usr/local/bin/hermes config set model.provider "$HERMES_PROVIDER" >/dev/null
    /usr/local/bin/hermes config set model.base_url "$OPENAI_BASE_URL" >/dev/null
    if [ -n "${OPENAI_API_KEY:-}" ]; then
        export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
        /usr/local/bin/hermes config set model.api_key "$OPENAI_API_KEY" >/dev/null
    fi
fi

HERMES_ARGS=(chat --yolo --quiet --source tool)
if [ -n "$HERMES_PROVIDER" ]; then
    HERMES_ARGS+=(--provider "$HERMES_PROVIDER")
fi
if [ -n "$MODEL" ]; then
    HERMES_ARGS+=(--model "$MODEL")
fi
if [ -n "$MAX_STEPS" ] && [ "$MAX_STEPS" -gt 0 ] 2>/dev/null; then
    HERMES_ARGS+=(--max-turns "$MAX_STEPS")
fi
HERMES_ARGS+=(-q "$PROMPT")

exec /usr/local/bin/hermes "${HERMES_ARGS[@]}"
