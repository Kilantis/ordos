#!/bin/sh
# Run Claude Code on the prompt read from standard input, in the current
# directory, and report its token consumption to ordos with ordosw when it is
# on the PATH. MODEL is an OpenRouter model id such as
# anthropic/claude-sonnet-5.5. Background calls use MODEL too unless
# ANTHROPIC_DEFAULT_HAIKU_MODEL names another id.
#
# When CLAUDE_CODE_OAUTH_TOKEN holds a Claude account token (from
# claude setup-token) rather than none, Claude Code uses that account directly:
# MODEL becomes the Anthropic id, anthropic/claude-sonnet-5.5 becoming
# claude-sonnet-5-5. Otherwise it goes through OpenRouter with the key in
# OPENROUTER_API_KEY.
# Usage: code-agent.sh MODEL [--continue]
# --continue resumes the previous conversation in this directory, keeping its
# context. When Claude Code fails, for example on a provider error, the
# conversation is resumed once to finish the task. The final answer and errors
# are printed; the raw events stay in ~/.agent/.
set -u
model="${1:?usage: code-agent.sh MODEL [--continue]}"
shift
mkdir -p "$HOME/.agent"
prompt=$(cat)

if [ "${CLAUDE_CODE_OAUTH_TOKEN:-none}" != none ]; then
    echo "Claude Code uses the Claude account of CLAUDE_CODE_OAUTH_TOKEN." >&2
    export CLAUDE_CODE_OAUTH_TOKEN
    model=$(printf '%s' "$model" | sed -e 's|^anthropic/||' -e 's|\.|-|g')
    unset ANTHROPIC_BASE_URL ANTHROPIC_AUTH_TOKEN ANTHROPIC_API_KEY
    # The token replaces the login; this configuration skips the first-run setup.
    [ -f "$HOME/.claude.json" ] || echo '{"hasCompletedOnboarding": true}' >"$HOME/.claude.json"
else
    unset CLAUDE_CODE_OAUTH_TOKEN
    : "${OPENROUTER_API_KEY:?OPENROUTER_API_KEY is not set}"
    export ANTHROPIC_BASE_URL=https://openrouter.ai/api
    export ANTHROPIC_AUTH_TOKEN="$OPENROUTER_API_KEY"
    export ANTHROPIC_API_KEY=""
fi
export ANTHROPIC_MODEL="$model"
export ANTHROPIC_DEFAULT_OPUS_MODEL="$model"
export ANTHROPIC_DEFAULT_SONNET_MODEL="$model"
export ANTHROPIC_DEFAULT_HAIKU_MODEL="${ANTHROPIC_DEFAULT_HAIKU_MODEL:-$model}"
export ANTHROPIC_SMALL_FAST_MODEL="$ANTHROPIC_DEFAULT_HAIKU_MODEL"
export CLAUDE_CODE_SUBAGENT_MODEL="$model"
export DISABLE_AUTOUPDATER=1 DISABLE_TELEMETRY=1 DISABLE_ERROR_REPORTING=1
export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1

# run_once ARGS...: one Claude Code run; prints its answer and errors, reports its tokens.
run_once() {
    events="$HOME/.agent/events-$(date +%s%N).jsonl"
    claude -p --model "$model" --output-format stream-json --verbose \
        --dangerously-skip-permissions "$@" >"$events" 2>"$events.err"
    code=$?
    python3 - "$events" "$model" <<'EOF' || code=1
import json, shutil, subprocess, sys
events, model = sys.argv[1], sys.argv[2]
result = None
for line in open(events):
    try:
        event = json.loads(line)
    except ValueError:
        continue
    if event.get("type") == "result":
        result = event
if result is None:
    print("agent error: no result event", file=sys.stderr)
    sys.exit(1)
failed = result.get("is_error") or result.get("subtype") != "success"
if failed:
    detail = result.get("result") or json.dumps(result.get("errors") or result.get("subtype"))
    print("agent error:", detail[:2000], file=sys.stderr)
elif result.get("result"):
    print(result["result"])
# modelUsage splits usage by model, including background calls; usage covers the run.
per_model = {name: (u.get("inputTokens", 0), u.get("cacheCreationInputTokens", 0),
                    u.get("cacheReadInputTokens", 0), u.get("outputTokens", 0))
             for name, u in (result.get("modelUsage") or {}).items()}
if not per_model:
    u = result.get("usage") or {}
    per_model = {model: (u.get("input_tokens", 0), u.get("cache_creation_input_tokens", 0),
                         u.get("cache_read_input_tokens", 0), u.get("output_tokens", 0))}
if shutil.which("ordosw"):
    for name, (fresh, written, cached, output) in per_model.items():
        if fresh or written or cached or output:
            subprocess.run(["ordosw", "tokens", "--model", name, "--input", str(fresh + written + cached),
                            "--cached-input", str(cached), "--output", str(output)], check=False)
sys.exit(1 if failed else 0)
EOF
    if [ "$code" -ne 0 ]; then
        echo "Claude Code run failed with status $code" >&2
        tail -n 20 "$events.err" >&2
    fi
    return "$code"
}

run_once "$@" "$prompt" && exit 0
echo "Resuming the conversation once to finish the task." >&2
run_once --continue "The previous attempt stopped on an error. Continue the task from where it stopped and finish it."
