#!/usr/bin/env bash
set -euo pipefail

/opt/buddy/bin/buddy-runner sync-skills --target "$HOME/.config/opencode/skills"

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
if ! [[ "$MAX_STEPS" =~ ^[0-9]+$ ]] || [ "$MAX_STEPS" -le 0 ]; then
    MAX_STEPS=""
fi

MODEL_PROVIDER=""
MODEL_ID=""
if [ -n "$MODEL" ]; then
    if [ -n "${OPENAI_BASE_URL:-}" ] && { [ -z "$PROVIDER" ] || [ "$PROVIDER" = "openai" ] || [ "$PROVIDER" = "buddy-openai" ]; }; then
        MODEL_ID="$MODEL"
        if [[ "$MODEL_ID" == openai/* ]]; then
            MODEL_ID="${MODEL_ID#openai/}"
        elif [[ "$MODEL_ID" == buddy-openai/* ]]; then
            MODEL_ID="${MODEL_ID#buddy-openai/}"
        fi
        MODEL_PROVIDER="buddy-openai"
        MODEL="buddy-openai/${MODEL_ID}"
    elif [ -n "$PROVIDER" ]; then
        MODEL_PROVIDER="$PROVIDER"
        if [[ "$MODEL" == "${PROVIDER}/"* ]]; then
            MODEL_ID="${MODEL#${PROVIDER}/}"
        else
            MODEL_ID="$MODEL"
            MODEL="${PROVIDER}/${MODEL}"
        fi
    elif [[ "$MODEL" == */* ]]; then
        MODEL_PROVIDER="${MODEL%%/*}"
        MODEL_ID="${MODEL#*/}"
    fi
fi

CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/opencode"
CONFIG_FILE="${CONFIG_DIR}/opencode.json"
mkdir -p "$CONFIG_DIR"

INSTRUCTION_PATH=""
if [ -f "$SYS_PROMPT_FILE" ]; then
    INSTRUCTION_PATH="$SYS_PROMPT_FILE"
elif [ -n "$SYSTEM_PROMPT" ]; then
    INSTRUCTION_PATH="${CONFIG_DIR}/system-prompt.md"
    printf '%s\n' "$SYSTEM_PROMPT" > "$INSTRUCTION_PATH"
fi

ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_BASE_URL:-}"
if [ -n "$ANTHROPIC_SDK_BASE_URL" ]; then
    ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_SDK_BASE_URL%/}"
    if [[ "$ANTHROPIC_SDK_BASE_URL" != */v1 ]]; then
        ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_SDK_BASE_URL}/v1"
    fi
fi

if [ -n "$INSTRUCTION_PATH" ] || [ -n "${OPENAI_BASE_URL:-}" ] || [ -n "$ANTHROPIC_SDK_BASE_URL" ] || { [ -n "$MODEL_PROVIDER" ] && [ -n "$MODEL_ID" ]; } || [ -n "$MAX_STEPS" ]; then
    BASE_JSON="{}"
    if [ -f "$CONFIG_FILE" ]; then
        BASE_JSON=$(cat "$CONFIG_FILE")
    fi
    jq \
        --arg instr "$INSTRUCTION_PATH" \
        --arg openai_url "${OPENAI_BASE_URL:-}" \
        --arg anthropic_url "$ANTHROPIC_SDK_BASE_URL" \
        --arg model_prov "$MODEL_PROVIDER" \
        --arg model_id "$MODEL_ID" \
        --arg max_steps "$MAX_STEPS" \
        '
        (if $instr != "" then .instructions = ((.instructions // []) + [$instr] | unique) else . end)
        | (if $openai_url != "" then
            .provider["buddy-openai"].npm = "@ai-sdk/openai-compatible"
            | .provider["buddy-openai"].name = "Buddy OpenAI"
            | .provider["buddy-openai"].options.baseURL = $openai_url
            | .provider["buddy-openai"].options.apiKey = "{env:OPENAI_API_KEY}"
            | del(.provider.openai)
           else . end)
        | (if $anthropic_url != "" then .provider.anthropic.options.baseURL = $anthropic_url else . end)
        | (if $model_prov != "" and $model_id != "" then
            .provider[$model_prov].models[$model_id] = (.provider[$model_prov].models[$model_id] // {"name": $model_id, "tool_call": true})
            | .model = ($model_prov + "/" + $model_id)
           else . end)
        | (if $max_steps != "" then .agent[(.default_agent // "build")].steps = ($max_steps | tonumber) else . end)
        ' <<< "$BASE_JSON" > "$CONFIG_FILE"
fi

OPENCODE_ARGS=(run --auto)
if [ -n "${BUDDY_RESUME:-}" ]; then
    OPENCODE_ARGS+=(--session "$BUDDY_RESUME")
fi
if [ "${BUDDY_JSONL:-}" = 1 ]; then
    OPENCODE_ARGS+=(--format json)
fi
if [ -n "$MODEL" ]; then
    OPENCODE_ARGS+=(--model "$MODEL")
fi

if [ -f "$PROMPT_FILE" ]; then
    exec /usr/local/bin/opencode "${OPENCODE_ARGS[@]}" < "$PROMPT_FILE"
else
    printf '%s' "$PROMPT" | exec /usr/local/bin/opencode "${OPENCODE_ARGS[@]}"
fi
