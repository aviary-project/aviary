#!/bin/sh
# Copies the licenses and notices of packages to a directory:
#
#     gather.sh DIRECTORY
#
# It reads a line for each package: its name, and the directory that it is in, if there is
# one. The license of a package that comes without it is in a directory of its name beside
# this script. The build fails if a package has none there either.
set -eu
texts=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$1"
to=$(cd "$1" && pwd)

# licenses DIRECTORY [OPTION...]: finds them in the directory, with the options of find.
licenses() {
	cd "$1"
	shift
	find . "$@" -type f \( -iname 'licen[cs]e*' -o -iname 'unlicense*' -o -iname 'copying*' -o -iname 'copyright*' -o -iname 'notice*' \) \
		! -name '*.go' ! -name '*.rs' ! -name '*.[jt]s' ! -name '*.[cm][jt]s' ! -name '*.json' ! -name '*.map'
}

any=
while read -r name dir; do
	any=1
	own=
	if [ -n "$dir" ]; then
		own=$(licenses "$dir" -maxdepth 1)
		files=$(licenses "$dir")
		[ -z "$files" ] || (mkdir -p "$to/$name" && cd "$dir" && echo "$files" | tr '\n' '\0' | xargs -0 cp --parents -t "$to/$name")
	fi
	[ -z "$own" ] || continue
	[ -d "$texts/$name" ] || { echo "$name comes without its license: add it to images/licenses/$name" >&2; exit 1; }
	mkdir -p "$to/$name"
	cp "$texts/$name"/* "$to/$name/"
done
[ -n "$any" ] || { echo "no packages were named" >&2; exit 1; }
