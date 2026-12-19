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

# 3. Bootstrap OpenCode provider config for interactive and task executions
MODEL_PROVIDER=""
MODEL_ID=""
NORMALIZED_MODEL=""
NORMALIZED_ARGS=()
EXPECT_MODEL=0

normalize_model_arg() {
    local raw="$1"
    NORMALIZED_MODEL="$raw"
    if [ -n "${OPENAI_BASE_URL:-}" ] && { [ -z "${ANTHROPIC_BASE_URL:-}" ] || [[ "$raw" != anthropic/* ]]; }; then
        local stripped="$raw"
        if [[ "$stripped" == openai/* ]]; then
            stripped="${stripped#openai/}"
        elif [[ "$stripped" == buddy-openai/* ]]; then
            stripped="${stripped#buddy-openai/}"
        fi
        MODEL_PROVIDER="buddy-openai"
        MODEL_ID="$stripped"
        NORMALIZED_MODEL="buddy-openai/${stripped}"
    elif [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -z "${OPENAI_BASE_URL:-}" ]; then
        if [[ "$raw" != anthropic/* ]]; then
            NORMALIZED_MODEL="anthropic/${raw}"
        fi
        MODEL_PROVIDER="anthropic"
        MODEL_ID="${NORMALIZED_MODEL#anthropic/}"
    elif [[ "$raw" == */* ]]; then
        MODEL_PROVIDER="${raw%%/*}"
        MODEL_ID="${raw#*/}"
    fi
}

for arg in "$@"; do
    if [ "$EXPECT_MODEL" -eq 1 ]; then
        normalize_model_arg "$arg"
        NORMALIZED_ARGS+=("$NORMALIZED_MODEL")
        EXPECT_MODEL=0
        continue
    fi
    case "$arg" in
        --model|-m)
            NORMALIZED_ARGS+=("$arg")
            EXPECT_MODEL=1
            ;;
        --model=*)
            normalize_model_arg "${arg#--model=}"
            NORMALIZED_ARGS+=("--model=${NORMALIZED_MODEL}")
            ;;
        *)
            NORMALIZED_ARGS+=("$arg")
            ;;
    esac
done

if [ -z "$MODEL_ID" ]; then
    if [ -n "${OPENAI_BASE_URL:-}" ] && [ -n "${OPENAI_MODEL:-}" ]; then
        normalize_model_arg "$OPENAI_MODEL"
    elif [ -n "${ANTHROPIC_BASE_URL:-}" ] && [ -n "${ANTHROPIC_MODEL:-}" ]; then
        normalize_model_arg "$ANTHROPIC_MODEL"
    fi
fi

ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_BASE_URL:-}"
if [ -n "$ANTHROPIC_SDK_BASE_URL" ]; then
    ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_SDK_BASE_URL%/}"
    if [[ "$ANTHROPIC_SDK_BASE_URL" != */v1 ]]; then
        ANTHROPIC_SDK_BASE_URL="${ANTHROPIC_SDK_BASE_URL}/v1"
    fi
fi

if [ -n "${OPENAI_BASE_URL:-}" ] || [ -n "$ANTHROPIC_SDK_BASE_URL" ] || { [ -n "$MODEL_PROVIDER" ] && [ -n "$MODEL_ID" ]; }; then
    CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/opencode"
    CONFIG_FILE="${CONFIG_DIR}/opencode.json"
    mkdir -p "$CONFIG_DIR"
    BASE_JSON="{}"
    if [ -f "$CONFIG_FILE" ]; then
        BASE_JSON=$(cat "$CONFIG_FILE")
    fi
    OPENAI_NPM_PKG="@ai-sdk/openai-compatible"
    if [ "${BUDDY_OPENAI_API_MODE:-}" = "responses" ]; then
        OPENAI_NPM_PKG="@ai-sdk/openai"
    fi
    jq \
        --arg openai_url "${OPENAI_BASE_URL:-}" \
        --arg openai_npm "$OPENAI_NPM_PKG" \
        --arg anthropic_url "$ANTHROPIC_SDK_BASE_URL" \
        --arg model_prov "$MODEL_PROVIDER" \
        --arg model_id "$MODEL_ID" \
        '
        (if $openai_url != "" then
            .provider["buddy-openai"].npm = $openai_npm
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
        ' <<< "$BASE_JSON" > "$CONFIG_FILE"
fi

exec /usr/bin/tini -g -s -- /opt/opencode/node_modules/.bin/opencode "${NORMALIZED_ARGS[@]}"
