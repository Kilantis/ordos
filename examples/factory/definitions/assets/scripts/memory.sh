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
list_entries() {
    token=
    while :; do
        page=$(ordosw "$1" list --page-size 200 --page-token "$token") || return 1
        printf '%s\n' "$page" | jq -r "$2" || return 1
        token=$(printf '%s\n' "$page" | jq -r '.nextPageToken // empty') || return 1
        [ -n "$token" ] || break
    done
}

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
shift || true
case "$command" in
recall)
    ordosw memory search "$*" --limit 8
    ;;
read)
    ordosw memory read "$1" --content --ignore-missing
    ;;
list)
    list_entries memory '.items[] | "\(.key): \(.summary)"'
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
    keys=$(list_entries memory '.items[].key')
    for key in $keys; do
        mkdir -p "$(dirname "$1/$key")"
        entry=$(ordosw memory read "$key")
        printf '%s\n' "$entry" | jq -r '"# \(.summary)\n\n\(.content)"' >"$1/$key.md"
    done
    ;;
search)
    ordosw knowledge search "$*" --limit 8
    ;;
entries)
    list_entries knowledge '.items[] | "\(.key)\t\(.summary)\t\(.source.url // "")"'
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
    sed -n '2,21p' "$0"
    exit 2
    ;;
esac
