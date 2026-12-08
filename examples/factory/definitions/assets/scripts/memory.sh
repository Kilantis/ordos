#!/bin/sh
# The factory's own knowledge and the agents' memory, in ordos.
#
#   memory.sh recall QUERY          search the agents' project memories
#   memory.sh read KEY              print one project memory
#   memory.sh list                  list the project memories (keys and titles)
#   memory.sh write KEY TITLE FILE  create or replace the project memory KEY
#   memory.sh forget KEY            delete the project memory KEY
#   memory.sh dump DIR              write every project memory to DIR/KEY.md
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
set -eu
command="${1:-}"
shift || true
case "$command" in
recall)
    ordosw memory search --scope project --mode hybrid --limit 8 "$*" 2>/dev/null \
        || ordosw memory search --scope project --mode text --limit 8 "$*"
    ;;
read)
    ordosw memory get --scope project --key "$1" --ignore-missing | jq -r '.content.content // empty'
    ;;
list)
    ordosw memory list --scope project 2>/dev/null | jq -r '.items[]? | "\(.key): \(.title // "")"' || true
    ;;
write)
    key="$1" title="$2" file="$3"
    etag=$(ordosw memory get --scope project --key "$key" --ignore-missing 2>/dev/null | jq -r '.etag // empty')
    if [ -n "$etag" ]; then
        ordosw memory put --scope project --key "$key" --title "$title" --language en --file "$file" --etag "$etag" >/dev/null
    else
        ordosw memory put --scope project --key "$key" --title "$title" --language en --file "$file" --create >/dev/null
    fi
    echo "memory $key saved"
    ;;
forget)
    etag=$(ordosw memory get --scope project --key "$1" --ignore-missing 2>/dev/null | jq -r '.etag // empty')
    [ -z "$etag" ] || ordosw memory delete --scope project --key "$1" --etag "$etag" >/dev/null
    echo "memory $1 forgotten"
    ;;
dump)
    mkdir -p "$1"
    for key in $(ordosw memory list --scope project 2>/dev/null | jq -r '.items[]?.key'); do
        ordosw memory get --scope project --key "$key" | jq -r '"# \(.title // .key)\n\n\(.content.content // "")"' >"$1/$key.md"
    done
    ;;
search)
    ordosw knowledge search --scope project --mode hybrid --limit 8 "$*" 2>/dev/null \
        || ordosw knowledge search --scope project --mode text --limit 8 "$*"
    ;;
entries)
    ordosw knowledge list --scope project | jq -r '.items[]? | "\(.key)\t\(.title // "")\t\(.source.url // "")"'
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
    sed -n '2,19p' "$0"
    exit 2
    ;;
esac
