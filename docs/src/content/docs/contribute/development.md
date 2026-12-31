---
title: Development environment
description: How to build and run Aviary from a checkout in a local cluster, and see your changes in it.
---

## What you need

You need [Docker](https://docs.docker.com/get-docker/),
[kind](https://kind.sigs.k8s.io) 0.33 or later, `kubectl`,
[Helm](https://helm.sh) 4, `make`, `curl`, `jq` and `openssl`. Go runs in a
container, so the host needs no Go toolchain. `make lint`, `make test` and
`make test-harness` also need Rust, which rustup installs at the version in
`runner/rust-toolchain.toml`, and Node.js, as the documentation and the app
do.

In a network that does not reach the public registries, see
[Mirrors](../operate/mirrors.md).

## The local cluster

```bash
make cluster-up images deploy cli
```

This takes several minutes the first time, most of them to build the harness
images. The cluster has three nodes, and uses about 8 GiB of memory with a few
conversations. Then register an agent and talk to it as in the
[quick start](../start/quick-start.md#register-an-agent), with `.out/aviary` as the
command. A model server on your machine is at its usual address there, such as
`http://localhost:11434/v1`.

| Target | Does |
| --- | --- |
| `make cluster-up` | Creates the kind cluster `aviary`, unless it exists, with a registry for the harness and runner images. |
| `make build` | Builds the images: the Supervisor, the runner, the harnesses and the mock model server. |
| `make images` | Builds the images and loads them into the cluster, and pushes the harness and runner images to its registry. It writes their digests to `.out/<cluster>-harnesses.yaml`. |
| `make deploy` | Installs the chart with `hack/kind/values.yaml` and the digests, creates the space `default`, and copies the gVisor releases into the chart's store. The API is then at http://localhost:8080, and the last line prints its [master key](../operate/sign-in.md#master-keys). |
| `make space FILE=<file>` | Applies a file that [declares a space](../operate/spaces.md#declaring-a-space), such as `hack/kind/example-space.yaml`. With `PRUNE=1`, it also deletes what was applied to the space before and is not in the file, an agent with its sessions. |
| `make cli` | Builds the `aviary` command for this machine as `.out/aviary`. |
| `make cluster-stop` | Stops the cluster and keeps its data. |
| `make cluster-start` | Starts the stopped cluster again. |
| `make cluster-down` | Deletes the cluster, with its sessions and their sandboxes. |

After a change, `make images deploy` builds and installs the images again.
The Supervisors restart if their image changed, and sessions use a changed
harness image or runner once they [wake](../operate/upgrades.md#sandboxes).
`make deploy VALUES=<file>` adds values files of your own, separated by
spaces, and `CLUSTER=<name>` works on another cluster than `aviary`.

`make chart` packages the chart as `.out/dist/aviary-<version>.tgz`, with
Agent Substrate rendered from its release's manifests and the patches in
`deploy/substrate`.

`make release REGISTRY=registry.example.com/aviary` makes a release of your own:
it builds the images for amd64 and arm64, pushes them to the registry, and leaves
the chart that installs them, the manifest of the app and the `aviary` command in
`.out/dist`. Docker's own builder cannot push images for two architectures:
`docker buildx create --use` makes one that can. It also has to
[emulate](https://docs.docker.com/build/building/multi-platform/#qemu) the
architecture that your machine is not of, as with Docker Desktop it does.

You can add more to the cluster:

| Target | Installs |
| --- | --- |
| `make grafana` | [Prometheus](https://prometheus.io), which scrapes the metrics of Aviary and Agent Substrate; [Loki](https://grafana.com/oss/loki/) and [Alloy](https://grafana.com/oss/alloy/), which collect their logs; and [Grafana](https://grafana.com) with the dashboards in `deploy/grafana`, at http://localhost:3000. |
| `make headlamp` | [Headlamp](https://headlamp.dev), a web UI for the cluster's resources, logs and events, at http://localhost:4466. |
| `make openbao` | [OpenBao](https://openbao.org) in dev mode, a secret store for the spaces, at `http://openbao.openbao.svc.cluster.local:8200` in the cluster, with its root token in the Secret `openbao-root` of the namespace `openbao`. |
| `make keycloak` | [Keycloak](https://www.keycloak.org), with a realm of test users, at http://keycloak.localhost:8081, and has the callers of the installed Aviary [sign in](../operate/sign-in.md) with its tokens. |
| `make app` | The app, built from `app/`, at http://localhost:8082, on the cluster's API. It [has the master key](../operate/sign-in.md#the-app), so it opens without signing in. |

### Sign-in with the local Keycloak

`make keycloak` installs Aviary again with the values in
`hack/kind/keycloak-values.yaml`, after `make deploy`, which installs it
without an identity provider. Each user's password is its name: alice administers the
installation, and in the space `default` bob is an editor and carol a user.
dave has no role. Sign in as one of them on the page that this shows:

```bash
.out/aviary login
```

A script can get a token of the client `aviary` instead:

```bash
curl -s http://keycloak.localhost:8081/realms/aviary/protocol/openid-connect/token \
  -d grant_type=password -d client_id=aviary -d username=bob -d password=bob |
  jq -r .access_token > .out/token
.out/aviary --token-file .out/token whoami
```

Tokens last an hour. The realm is in `hack/kind/keycloak.yaml`, and Keycloak
imports it each time it starts, with what changed since lost.

## Keep the data of the cluster

To have a new cluster continue with the data of the last one, set `DATA` to
a directory on your machine: in `.env`, a file at the root of the repository
that Git ignores, or on the command line of every `make`.

```bash
DATA=/home/me/aviary-data
```

`make cluster-up` then keeps the database and the snapshots in that
directory, and a new cluster created with it has the agents and sessions of
the last one. Apply the namespaces of its
[declared spaces](../operate/spaces.md#declaring-a-space) again, with what was
in them. A turn that is running when the cluster stops does not continue. A
cluster created without `DATA` cannot be given it later.

## The app

```bash
make app-dev
```

This serves the app from `app/` at http://localhost:5173, and reloads it
when a file is saved. The app shows an example installation, so it needs no
cluster. To use the local cluster, give the address of the app that `make app`
installed there, which adds the master key:

```bash
make app-dev AVIARY_API=http://localhost:8082
```

After `make keycloak`, the app has you sign in. Name the client that the
local Keycloak has for it:

```bash
make app-dev AVIARY_API=http://localhost:8082 AVIARY_CLIENT_ID=aviary-app
```

Without `AVIARY_CLIENT_ID`, the app signs people in with the client of
`auth.cli`.

`make app-lint` checks the app's formatting, lints it and checks its types,
and `make app-test` runs its tests. `npm run format` in `app/` fixes the
formatting. `make app-test-server` tests the server of the app's image,
which `make app` installs.

## The code

- **Generated code.** `make sqlc` generates the Go code of the database
  queries; `make lint` checks that it is up to date.
- **Style.** `make lint` runs `gofmt`, `go vet`, `cargo fmt` and `clippy`.
- **Comments** say why the code is as it is, the contract that it keeps, or
  what a setting does, in a sentence or two. They do not tell the history of
  the code.
