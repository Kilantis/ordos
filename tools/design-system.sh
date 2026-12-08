#!/usr/bin/env bash
# Copy Sienna, the shared design system, into design-system/ and check the copy.
set -euo pipefail

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
target="$here/design-system"
repository="${DESIGN_SYSTEM_REPOSITORY:-https://github.com/Kilantis/sienna.git}"
# The files of Sienna the interface builds with.
copied=(src LICENSE NOTICE)

usage() {
	cat <<TEXT
Usage: ./run.sh design-system sync [PATH | --ref REF]
       ./run.sh design-system check

  sync         copy the Sienna checkout at PATH, ../sienna by default, with its
               uncommitted changes
  sync --ref   copy REF (a branch, tag or commit) of $repository
  check        verify that design-system/ is the copy recorded in
               design-system/SOURCE

design-system/ is committed. Change Sienna, then sync; do not edit the copy.
DESIGN_SYSTEM_REPOSITORY overrides the repository that --ref reads.
TEXT
}

# contentHash prints one hash of every copied file's path and content.
contentHash() {
	(cd "$1" && find "${copied[@]}" -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1)
}

# install replaces design-system/ with the files in $1 and records their origin.
install() {
	local tree="$1" origin="$2" hash
	hash="$(contentHash "$tree")"
	cat >"$tree/SOURCE" <<TEXT
Copied from Sienna by ./run.sh design-system sync. Do not edit these files:
change Sienna, then run the command again.

origin: $origin
content: $hash
TEXT
	rm -rf "$target"
	mv "$tree" "$target"
	echo "design-system/ now holds Sienna $origin"
}

syncLocal() {
	local source="$1" work commit origin
	source="$(cd -- "$source" && pwd)" || { echo "no Sienna checkout at $1" >&2; return 1; }
	commit="$(git -C "$source" rev-parse HEAD)"
	origin="$commit"
	if [ -n "$(git -C "$source" status --porcelain -- "${copied[@]}")" ]; then
		origin="$commit with local changes"
	fi
	work="$(mktemp -d "${TMPDIR:-/tmp}/sienna.XXXXXXXX")"
	mkdir "$work/out"
	# Tracked and untracked files that Git does not ignore.
	if ! (cd "$source" && git ls-files -co --exclude-standard -z -- "${copied[@]}" |
		while IFS= read -r -d '' file; do
			if [ -f "$file" ]; then printf '%s\0' "$file"; fi
		done | tar --null -T - -cf -) | tar -xf - -C "$work/out"; then
		rm -rf "$work"
		echo "could not copy Sienna from $source" >&2
		return 1
	fi
	install "$work/out" "$origin"
	rm -rf "$work"
}

syncRef() {
	local ref="$1" work commit
	work="$(mktemp -d "${TMPDIR:-/tmp}/sienna.XXXXXXXX")"
	if ! {
		git -C "$work" init -q &&
			git -C "$work" fetch -q --depth 1 "$repository" "$ref" &&
			commit="$(git -C "$work" rev-parse FETCH_HEAD)" &&
			mkdir "$work/out" &&
			git -C "$work" archive FETCH_HEAD -- "${copied[@]}" | tar -x -C "$work/out"
	}; then
		rm -rf "$work"
		echo "could not fetch $ref from $repository" >&2
		return 1
	fi
	install "$work/out" "$commit"
	rm -rf "$work"
}

check() {
	local recorded actual
	recorded="$(sed -n 's/^content: //p' "$target/SOURCE" 2>/dev/null)"
	if [ -z "$recorded" ]; then
		echo "design-system/SOURCE is missing; run ./run.sh design-system sync" >&2
		return 1
	fi
	actual="$(contentHash "$target")"
	if [ "$actual" != "$recorded" ]; then
		cat >&2 <<TEXT
design-system/ differs from the Sienna copy recorded in design-system/SOURCE.
It is a copy of Sienna: make the change in Sienna, then run
./run.sh design-system sync.
TEXT
		return 1
	fi
	echo "design-system/ matches Sienna $(sed -n 's/^origin: //p' "$target/SOURCE")"
}

case "${1:-}" in
sync)
	case "${2:-}" in
	--ref)
		[ -n "${3:-}" ] || { usage >&2; exit 1; }
		syncRef "$3"
		;;
	"") syncLocal "$here/../sienna" ;;
	*) syncLocal "$2" ;;
	esac
	;;
check) check ;;
-h | --help | help) usage ;;
*)
	usage >&2
	exit 1
	;;
esac
