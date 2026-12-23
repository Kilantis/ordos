#!/usr/bin/env bash
# Use a dedicated factory with no pending intents or concurrent memory writers.
# Runs real agents, updates project memory and the watermark, and retains notes.
set -euo pipefail

bulk=25
case "${1:-}" in
  --full) bulk=105 ;;
  --check) ;;
  -h|--help)
    echo "Usage: $0 [--full|--check]"
    echo "Use an authenticated ordos CLI on an isolated factory. Requires jq."
    echo "Set ORDOS_BIN to select an executable. Otherwise use PATH or the local build."
    echo "--check verifies read access without creating notes or starting runs."
    echo "Creates 3 intents plus 25 more (105 with --full). Runs real agents."
    echo "Project changes, source notes and the workflow watermark persist."
    exit 0 ;;
  "") echo "Run with 25 intents";;
  *) echo "Unknown option: $1" >&2; exit 2 ;;
esac
(( $# <= 1 )) || exit 2
fail() { echo "FAIL: $*" >&2; exit 1; }

command -v jq >/dev/null || fail "Install jq to run this test."
cli=${ORDOS_BIN:-ordos}
if ! command -v "$cli" >/dev/null; then
  [[ -z ${ORDOS_BIN:-} ]] || fail "Cannot execute ORDOS_BIN=$cli"
  root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)
  arch=$(uname -m)
  case "$arch" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
  esac
  cli="$root/build/$(uname -s | tr '[:upper:]' '[:lower:]')-$arch/ordos/bin/ordos"
  [[ -x $cli ]] || fail "ordos missing from PATH and $cli. Set ORDOS_BIN to the CLI executable."
fi
echo "CLI: $cli"
if [[ ${1:-} == --check ]]; then
  "$cli" memories list --scope project --limit 1 >/dev/null || fail "Cannot list project memories."
  "$cli" run list --workflow dreaming-batch --limit 1 >/dev/null || fail "Cannot list runs."
  echo "PASS: project memories and runs are readable."
  exit 0
fi
dir=$(mktemp -d)
prefix="rooms-$(date +%s)$RANDOM"
echo "Reports: $dir"
echo "Creating synthetic memories under $prefix and running real agents."
trap 'echo "Failure at line $LINENO. See $dir" >&2' ERR
note() {
  local verb=$1 id=$2 key=$3
  shift 3
  "$cli" memories "$verb" --scope element --element-type intent \
    --element-id "$id" --key "$key" "$@"
}

# Keep the server revision and content for comparison after consolidation.
write_note() {
  local id=$1 key=$2 body=$3
  shift 3
  printf '%s\n' "$body" | note put "$id" "$key" --title "Booking $key" --file - "$@" >/dev/null
  note get "$id" "$key" | jq -e '{etag, content: .content.content}' > "$dir/$id.$key.json"
}

check_sources() {
  local file name
  for file in "$dir"/"$prefix"*.json; do
    name=${file##*/}
    name=${name%.json}
    note get "${name%.*}" "${name##*.}" | jq -e '{etag, content: .content.content}' | diff -u "$file" -
  done
  echo "Source revisions and contents unchanged."
}

snapshot() {
  "$cli" memories list --scope project | jq -S . > "$dir/$1.json"
}

# The first job may inherit a watermark from an earlier run on this factory.
# After that, every job must resume at the exact timestamp we observed.
watermark=
check_selection() {
  local log=$1 pending=$2 line previous
  line=$(awk '/^[[:space:]]*[0-9]+ intent\(s\) with notes changed/ {sub(/^[[:space:]]*/, ""); print; exit}' "$log")
  local pattern='^([0-9]+) intent\(s\) with notes changed( after ([^ ]+))?\.$'
  [[ $line =~ $pattern ]] || fail "Missing or malformed selection in $log: $line"
  previous=${BASH_REMATCH[3]:-}
  [[ ${BASH_REMATCH[1]} == "$pending" ]] || fail "Expected $pending pending intents in $log, got: $line"
  [[ -z $watermark || $previous == "$watermark" ]] ||
    fail "Expected watermark $watermark in $log, got: ${previous:-none}"
}

# Each expected row describes an intent, its active notes and its changed notes.
batch() {
  local stage=$1 expected=$2 pending=$3 base="$dir/$1" run state deadline job log count latest
  echo "=== $stage ==="
  "$cli" run start dreaming-batch --element dreaming --id batch | tee "$base.start"
  run=$(awk '$1=="run" {print $2; exit}' "$base.start")
  [[ -n $run ]] || fail "No run ID"
  deadline=$((SECONDS + 7500))
  while :; do
    "$cli" run show "$run" > "$base.run"
    state=$(awk '$1=="state" {print $2; exit}' "$base.run")
    case $state in
      succeeded|failed|cancelled) break ;;
      queued|running|paused) ;;
      *) fail "Unknown run state for $run" ;;
    esac
    (( SECONDS < deadline )) || fail "Timeout. Run $run may still be active."
    sleep 5
  done
  "$cli" run jobs "$run" --limit 50 | tee "$base.jobs"
  "$cli" run events "$run" --limit 100 > "$base.events"
  : > "$base.actual"
  awk '$2=="dream" {print $3, $1}' "$base.jobs" | sort -n > "$base.order"
  while read -r entry job; do
    log="$base.$entry.$job.log"
    "$cli" log "$run" "$job" > "$log"
    if [[ $state != succeeded ]]; then tail -30 "$log" >&2; continue; fi
    grep -E '^[[:space:]]*([0-9]+ intent\(s\)|intent/|Watermark moved to )' "$log" || true
    check_selection "$log" "$pending"
    count=$((pending > 20 ? 20 : pending))
    awk '$1 ~ /^intent\// && $3=="note(s)," && $5=="changed," {
      sub(/^intent\//,"",$1); sub(/:$/,"",$1); print $1,$2,$4
    }' "$log" > "$log.rows"
    [[ $(wc -l < "$log.rows") -eq $count ]] || fail "Expected $count intents in $log"
    cat "$log.rows" >> "$base.actual"
    if (( count )); then
      latest=$(awk '$1 ~ /^intent\// && $5=="changed," {t=$NF} END {print t}' "$log")
      [[ -n $latest ]] && grep -Fxq "Watermark moved to $latest." <(sed 's/^[[:space:]]*//' "$log") ||
        fail "Missing or incorrect watermark in $log"
      watermark=$latest
    elif grep -Eq '^\$ code-agent\.sh|^[[:space:]]*Watermark moved to ' "$log"; then
      fail "Idle job ran the agent or advanced the watermark"
    fi
    pending=$((pending-count))
  done < "$base.order"
  [[ $state == succeeded ]] || fail "Run $run ended in $state"
  [[ $(wc -l < "$base.order") -eq $((expected ? (expected+19)/20 : 1)) ]] || fail "Unexpected job count"
  diff -u "$base.expected" "$base.actual"
  echo "PASS: $stage"
}

echo " run  start  : $dir "
snapshot before
a=$prefix-1 b=$prefix-2 c=$prefix-3
echo " run  snapshot ok  : $dir "

write_note "$a" pitfalls "Reject checkout dates before or equal to checkin on the server." --create
write_note "$a" decisions "Store booking timestamps in UTC and convert for display only." --create
write_note "$b" pitfalls "Both booking creation and updates must enforce checkout after checkin." --create
write_note "$b" review "Test equal, reversed and valid booking intervals." --create
write_note "$c" pitfalls "Share one booking interval validator between create and update." --create
write_note "$c" decisions "Persist timestamps in UTC and convert to local time only in the UI." --create
printf '%s 2 2\n' "$a" "$b" "$c" > "$dir/initial.expected"
batch initial 3 3
snapshot consolidated
diff -u "$dir/before.json" "$dir/consolidated.json" || [[ $? == 1 ]]
check_sources

: > "$dir/idle.expected"
batch idle 0 0
etag=$(jq -er .etag "$dir/$b.review.json")
write_note "$b" review "Also test updates across a daylight saving transition in Europe/Paris." --etag "$etag"
echo "$b 2 1" > "$dir/update.expected"
batch update 1 1
check_sources

for ((i=1; i<=bulk; i++)); do
  id=$prefix-$((100+i))
  write_note "$id" pitfalls "Prevent duplicate reservations by checking availability inside the booking transaction." --create
  echo "$id 1 1" >> "$dir/bulk.expected"
done
if (( bulk > 100 )); then
  tail -n +101 "$dir/bulk.expected" > "$dir/remainder.expected"
  sed -i '101,$d' "$dir/bulk.expected"
  batch bulk 100 "$bulk"
  batch remainder 5 5
else
  batch bulk "$bulk" "$bulk"
fi
: > "$dir/final.expected"
batch final 0 0
check_sources
snapshot after
echo "PASS. Review project memory changes and agent summaries in $dir."
