#!/bin/sh
# The factory's own knowledge and the agents' memory, in ordos.
#
#   memory.sh recall QUERY            search the agents' memory
#   memory.sh read KEY                print one memory
#   memory.sh list                    list the memories (keys and summaries)
#   memory.sh write KEY SUMMARY FILE  create the memory KEY, or replace the version
#                                     you read
#   memory.sh forget KEY              delete the version of KEY you read
#   memory.sh dump DIR                write every memory to DIR/KEY.md
#   memory.sh shared DIR              write the memories every intent shares to
#                                     DIR/KEY.md; this command and the next two
#                                     need a role, which dreaming has
#   memory.sh share KEY SUMMARY FILE  create the shared memory KEY, or replace the
#                                     version that shared wrote
#   memory.sh unshare KEY             delete the version of KEY that shared wrote
#   memory.sh search QUERY            search the knowledge: the repository guide,
#                                     the docs, one entry per delivered intent;
#                                     each result gives its source (name, id, url)
#                                     and excerpts
#   memory.sh entries                 list the knowledge: key, summary, source url
#   memory.sh entry KEY               print one knowledge entry: summary, source,
#                                     content
#   memory.sh know KEY SUMMARY SOURCE SOURCE_ID SOURCE_URL FILE
#                                     create or replace the knowledge entry KEY
#
# Keys are lowercase words, grouped with slashes: conventions, docs/setup.
set -eu

# Read all pages with the same client and filters.
list_entries() {
    client=$1 collection=$2 filter=$3
    shift 3
    token=
    while :; do
        page=$("$client" "$collection" list "$@" --page-size 200 --page-token "$token") || return 1
        printf '%s\n' "$page" | jq -r "$filter" || return 1
        token=$(printf '%s\n' "$page" | jq -r '.nextPageToken // empty') || return 1
        [ -n "$token" ] || break
    done
}

# The version of each shared memory, as this job last saw it.
versions="${TMPDIR:-/tmp}/shared-memory"

# A successful command can still leave the entry unchanged.
report_change() {
    outcome=$(printf '%s\n' "$1" | jq -er '.outcome')
    if [ "$outcome" = retained ]; then
        echo "$2 $3"
    else
        echo "$2 was not changed ($outcome)" >&2
    fi
}

command="${1:-}"
if [ "$#" -gt 0 ]; then shift; fi
case "$command" in
recall)
    ordosw memory search "$*" --limit 8
    ;;
read)
    ordosw memory read "$1" --content --ignore-missing
    ;;
list)
    list_entries ordosw memory '.items[] | "\(.key): \(.summary)"'
    ;;
write)
    # ordosw replaces the version this job read, and refuses a newer one.
    result=$(ordosw memory write "$1" --summary "$2" --language en --file "$3")
    report_change "$result" "memory $1" saved
    ;;
forget)
    result=$(ordosw memory delete "$1")
    report_change "$result" "memory $1" forgotten
    ;;
dump)
    mkdir -p "$1"
    keys=$(list_entries ordosw memory '.items[].key')
    for key in $keys; do
        mkdir -p "$(dirname "$1/$key")"
        entry=$(ordosw memory read "$key" --ignore-missing)
        [ -n "$entry" ] || continue
        printf '%s\n' "$entry" | jq -r '"# \(.summary)\n\n\(.content)"' >"$1/$key.md"
    done
    ;;
shared)
    keys=$(list_entries ordos memory '.items[].key' --state active)
    mkdir -p "$1" "$versions"
    # Forget the notes deleted or excluded since the last call.
    (cd "$versions" && find . -name '*.etag') | while read -r seen; do
        rm -f "$1/${seen%.etag}.md" "$versions/$seen"
    done
    for key in $keys; do
        entry=$(ordos memory read "$key" --ignore-missing)
        # Someone may have deleted or excluded the entry since the list.
        [ -n "$entry" ] && [ "$(printf '%s\n' "$entry" | jq -r '.state')" = active ] || continue
        mkdir -p "$(dirname "$1/$key")" "$(dirname "$versions/$key")"
        printf '%s\n' "$entry" | jq -r '"# \(.summary)\n\n\(.content)"' >"$1/$key.md"
        printf '%s\n' "$entry" | jq -er '.etag' >"$versions/$key.etag"
    done
    ;;
share)
    # Without a version, ordos creates the memory and refuses a key already used.
    seen=$(cat "$versions/$1.etag" 2>/dev/null || true)
    result=$(ordos memory write "$1" --summary "$2" --language en --file "$3" ${seen:+--etag "$seen"})
    mkdir -p "$(dirname "$versions/$1")"
    printf '%s\n' "$result" | jq -er '.etag' >"$versions/$1.etag"
    echo "shared memory $1 saved"
    ;;
unshare)
    seen=$(cat "$versions/$1.etag" 2>/dev/null) || { echo "run memory.sh shared first" >&2; exit 1; }
    ordos memory delete "$1" --etag "$seen" >/dev/null
    rm -f "$versions/$1.etag"
    echo "shared memory $1 deleted"
    ;;
search)
    ordosw knowledge search "$*" --limit 8
    ;;
entries)
    list_entries ordosw knowledge '.items[] | "\(.key)\t\(.summary)\t\(.source.url // "")"'
    ;;
entry)
    entry=$(ordosw knowledge read "$1")
    printf '%s\n' "$entry" | jq -r '"# \(.summary)\nSource: \(.source.name) \(.source.id) \(.source.url // "")\n\n\(.content)"'
    ;;
know)
    # The source is the reference: the copy replaces whatever is there.
    result=$(ordosw knowledge write "$1" --summary "$2" --language en --source-name "$3" --source-id "$4" --source-url "$5" --file "$6" --force)
    report_change "$result" "knowledge $1" saved
    ;;
*)
    sed -n '2,27p' "$0"
    exit 2
    ;;
esac
