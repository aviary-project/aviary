---
title: Quick start
description: Install Aviary in a Kubernetes cluster on your machine, register an agent and talk to it.
---

The quick start installs Aviary, with Agent Substrate, in a
[kind](https://kind.sigs.k8s.io) cluster on your machine. To build Aviary from
source instead, see [Development environment](../contribute/development.md).

## Before you start

You need [Docker](https://docs.docker.com/get-docker/) with 4 CPUs and 8 GiB of
memory, kind 0.33 or later, `kubectl`, and [Helm](https://helm.sh) 4.

You also need a model: an endpoint with OpenAI's Responses API and its key,
such as OpenAI's own or an AI gateway. For an endpoint that has only Chat
Completions, add [OpenCode](../operate/harness-images.md#opencode), and use its
sandbox `opencode` in place of `codex` below.

## Install Aviary

```bash
kind create cluster
```

```bash
helm install aviary oci://ghcr.io/aviary-project/charts/aviary \
  --namespace aviary-system --create-namespace --wait --timeout 10m
```

Then get the `aviary` command, on Linux or macOS with:

```bash
system=$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fsSL "https://github.com/aviary-project/aviary/releases/latest/download/aviary_$system.tar.gz" | tar -xzf - aviary
sudo mv aviary /usr/local/bin/
```

For Windows, the [latest release](https://github.com/aviary-project/aviary/releases/latest)
has a zip archive. The command reaches Aviary through your current kubeconfig
context, as `kubectl` does.

Create a [space](../operate/spaces.md) for your agents:

```bash
aviary spaces create default
```

## Register an agent

Tell Aviary where your model is. The key is read from a file, so that it
stays out of your shell history:

```bash
aviary providers create models --url https://api.openai.com/v1 --api-key-file ~/openai.key
```

A model server on your machine [works too](../use/model-providers.md#a-model-on-the-local-machine).

Describe the agent: a model of the provider, its instructions, and the sandbox
that it runs in, which has its harness.

```bash
aviary agents create helper --sandbox codex --provider models --model gpt-5.2 --instructions "Answer briefly."
```

## Talk to it

```bash
aviary chat helper
```

Each line that you write is a message, and the answer streams back. The
first message begins a session in a sandbox of its own and prints its ID. Its
answer takes longer, since the cluster downloads the sandbox's image first, a
few hundred megabytes. `--session` continues the session later, even after its
sandbox has slept. Ctrl-C stops the agent's turn, and Ctrl-D ends the
conversation.

## Open the app

The app is a web UI for agents and conversations:

```bash
kubectl apply --filename https://github.com/aviary-project/aviary/releases/latest/download/aviary-app.yaml
```

```bash
kubectl --namespace aviary-system port-forward service/aviary-app 8082:80
```

Open http://localhost:8082, and sign in with the installation's
[master key](../operate/sign-in.md#master-keys):

```bash
kubectl --namespace aviary-system get secret aviary-master-key --output jsonpath='{.data.key}' | base64 --decode
```

## Call it from your code

Your applications and other agents call the agent over A2A, with any A2A client
or SDK. For those on your machine, forward a port to the API:

```bash
kubectl --namespace aviary-system port-forward service/aviary-supervisor 8080:80
```

The agent is then at `http://localhost:8080/a2a/spaces/default/agents/helper`.
Give each application a [key](../operate/sign-in.md#keys-of-a-space) of its own,
which this makes:

```bash
aviary keys create my-app --role user
```

[Call it](../use/agents.md#call-it) has examples in Python and `curl`.

## Clean up

```bash
kind delete cluster
```

## Next

- [How it works](./how-it-works.md): the parts behind a conversation.
- [MCP servers](../use/mcp-servers.md): give the agent tools.
- [Installation](../operate/installation.md): install Aviary on a cluster of
  your own.
