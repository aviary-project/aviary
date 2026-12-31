#!/usr/bin/env bash
# Does with a release what the quick start has people do: installs the package of its chart,
# without any value, and has a conversation with an agent through its command:
#
#     install.sh <package of the chart> <archive of the command>
#
# make e2e-install runs it in a new cluster with the mock model server.
set -euo pipefail
package=$1
archive=$2
home=$(mktemp -d)
trap 'rm -rf "$home"' EXIT
export XDG_CONFIG_HOME=$home

helm install aviary "$package" --namespace aviary-system --create-namespace --wait --timeout 10m
tar --extract --gzip --file "$archive" --directory "$home" aviary
aviary=$home/aviary

# Every part is of the version of the chart.
version=$(helm show chart "$package" | sed -n 's/^appVersion: //p')
for said in "$("$aviary" --version)" \
	"$(kubectl --namespace aviary-system exec deployment/aviary-supervisor -- /aviary-supervisor --version)"; do
	[ "${said##* }" = "$version" ] || { echo "The chart is of $version, and not what says \"$said\"" >&2; exit 1; }
done

printf mock-llm-key > "$home/key"
"$aviary" spaces create default
"$aviary" providers create models --url http://mock-llm.aviary-e2e.svc.cluster.local/v1 --api-key-file "$home/key"
"$aviary" agents create helper --sandbox codex --provider models --model mock
answer=$("$aviary" chat helper --message "say hello from $version")
[ "$answer" = "hello from $version" ] || { echo "The agent answered \"$answer\"" >&2; exit 1; }
echo "$version is installed, and the agent answers."
