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
/opt/buddy/bin/buddy-runner sync-skills --target "$HERMES_DIR/skills"

if [ -f "$SYS_PROMPT_FILE" ]; then
    cp "$SYS_PROMPT_FILE" "$HERMES_DIR/SOUL.md"
elif [ -n "$SYSTEM_PROMPT" ]; then
    printf '%s\n' "$SYSTEM_PROMPT" > "$HERMES_DIR/SOUL.md"
fi

HERMES_PROVIDER="$PROVIDER"
if [ "$PROVIDER" = "anthropic" ] || { [ -z "$PROVIDER" ] && [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ]; }; then
    HERMES_PROVIDER="anthropic"
elif [ -n "${OPENAI_BASE_URL:-}" ]; then
    export CUSTOM_BASE_URL="${CUSTOM_BASE_URL:-$OPENAI_BASE_URL}"
    if [ -z "$HERMES_PROVIDER" ] || [ "$HERMES_PROVIDER" = "openai" ]; then
        HERMES_PROVIDER="custom"
    fi
    if [ -n "${OPENAI_API_KEY:-}" ]; then
        export CUSTOM_API_KEY="${CUSTOM_API_KEY:-$OPENAI_API_KEY}"
    fi
fi
export HERMES_PROVIDER

HERMES_ARGS=(chat --yolo --source tool)
EVENT_FORMAT=$(jq -r '.event_format // empty' "$TASK_FILE")
if [ "$EVENT_FORMAT" = jsonl ]; then
    HERMES_ARGS+=(--format stream-json)
else
    HERMES_ARGS+=(--quiet)
fi
SESSION_ID=$(jq -r '.session_id // empty' "$TASK_FILE")
SESSION_ID="${SESSION_ID:-${BUDDY_RESUME:-}}"
if [ -n "$HERMES_PROVIDER" ]; then
    HERMES_ARGS+=(--provider "$HERMES_PROVIDER")
fi
if [ -n "$MODEL" ]; then
    HERMES_ARGS+=(--model "$MODEL")
fi
if [ -n "$MAX_STEPS" ] && [ "$MAX_STEPS" -gt 0 ] 2>/dev/null; then
    HERMES_ARGS+=(--max-turns "$MAX_STEPS")
fi
run_hermes() {
    if [ "$EVENT_FORMAT" = jsonl ]; then
        /usr/local/bin/hermes "${HERMES_ARGS[@]}" "$@" | /opt/hermes/venv/bin/python /etc/buddy/agent/stream_adapter.py
        local statuses=("${PIPESTATUS[@]}")
        if [ "${statuses[0]}" -ne 0 ]; then return "${statuses[0]}"; fi
        return "${statuses[1]}"
    fi
    /usr/local/bin/hermes "${HERMES_ARGS[@]}" "$@"
}
if [ -n "$SESSION_ID" ] && [ -f "$HERMES_DIR/state.db" ]; then
    set +e
    run_hermes --resume "$SESSION_ID" -q "$PROMPT"
    code=$?
    set -e
    if [ "$code" -ne 3 ]; then exit "$code"; fi
    rm -f "${BUDDY_RESPONSE_FILE:-/run/buddy/response.txt}"
fi
HISTORY_FILE=$(jq -r '.history_prompt_file // "/run/buddy/prompt-with-history.txt"' "$TASK_FILE")
if [ -f "$HISTORY_FILE" ]; then PROMPT=$(cat "$HISTORY_FILE"); fi
run_hermes -q "$PROMPT"
