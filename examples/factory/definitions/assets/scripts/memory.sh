#!/bin/sh
# The factory's own knowledge and the agents' memory, in ordos.
#
# The memory has two scopes. Element notes belong to the item the job works
# on (the intent, the topic): decisions, pitfalls met, what a reviewer asked.
# Project notes are the habits every job reads; the dream consolidates element
# notes into them. A note is named SCOPE/KEY, as list prints it: project/KEY
# or element/KEY. A bare KEY is element/KEY; --project KEY is project/KEY.
#
#   memory.sh recall QUERY          search the notes of both scopes
#   memory.sh read [--project] NOTE print one note
#   memory.sh list                  list the notes of both scopes, one per line:
#                                   SCOPE/KEY: TITLE, project notes first
#   memory.sh write [--project] NOTE TITLE FILE
#                                   create or replace a note, by default in
#                                   the element scope
#   memory.sh forget [--project] NOTE
#                                   delete a note, by default in the element scope
#   memory.sh dump [--project] DIR  write notes to DIR/project/KEY.md and,
#                                   unless --project, DIR/element/KEY.md
#   memory.sh elements TYPE [AFTER] list the elements of TYPE holding notes, one
#                                   per line: ID, the time their latest note
#                                   changed and their count of notes, separated
#                                   by tabs, least recently changed first; with
#                                   AFTER, an RFC3339 time, only those changed
#                                   after it. Needs access.read.memoryElements.
#   memory.sh dump-element TYPE ID DIR [AFTER]
#                                   write the notes of the element TYPE/ID to
#                                   DIR/KEY.md, and in DIR/changed.txt the keys
#                                   of those changed after AFTER (every key
#                                   without AFTER). Reads only: the job cannot
#                                   change another element's notes.
#   memory.sh search QUERY          search the project knowledge: the repository guide,
#                                   the docs, one entry per delivered intent; each
#                                   result gives its source (name, id, url) and
#                                   passages
#   memory.sh entries               list the knowledge: key, title, source url
#   memory.sh entry KEY             print one knowledge entry: title, source, content
#   memory.sh know KEY TITLE SOURCE SOURCE_ID SOURCE_URL FILE
#                                   create or replace the knowledge entry KEY
#
# Keys are short slugs: lowercase letters, digits and hyphens.
#
# read and dump remember the revision of each note they return. write and
# forget change only that revision: a note someone changed since, or one this
# job never read, is refused with status 3, so read it again, merge, and write
# again. A new key needs no read. A note replaced while it is read is read
# again. Failures to reach ordos exit nonzero.
set -eu

# The revisions this job has read: one file per scope and key, holding the
# note's ETag, or "absent" when the key did not exist.
seen_dir="${MEMORY_SEEN_DIR:-/work/context/.memory-seen}"

fail() {
    echo "memory.sh: $*" >&2
    exit 1
}

refuse() {
    echo "memory.sh: $*" >&2
    exit 3
}

check_key() {
    case "$1" in
    '' | -* | *[!a-z0-9-]*) fail "invalid key '$1': use lowercase letters, digits and hyphens" ;;
    esac
}

# name [--project] NOTE: set scope, key and note (SCOPE/KEY) from a note name.
name() {
    scope=element
    if [ $# -eq 2 ] && [ "$1" = --project ]; then
        scope=project
        shift
    fi
    case "$1" in
    project/*)
        scope=project key="${1#project/}"
        ;;
    element/*)
        [ "$scope" = element ] || fail "--project names a project note, not '$1'"
        key="${1#element/}"
        ;;
    *) key="$1" ;;
    esac
    check_key "$key"
    note="$scope/$key"
}

remember() {
    mkdir -p "$seen_dir/$1"
    printf '%s\n' "$3" >"$seen_dir/$1/$2"
}

seen() {
    if [ -f "$seen_dir/$1/$2" ]; then cat "$seen_dir/$1/$2"; fi
}

# peek SCOPE KEY [OPTIONS]: print the note's JSON, empty when it does not
# exist. OPTIONS go to ordosw, such as the element of another element's note.
# ordos refuses a read during which the note was replaced; peek then reads it
# again, up to 5 times. Any other failure returns nonzero.
peek() {
    peek_scope="$1" peek_key="$2"
    shift 2
    errors=$(mktemp)
    tries=1
    until json=$(ordosw memory get --scope "$peek_scope" --key "$peek_key" "$@" --ignore-missing 2>"$errors"); do
        if [ "$tries" -ge 5 ] || ! grep -q 'REVISION_CONFLICT' "$errors"; then
            cat "$errors" >&2
            rm -f "$errors"
            return 1
        fi
        tries=$((tries + 1))
    done
    cat "$errors" >&2
    rm -f "$errors"
    printf '%s' "$json"
}

# fetch SCOPE KEY: peek at the note and remember the revision returned.
fetch() {
    json=$(peek "$1" "$2") || fail "cannot read memory $1/$2"
    etag=$(printf '%s' "$json" | jq -r '.etag // empty')
    remember "$1" "$2" "${etag:-absent}"
    printf '%s' "$json"
}

# write_refused SCOPE KEY ERRFILE: explain a refused change and exit 3, or return.
write_refused() {
    if grep -q 'REVISION_CONFLICT' "$3"; then
        refuse "memory $1/$2 changed since you read it: run 'memory.sh read $1/$2', merge your change into it, and write again"
    fi
    # Creating over an existing key, active or deleted, requires its revision.
    # The note is looked at without remembering its revision: the job has not
    # read its content. When it cannot be looked at, the refusal is reported
    # as a failure.
    if grep -q -e 'MEMORY_EXISTS' -e 'PRECONDITION_REQUIRED' "$3"; then
        current=$(peek "$1" "$2" 2>/dev/null) || return 0
        if [ -n "$(printf '%s' "$current" | jq -r '.etag // empty' 2>/dev/null)" ]; then
            refuse "memory $1/$2 was created since you read it: run 'memory.sh read $1/$2', merge your change into it, and write again"
        fi
        refuse "memory $1/$2 was deleted earlier and cannot be recreated under this key: choose another key"
    fi
}

# change SCOPE KEY ordosw-arguments...: run a memory mutation on the note and
# remember the new revision. A refusal is reported with status 3.
change() {
    change_scope="$1" change_key="$2"
    shift 2
    errors=$(mktemp)
    if output=$(ordosw memory "$@" --scope "$change_scope" --key "$change_key" 2>"$errors"); then
        rm -f "$errors"
        etag=$(printf '%s' "$output" | jq -r '.etag // empty')
        [ -n "$etag" ] || fail "ordos returned no revision for memory $change_scope/$change_key"
        remember "$change_scope" "$change_key" "$etag"
        return 0
    fi
    cat "$errors" >&2
    write_refused "$change_scope" "$change_key" "$errors" || true
    rm -f "$errors"
    fail "cannot change memory $change_scope/$change_key"
}

# pages FAMILY SCOPE [OPTIONS]: the items of every page of a list, as JSON
# lines. OPTIONS go to ordosw. A list returns one page at a time, with the
# cursor of the next one.
pages() {
    pages_family="$1" pages_scope="$2"
    shift 2
    cursor=
    while :; do
        page=$(ordosw "$pages_family" list --scope "$pages_scope" "$@" ${cursor:+--cursor "$cursor"}) || return 1
        printf '%s' "$page" | jq -c '.items[]' || return 1
        cursor=$(printf '%s' "$page" | jq -r '.next // empty') || return 1
        [ -n "$cursor" ] || return 0
    done
}

# listing [--project]: the selected notes, as JSON lines {scope, key, title}.
listing() {
    project=$(pages memory project) || fail "cannot list the memories"
    printf '%s' "$project" | jq -c '{scope: "project", key, title: (.title // "")}'
    if [ "${1:-}" = --project ]; then return 0; fi
    element=$(pages memory element) || fail "cannot list the memories"
    printf '%s' "$element" | jq -c '{scope: "element", key, title: (.title // "")}'
}

# timestamp: an RFC3339 UTC time on stdin, printed with nine fraction digits,
# so that times compare as strings.
timestamp_filter='def stamp: capture("^(?<s>[^.Z]+)(\\.(?<f>[0-9]+))?Z$") | "\(.s).\((.f // "") + "000000000" | .[0:9])Z";'

command="${1:-}"
if [ $# -gt 0 ]; then shift; fi
case "$command" in
recall)
    # Without --scope, ordos searches every scope the job reads.
    json=$(ordosw memory search --mode hybrid --limit 8 "$*" 2>/dev/null) \
        || json=$(ordosw memory search --mode text --limit 8 "$*") \
        || fail "cannot search the memories"
    printf '%s' "$json" | jq -r '.results[]? | "\(.scope.kind)/\(.key): \(.title // "")", (.excerpts[]? | "    \(.text | gsub("\n"; " "))")'
    ;;
read)
    [ $# -ge 1 ] && [ $# -le 2 ] && { [ $# -eq 1 ] || [ "$1" = --project ]; } || fail "usage: memory.sh read [--project] NOTE"
    name "$@"
    json=$(fetch "$scope" "$key")
    printf '%s' "$json" | jq -r '.content.content // empty'
    ;;
list)
    notes=$(listing) || exit 1
    printf '%s' "$notes" | jq -r '"\(.scope)/\(.key): \(.title)"'
    ;;
write)
    [ $# -ge 1 ] && [ "$1" = --project ] && flag=1 || flag=0
    [ $# -eq $((3 + flag)) ] || fail "usage: memory.sh write [--project] NOTE TITLE FILE"
    if [ "$flag" -eq 1 ]; then name "$1" "$2"; shift 2; else name "$1"; shift; fi
    title="$1" file="$2"
    [ -f "$file" ] || fail "no such file: $file"
    etag=$(seen "$scope" "$key")
    if [ -z "$etag" ]; then
        # Never read in this job: only a new key may be written blind.
        json=$(fetch "$scope" "$key")
        if [ -n "$(printf '%s' "$json" | jq -r '.etag // empty')" ]; then
            refuse "memory $note already exists: run 'memory.sh read $note', merge your change into it, and write again"
        fi
        etag=absent
    fi
    if [ "$etag" = absent ]; then
        change "$scope" "$key" put --title "$title" --language en --file "$file" --create
    else
        change "$scope" "$key" put --title "$title" --language en --file "$file" --etag "$etag"
    fi
    echo "memory $note saved"
    ;;
forget)
    [ $# -ge 1 ] && [ $# -le 2 ] && { [ $# -eq 1 ] || [ "$1" = --project ]; } || fail "usage: memory.sh forget [--project] NOTE"
    name "$@"
    etag=$(seen "$scope" "$key")
    if [ -z "$etag" ]; then
        refuse "read memory $note before forgetting it: memory.sh read $note"
    fi
    if [ "$etag" = absent ]; then
        echo "memory $note does not exist"
        exit 0
    fi
    change "$scope" "$key" delete --etag "$etag"
    echo "memory $note forgotten"
    ;;
dump)
    option=
    if [ "${1:-}" = --project ]; then option=--project; shift; fi
    [ $# -eq 1 ] || fail "usage: memory.sh dump [--project] DIR"
    mkdir -p "$1/project"
    if [ -z "$option" ]; then mkdir -p "$1/element"; fi
    notes=$(listing "$option") || exit 1
    for entry in $(printf '%s' "$notes" | jq -r '"\(.scope)/\(.key)"'); do
        scope="${entry%%/*}" key="${entry#*/}"
        check_key "$key"
        json=$(fetch "$scope" "$key")
        printf '%s' "$json" | jq -r '"# \(.title // .key)\n\n\(.content.content // "")"' >"$1/$scope/$key.md"
    done
    ;;
elements)
    [ $# -ge 1 ] && [ $# -le 2 ] || fail "usage: memory.sh elements TYPE [AFTER]"
    check_key "$1"
    cursor=
    while :; do
        page=$(ordosw memory elements --type "$1" ${2:+--updated-after "$2"} ${cursor:+--cursor "$cursor"}) \
            || fail "cannot list the elements of type $1"
        printf '%s' "$page" | jq -r '.items[] | "\(.scope.id)\t\(.updatedAt)\t\(.memories)"' \
            || fail "cannot list the elements of type $1"
        cursor=$(printf '%s' "$page" | jq -r '.next // empty') || fail "cannot list the elements of type $1"
        [ -n "$cursor" ] || break
    done
    ;;
dump-element)
    [ $# -ge 3 ] && [ $# -le 4 ] || fail "usage: memory.sh dump-element TYPE ID DIR [AFTER]"
    check_key "$1"
    check_key "$2"
    other="--element-type $1 --element-id $2"
    mkdir -p "$3"
    : >"$3/changed.txt"
    # shellcheck disable=SC2086 # other holds two options and their slug values.
    notes=$(pages memory element $other) || fail "cannot list the memories of element $1/$2"
    after=
    if [ $# -eq 4 ]; then
        after=$(printf '%s' "$4" | jq -Rr "$timestamp_filter"' stamp') || fail "invalid time '$4'"
        [ -n "$after" ] || fail "invalid time '$4': use an RFC3339 UTC time such as 2026-12-21T08:00:00Z"
    fi
    for entry in $(printf '%s' "$notes" | jq -r --arg after "$after" "$timestamp_filter"' "\(.key):\(if $after == "" or (.updatedAt | stamp) > $after then 1 else 0 end)"'); do
        key="${entry%:*}"
        check_key "$key"
        # shellcheck disable=SC2086
        json=$(peek element "$key" $other) || fail "cannot read memory element/$1/$2/$key"
        # A note deleted since the list is skipped.
        [ -n "$json" ] || continue
        printf '%s' "$json" | jq -r '"# \(.title // .key)\n\n\(.content.content // "")"' >"$3/$key.md"
        [ "${entry##*:}" = 0 ] || printf '%s\n' "$key" >>"$3/changed.txt"
    done
    ;;
search)
    ordosw knowledge search --scope project --mode hybrid --limit 8 "$*" 2>/dev/null \
        || ordosw knowledge search --scope project --mode text --limit 8 "$*"
    ;;
entries)
    entries=$(pages knowledge project) || fail "cannot list the knowledge"
    printf '%s' "$entries" | jq -r '"\(.key)\t\(.title // "")\t\(.source.url // "")"'
    ;;
entry)
    ordosw knowledge get --scope project --key "$1" \
        | jq -r '"# \(.title // .key)\nSource: \(.source.name // "?") \(.source.id // "") \(.source.url // "")\n\n\(.content.content // "")"'
    ;;
know)
    key="$1" title="$2" source="$3" id="$4" url="$5" file="$6"
    etag=$(ordosw knowledge get --scope project --key "$key" --ignore-missing 2>/dev/null | jq -r '.etag // empty')
    if [ -n "$etag" ]; then
        ordosw knowledge put --scope project --key "$key" --title "$title" --language en --source "$source" --source-id "$id" --source-url "$url" --file "$file" --etag "$etag" >/dev/null
    else
        ordosw knowledge put --scope project --key "$key" --title "$title" --language en --source "$source" --source-id "$id" --source-url "$url" --file "$file" --create >/dev/null
    fi
    echo "knowledge $key saved"
    ;;
*)
    sed -n '2,47p' "$0"
    exit 2
    ;;
esac
