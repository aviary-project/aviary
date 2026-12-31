#!/bin/sh
# Copies the licenses and notices of Go and of the modules in a program to a directory, and
# lists there where the source of each module is:
#
#     go.sh PACKAGE VENDOR DIRECTORY
#
# VENDOR is the directory that go mod vendor has made.
set -eu
here=$(dirname "$0")
modules=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}' "$1")
modules=$(echo "$modules" | sort -u)
echo "$modules" | while read -r path _; do
	echo "$path $2/$path"
done | sh "$here/gather.sh" "$3"
echo "$modules" | sed 's|^\(.*\) \(.*\)$|https://pkg.go.dev/\1@\2|' > "$3/modules.txt"
mkdir -p "$3/go"
cp "$(go env GOROOT)/LICENSE" "$3/go/"
