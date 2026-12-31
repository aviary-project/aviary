#!/usr/bin/env bash
# Does with a release what the quick start has people do: installs the package of its chart,
# without any value, has a conversation with an agent through its command, and opens its app.
# Then it removes the installation as operate/installation.md does:
#
#     install.sh <package of the chart> <archive of the command> <manifest of the app>
#
# make e2e-install runs it in a new cluster with the mock model server.
set -euo pipefail
package=$1
archive=$2
app=$3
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

# The app serves its page, and passes requests on to the API.
kubectl apply --filename "$app"
kubectl --namespace aviary-system rollout status deployment/aviary-app --timeout 2m
served=/api/v1/namespaces/aviary-system/services/aviary-app:http/proxy
kubectl get --raw $served/ | grep '<title>Aviary</title>'
kubectl get --raw $served/v1/auth | grep '"issuers"'

kubectl --namespace aviary-runtime delete workerpools.ate.dev --all
kubectl --namespace aviary-runtime wait pods --all --for delete --timeout 10m
kubectl delete sandboxconfigs.ate.dev --all
helm uninstall aviary --namespace aviary-system --wait
echo "$version was installed, the agent and the app answered, and it is gone."
