# Joins what the architectures have pushed of an image, each by its digest, to one image for
# all of them, pushes that by its digest alone too, and prints the digest:
#   sh join.sh <repository> <digest>...
# The labels are its annotations as well, which a registry shows of such an image.
set -eu
repository=$1
shift

# labels prints the standard labels of the image, a line each.
labels() {
	docker buildx imagetools inspect --format \
		'{{range $name, $value := .Image.Config.Labels}}{{println (print $name "=" $value)}}{{end}}' "$1" |
		grep '^org\.opencontainers\.image\.'
}

first=$(labels "$repository@$1")
for digest; do
	if [ "$(labels "$repository@$digest")" != "$first" ]; then
		echo "What the architectures have pushed of $repository is not of the same build" >&2
		exit 1
	fi
	shift
	set -- "$@" "$repository@$digest"
done
while IFS= read -r label; do
	set -- --annotation "index:$label" "$@"
done <<END
$first
END

index=$(docker buildx imagetools create --dry-run "$@")
joined=sha256:$(printf %s "$index" | openssl dgst -sha256 -r | cut -d ' ' -f 1)
docker buildx imagetools create --progress none --tag "$repository@$joined" "$@" >&2
echo "$joined"
