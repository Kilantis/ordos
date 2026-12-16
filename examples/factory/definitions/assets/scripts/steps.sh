# Shell functions of the factory workflows, sourced by env.sh.

# clone [BRANCH]: clone the repository into /work/src, on BRANCH when given
# (created from main when it does not exist yet, brought up to date with main
# otherwise; a conflict is left for the agent, listed in /work/context/conflicts.txt).
clone() {
    forge.py clone "$REPOSITORY" /work/src "$@" || return 1
    git -C /work/src diff --name-only --diff-filter=U >/work/context/conflicts.txt
    [ -s /work/context/conflicts.txt ] && echo "Conflicts with main: $(tr '\n' ' ' </work/context/conflicts.txt)" >&2
    return 0
}

# load_intent: the intent, its comments and the agents' memory index into /work/context.
load_intent() {
    board.py intent "$INTENT" >/work/context/intent.json || return 1
    board.py comments "$INTENT" >/work/context/comments.json || return 1
    load_memories
}

# load_memories: the agents' memory index into /work/context/memories.txt, the
# project notes then this element's notes, one SCOPE/KEY: TITLE line each. When
# ordos cannot list the memories, the file says so instead of looking empty.
load_memories() {
    memory.sh list >/work/context/memories.txt && return 0
    echo "MEMORY UNAVAILABLE: the memories could not be listed. Do not write memories in this job." >/work/context/memories.txt
    echo "The memories could not be listed; agents are told not to write any." >&2
}

# say FILE: comment FILE on the intent, as the current workflow.
say() {
    board.py comment "$INTENT" "$1" "$ORDOS_WORKFLOW" || return 1
}

# say_text TEXT: comment TEXT on the intent.
say_text() {
    printf '%s\n' "$1" >/work/result/say.md && say /work/result/say.md
}

# track KEY SECTION TITLE LINK STATE [DETAIL]: write an entry of the element
# page (the link may be empty). A failure is reported, never fatal.
track() {
    # The detail must not start or end with spaces.
    set -- "$1" "$2" "$3" "$4" "$5" "$(printf %s "${6:-}" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')"
    ordosw entries put "$1" --section "$2" --title "$3" ${4:+--link "$4"} --state "$5" ${6:+--detail "$6"} >/dev/null \
        || echo "entry $1 not written" >&2
}

# show_intent STATE_NAME: the element's title and link, and its board entry.
show_intent() {
    url=$(board.py url "$INTENT")
    ordosw elements set --title "$INTENT — $(jq -r .title /work/context/intent.json)" --link "$url" || true
    track board links "Intent $INTENT on the board" "$url" "$([ "$1" = Done ] && echo done || echo open)" "State: $1"
    track application links "Rooms" "$APP_URL" done "$APP_URL"
}

# track_code: the branch and the pull request (after open_pull_request).
track_code() {
    track branch code "Branch $BRANCH" "$FORGE_URL/$FORGE_OWNER/$REPOSITORY/src/branch/$BRANCH" done \
        "$(git -C /work/src log --oneline origin/main..HEAD 2>/dev/null | wc -l) commit(s) ahead of main"
    if [ -s /work/result/pr.json ]; then
        track pull-request code "Pull request #$(jq -r .number /work/result/pr.json)" "$(jq -r .url /work/result/pr.json)" open \
            "Review it, then move the intent to Deliver"
    fi
}

# track_proof: the proof entry and the scenarios counter.
track_proof() {
    [ -s /work/result/proof/proof.json ] || return 0
    passed=$(jq '[.sections[].scenarios[] | select(.status == "passed")] | length' /work/result/proof/proof.json)
    total=$(jq '[.sections[].scenarios[]] | length' /work/result/proof/proof.json)
    track proof proof "Proof: $passed/$total scenario(s)" "$(board.py url "$INTENT")?tab=proof" \
        "$([ "$passed" = "$total" ] && echo done || echo failed)" \
        "$(jq -r '[.sections[].scenarios[].title] | join(" · ")' /work/result/proof/proof.json | cut -c1-300)"
    ordosw usage --value scenarios="$passed" >/dev/null || true
}

# verify: unit tests, then the server and the intent's proof scenarios.
# Output in /work/result/verify.txt; fails when one fails.
verify() {
    out=/work/result/verify.txt
    status=0
    {
        echo "== ./run.sh test"
        (cd /work/src && timeout 10m ./run.sh test) 2>&1 || status=1
        echo "== ./run.sh start"
        (cd /work/src && timeout 10m ./run.sh start) 2>&1 || status=1
        echo "== ./run.sh proof --intent $INTENT"
        (cd /work/src && timeout 10m ./run.sh proof --intent "$INTENT" --title "$INTENT $(jq -r .title /work/context/intent.json)" --out /work/result/proof) 2>&1 || status=1
    } >"$out"
    tail -n 40 "$out"
    [ "$status" -eq 0 ] && touch /work/result/.verified
    [ "$status" -eq 0 ]
}

# fix_if_failed AGENT MODEL: when verify failed, resume the agent with the
# prompt read on stdin and the end of the output; otherwise discard the prompt.
fix_if_failed() {
    if [ -e /work/result/.verified ]; then
        cat >/dev/null
        return 0
    fi
    { cat; echo; echo '```'; tail -n 120 /work/result/verify.txt; echo '```'; } | "$1" "$2" --continue
}

# commit_and_push: commit the agent's changes with its message and push the branch.
commit_and_push() {
    dir=/work/src
    if [ -n "$(git -C "$dir" status --porcelain)" ]; then
        message=$(jq -r '.commit // empty' /work/result/result.json 2>/dev/null)
        [ -n "$message" ] || message="$INTENT: update"
        git -C "$dir" add -A
        git -C "$dir" commit -q -m "$message" -m "Intent: $INTENT"
    fi
    if [ -n "$(git -C "$dir" log --oneline origin/main..HEAD 2>/dev/null)" ]; then
        forge.py push "$dir" "$BRANCH" || return 1
        echo "pushed $BRANCH"
    fi
}

# open_pull_request: create or update the branch's pull request; writes
# /work/result/pr.json {number, url}.
open_pull_request() {
    jq -n --arg intent "$INTENT" --arg board "$(board.py url "$INTENT")" \
        --slurpfile r /work/result/result.json --slurpfile i /work/context/intent.json '
        {title: "\($intent): \($i[0].title)",
         description: "Intent: [\($intent)](\($board))\n\n\($r[0].summary // "")\n\nThe proof is on the intent: [Proof tab](\($board)?tab=proof)."}' \
        >/work/result/pr-request.json
    forge.py pull-request "$REPOSITORY" "$BRANCH" /work/result/pr-request.json >/work/result/pr.json || return 1
    cat /work/result/pr.json
}

# file_proof: upload the proof's screenshots and file it on the intent.
file_proof() {
    [ -s /work/result/proof/proof.json ] || { echo "no proof to file" >&2; return 0; }
    track_proof
    board.py proof "$INTENT" /work/result/proof
}

# proof_line: one line summing up the proof, for comments.
proof_line() {
    if [ -s /work/result/proof/proof.json ]; then
        jq -r '[.sections[].scenarios[]] | "\(map(select(.status == "passed")) | length) of \(length) scenario(s) passed: " + (map(.title) | join("; "))' /work/result/proof/proof.json
    else
        echo "No proof recorded."
    fi
}

# know_guide: publish the repository's AGENTS.md (in /work/src) as the
# knowledge entry rooms-guide.
know_guide() {
    sha=$(git -C /work/src rev-parse HEAD)
    memory.sh know rooms-guide "Rooms: repository guide" gitea "$REPOSITORY/AGENTS.md" \
        "$FORGE_URL/$FORGE_OWNER/$REPOSITORY/src/commit/$sha/AGENTS.md" /work/src/AGENTS.md
}

# know_docs: publish the repository's docs/*.md (in /work/src), if any, as
# knowledge entries doc-NAME.
know_docs() {
    sha=$(git -C /work/src rev-parse HEAD)
    for file in /work/src/docs/*.md; do
        [ -e "$file" ] || continue
        name=$(basename "$file" .md)
        title=$(sed -n 's/^# //p' "$file" | head -n 1)
        memory.sh know "doc-$name" "${title:-$name}" gitea "$REPOSITORY/docs/$name.md" \
            "$FORGE_URL/$FORGE_OWNER/$REPOSITORY/src/commit/$sha/docs/$name.md" "$file" || return 1
    done
}

# know_intent [ID]: publish a delivered intent (the run's own by default) as a
# knowledge entry: what it asked, its criteria and its pull request.
know_intent() {
    id="${1:-$INTENT}"
    board.py intent "$id" >/work/context/known.json || return 1
    pr=$(forge.py pull-requests "$REPOSITORY" "intent/$(printf %s "$id" | tr A-Z a-z)" | jq -r '[.[] | select(.state == "merged")][0].url // "its pull request"')
    jq -r --arg url "$(board.py url "$id")" --arg pr "$pr" '
        "# \(.id): \(.title)\n\n\(.want // "")\n\n" +
        ([.document[]? | "## \(.title)\n\n" + (.body // "") + ((.items // []) | map("\n- " + .) | join(""))] | join("\n\n")) +
        "\n\nDelivered by \($pr). Intent: \($url)\n"' /work/context/known.json >/work/result/knowledge.md
    memory.sh know "intent-$(printf %s "$id" | tr A-Z a-z)" "$id: $(jq -r .title /work/context/known.json)" ordos-board "$id" \
        "$(board.py url "$id")" /work/result/knowledge.md
}

# backward_moves STATE: the states a comment may send an intent in STATE back to.
# People move intents forward; ordos ends refinement, develop and deliver.
backward_moves() {
    case "$1" in
    intent-review) echo draft refinement ;;
    review) echo draft refinement intent-review develop ;;
    *) ;;
    esac
}

# track_document: the Intent entry and the open-questions counter, from
# /work/context/intent.json (fetch it again after an update).
track_document() {
    open=$(jq '[.document[]? | select(.open == true)] | length' /work/context/intent.json)
    criteria=$(jq '[.document[]? | select(.type == "criteria") | .items[]?] | length' /work/context/intent.json)
    ordosw usage --value questions="$open" >/dev/null || true
    track refinement refinement "Intent shaped" "$(board.py url "$INTENT")" "$([ "$open" -gt 0 ] && echo open || echo done)" \
        "$criteria acceptance criteria, $open open question(s)"
}
