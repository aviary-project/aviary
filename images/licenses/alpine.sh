#!/bin/sh
# Copies the licenses of the packages of the Alpine image that it runs in to a directory, and
# lists the packages there:
#
#     alpine.sh DIRECTORY PACKAGES
#
# PACKAGES is the image's /lib/apk/db/installed. Alpine leaves the licenses out of its
# packages. A text that names its copyright holders is beside this script, or in
# /usr/share/licenses, and the others are in Alpine's package spdx-licenses-text.
set -eu
texts=$(dirname "$0")
mkdir -p "$1"
awk -v RS= '{
	split("", of)
	for (i = split($0, lines, "\n"); i > 0; i--) of[substr(lines[i], 1, 1)] = substr(lines[i], 3)
	print of["o"] "\t" of["P"] "\t" of["V"] "\t" of["L"] "\t" of["U"]
}' "$2" | sort > "$1/packages.txt"
[ -s "$1/packages.txt" ] || { echo "$2 lists no packages" >&2; exit 1; }
while IFS='	' read -r origin _ _ license _; do
	own=
	for dir in "$texts/$origin" "/usr/share/licenses/$origin"; do
		[ ! -d "$dir" ] || { own=1; mkdir -p "$1/$origin"; cp "$dir"/* "$1/$origin/"; }
	done
	for id in $(echo "$license" | tr -d '()' | sed -E 's/ (AND|OR|WITH) / /g'); do
		if [ -s "/usr/share/spdx/text/$id.txt" ]; then
			cp "/usr/share/spdx/text/$id.txt" "$1/"
		elif [ -z "$own" ] && [ "$id" != Public-Domain ]; then
			echo "$origin comes without its license, $license: add it to images/licenses/$origin" >&2
			exit 1
		fi
	done
done < "$1/packages.txt"
