#!/bin/sh
# Run the opencode agent on the prompt read from standard input, in the
# current directory, and report its token consumption to ordos with ordosw when
# it is on the PATH. MODEL is an opencode model id such as
# openrouter/anthropic/claude-sonnet-5.5; OPENROUTER_API_KEY holds the key.
# Usage: agent.sh MODEL [--continue]
# --continue resumes the previous session of this job, keeping its context.
# When opencode fails, for example on a provider error, the session is resumed
# once to finish the task. The agent's answers and errors are printed; the raw
# events stay in ~/.agent/.
set -u
model="${1:?usage: agent.sh MODEL [--continue]}"
shift
mkdir -p "$HOME/.agent"
prompt=$(cat)

# run_once ARGS...: one opencode run; prints its text and errors, reports its tokens.
run_once() {
    events="$HOME/.agent/events-$(date +%s%N).jsonl"
    opencode run --auto --format json --model "$model" "$@" >"$events" 2>"$events.err"
    code=$?
    python3 - "$events" "$model" <<'EOF'
import json, shutil, subprocess, sys
events, model = sys.argv[1], sys.argv[2]
totals = {"input": 0, "output": 0, "cached": 0}
for line in open(events):
    try:
        event = json.loads(line)
    except ValueError:
        continue
    part = event.get("part", {})
    if event.get("type") == "text" and part.get("text"):
        print(part["text"])
    if event.get("type") == "error" or "error" in event:
        print("agent error:", json.dumps(event.get("error", event))[:2000], file=sys.stderr)
    if event.get("type") == "step_finish":
        tokens = part.get("tokens", {})
        totals["input"] += tokens.get("input", 0) + tokens.get("cache", {}).get("write", 0)
        totals["output"] += tokens.get("output", 0) + tokens.get("reasoning", 0)
        totals["cached"] += tokens.get("cache", {}).get("read", 0)
if any(totals.values()) and shutil.which("ordosw"):
    name = model.removeprefix("openrouter/")
    subprocess.run(["ordosw", "tokens", "--model", name, "--input", str(totals["input"] + totals["cached"]),
                    "--cached-input", str(totals["cached"]), "--output", str(totals["output"])], check=False)
EOF
    if [ "$code" -ne 0 ]; then
        echo "opencode exited with status $code" >&2
        tail -n 20 "$events.err" >&2
    fi
    return "$code"
}

run_once "$@" "$prompt" && exit 0
echo "Resuming the session once to finish the task." >&2
run_once --continue "The previous attempt stopped on an error. Continue the task from where it stopped and finish it."
