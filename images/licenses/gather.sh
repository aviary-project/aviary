#!/bin/sh
# Copies the licenses and notices of packages to a directory:
#
#     gather.sh DIRECTORY
#
# It reads a line for each package: its name, and the directory that it is in, if there is
# one. The build fails if a package comes without its license, or with one that is not
# allowed. A person then decides, and puts the license under which Aviary has the package
# into a directory of its name beside this script.
set -eu
texts=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$1"
to=$(cd "$1" && pwd)

# Words of each license that is allowed: Apache-2.0, MIT, BSD, ISC, MPL-2.0 and Zlib.
allowed="Apache License,? Version 2\.0\
|Permission is hereby granted, free of charge, to any person obtaining a copy\
|Redistribution and use .{0,60}in source and binary forms\
|Permission to use, copy, modify, and(/or)? distribute this software\
|Mozilla Public License,? [Vv]ersion 2\.0\
|provided 'as-is', without any express or implied"
# Words of others, with which a package is not allowed whatever else it comes with. Some name
# an allowed license as the one that they turn into later.
refused='GNU (AFFERO |LESSER |LIBRARY )?GENERAL PUBLIC LICENSE|Commons Clause|(Business|Functional) Source License'

# saying DIRECTORY WORDS: of the files that it reads, those in which the words are.
saying() {
	while read -r file; do
		if tr -s '[:space:]*#' ' ' < "$1/$file" | grep -Eq "$2"; then echo "$file"; fi
	done
}

any=
while read -r name dir; do
	any=1
	files=
	if [ -n "$dir" ]; then
		files=$(cd "$dir" && find . -type f \
			\( -iname 'licen[cs]e*' -o -iname 'unlicense*' -o -iname 'copying*' -o -iname 'copyright*' -o -iname 'notice*' \) \
			! -name '*.go' ! -name '*.rs' ! -name '*.[jt]s' ! -name '*.[cm][jt]s' ! -name '*.json' ! -name '*.map')
	fi
	mkdir -p "$to/$name"
	[ -z "$files" ] || (cd "$dir" && echo "$files" | tr '\n' '\0' | xargs -0 cp --parents -t "$to/$name")
	if [ -d "$texts/$name" ]; then
		cp "$texts/$name"/* "$to/$name/"
		continue
	fi
	# Its own is at its root, and is no notice. What is further in is that of a part of it.
	own=$(echo "$files" | sed -n -e '/^\.\/[Nn][Oo][Tt][Ii][Cc][Ee]/d' -e '/^\.\/[^/]*$/p')
	[ -n "$own" ] || { echo "$name comes without its license: see images/licenses/README.md" >&2; exit 1; }
	if [ -z "$(echo "$own" | saying "$dir" "$allowed")" ] || [ -n "$(echo "$files" | saying "$dir" "$refused")" ]; then
		echo "$name has a license that is not allowed: see images/licenses/README.md" >&2
		exit 1
	fi
done
[ -n "$any" ] || { echo "no packages were named" >&2; exit 1; }
