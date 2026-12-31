#!/bin/sh
# Builds ordos-factory-ordos-squo: the Factory's ordos image with ordosd linked
# to squo, for `bench.py --database squo`. SQUO_DIR names the squo checkout,
# ../squo-internal next to this repository by default. Its tracked and
# untracked files that git does not ignore are the build's squo sources.
set -eu
root=$(cd "$(dirname "$0")/../../.." && pwd)
squo=$(cd "${SQUO_DIR:-$root/../squo-internal}" && pwd)
revision=$(git -C "$squo" rev-parse HEAD)
if [ -n "$(git -C "$squo" status --porcelain)" ]; then
	revision="$revision-modified"
fi

sources=$(mktemp -d)
trap 'rm -rf "$sources"' EXIT
git -C "$squo" ls-files -z --cached --others --exclude-standard |
	(cd "$squo" && tar --null --files-from=- --ignore-failed-read -cf -) |
	tar -xf - -C "$sources"

docker build \
	-f "$root/examples/factory/ordos/Dockerfile" \
	--build-context squo="$sources" \
	--build-arg SQUO_SOURCE=squo \
	--build-arg ORDOS_BUILD_TAGS=squo,squo_external \
	--label "com.kilantis.squo.revision=$revision" \
	-t ordos-factory-ordos-squo \
	"$root"
echo "ordos-factory-ordos-squo: squo $revision"
