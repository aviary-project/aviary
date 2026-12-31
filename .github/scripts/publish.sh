#!/usr/bin/env bash
# Publishes the images and the chart of a release, which the release workflow does once a
# maintainer has approved:
#
#     publish.sh <directory of what make release made>
#
# The registry has the images by their digests: they get the version as a tag. The chart, by
# which people install the version, follows them. It prints the digests of what it published
# as sha256sum does. What stopped midway can be run again.
set -euo pipefail
cd "$1"
registry=$(sed -n 's|^aviary-supervisor: \(.*\)/aviary-supervisor:.*|\1|p' images.yaml)
nobody=$(mktemp -d)
trap 'rm -rf "$nobody"' EXIT

# Checks that an address leads to a digest, also for someone without an account, and prints
# the digest.
published() {
	found=$(DOCKER_CONFIG=$nobody docker buildx imagetools inspect --format '{{.Manifest.Digest}}' "$1") ||
		{ echo "Not everyone can pull $1. Is its package public?" >&2; exit 1; }
	[ "$found" = "$2" ] || { echo "$1 is $found, and not $2" >&2; exit 1; }
	echo "${2#sha256:}  ${1%:*}"
}

while IFS=': ' read -r name image; do
	address=${image%@*}
	digest=${image#*@}
	docker buildx imagetools create --progress none --tag "$address" "$registry/$name@$digest" >&2
	published "$address" "$digest"
done < images.yaml

chart=$(echo aviary-*.tgz)
version=${chart#aviary-}
# Helm puts the time of the file into what it pushes, whose digest would be another each time.
touch --date "$(git log -1 --format=%cI)" "$chart"
digest=$(helm push "$chart" "oci://$registry/charts" 2>&1 | tee /dev/stderr | sed -n 's/^Digest: //p')
published "$registry/charts/aviary:${version%.tgz}" "$digest"
