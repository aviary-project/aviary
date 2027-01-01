---
title: Development
description: What you need to build Aviary from source, and how to try a change.
---

For most changes, you need a few tools and no Kubernetes cluster.

## What you need

You always need `make`. The rest depends on what you change:

| You change | You need |
| --- | --- |
| The Supervisor or the CLI | Docker. Go runs in a container. |
| The app | Node.js |
| The documentation | Node.js and Docker |
| The runner | Linux, Docker, Node.js, and Rust through rustup, which installs the right version |
| The chart, or anything in a local cluster | Docker, kind, `kubectl`, Helm, `jq`, `curl` and `openssl` |

The [quick start](../start/quick-start.md#before-you-start) names the versions of
kind and Helm. On Windows, work in WSL.

## Try a change

To check your setup, run the tests of the part that you want to change, such as
the Supervisor:

```bash
make test-supervisor
```

[Testing](./testing.md#what-to-run) lists the targets of the other parts.

`make cli` builds the CLI as `.out/aviary`. It works with any installation.

## The local cluster

```bash
make cluster-up images deploy app cli
```

This builds everything, and installs Aviary with the app in a kind cluster. The
first run takes several minutes. The cluster uses about 8 GiB of memory.

`make` prints the address of the app, which opens without a sign-in.
[Create an agent](../start/quick-start.md#create-an-agent) there, or with the CLI.
If you have no model, use the mock model server of the tests. It follows the
instructions in your messages, such as `say hello` or `run ls`:

```bash
kubectl apply --filename test/e2e/mock-llm.yaml
printf mock-llm-key > .out/mock.key
.out/aviary providers create mock --api-key-file .out/mock.key \
  --url http://mock-llm.aviary-e2e.svc.cluster.local/v1
.out/aviary agents create helper --sandbox codex --provider mock --model mock
.out/aviary chat helper --message "say hello"
```

After a change, run `make images deploy` again, or `make app` for the app. Test a
changed runner or harness image in a new session, since a sandbox that is awake
keeps the old one. To add the harness of an example, such as OpenCode, pass
`HARNESSES="codex opencode"` to both targets.

Other targets add dashboards, a secret store or an identity provider to the cluster,
and `make cluster-down` deletes it. The comments in the `Makefile` describe them.

## The app

```bash
make app-dev
```

This serves the app with an example installation, and reloads it when you save a
file. To use the local cluster instead, pass the address of the app there:

```bash
make app-dev AVIARY_API=http://localhost:8082
```

If you have added the identity provider, also pass `AVIARY_CLIENT_ID=aviary-app`.

## Mirrors

If your network does not reach the servers that `make` downloads from, name mirrors
in `.env` at the root of the repository, as `NAME=value` without quotes. The comments
in the `Makefile` list the variables. A mirror has to serve images unchanged, since
the repository pins most of them by digest.
