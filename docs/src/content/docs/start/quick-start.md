---
title: Quick start
description: Install Aviary on your own computer, create an agent and talk to it.
---

Install Aviary in a small Kubernetes cluster on your own computer, create an agent,
and talk to it in your browser.

## Before you start

You need:

- [Docker](https://docs.docker.com/get-docker/) with 4 CPUs and 8 GiB of memory
- [kind](https://kind.sigs.k8s.io) 0.33 or later, to run Kubernetes in Docker
- [kubectl](https://kubernetes.io/docs/tasks/tools/)
- [Helm](https://helm.sh) 4
- A model with OpenAI's Responses API: an API key for OpenAI or another provider, or
  a model server on your own computer, such as Ollama 0.13.3 or later

## Install

```bash
kind create cluster
```

If you use a model server on your own computer, add `--set egress.localhost=<address>`
to the next command, with the
[address of your computer](../use/model-providers.md#use-a-model-on-your-computer):

```bash
helm install aviary oci://ghcr.io/aviary-project/charts/aviary --namespace aviary-system --create-namespace --wait --timeout 10m
```

This can take up to 10 minutes. If Helm times out,
[find the reason](../operate/troubleshooting.md#the-installation-times-out).

Then install the app, and wait until it runs:

```bash
kubectl apply --filename https://github.com/aviary-project/aviary/releases/latest/download/aviary-app.yaml
```

```bash
kubectl --namespace aviary-system rollout status deployment/aviary-app
```

## Open the app

Print the master key, which signs you in as the administrator:

```bash
kubectl --namespace aviary-system get secret aviary-master-key --output go-template='{{.data.key | base64decode | println}}'
```

Forward a port to the app, and keep this command running while you use it:

```bash
kubectl --namespace aviary-system port-forward service/aviary-app 8082:80
```

Open http://localhost:8082 and sign in with the key. To come back later, run the
last command again.

## Create an agent

1. Choose **New space** and name it `default`. A space holds your agents and what
   they use.
2. Open **Connections** and choose **New provider**. Enter a name and the URL of the
   model's API, such as `https://api.openai.com/v1`. Set **Key** to **Secret**, paste
   your key and choose **Register**.
3. Open **Agents** and choose **New agent**. Name it `helper`, enter a model of your
   provider, such as `gpt-5.2`, and choose **Register**.
4. Choose **New chat** and write a message.

The first answer can take a few minutes, because the cluster first downloads the
image of the sandbox.

The agent runs commands and changes files in its sandbox without asking you. By
default, it can also open every website, and web servers in your own network, until
you [limit the allowed hosts](../operate/egress.md#allowed-hosts).

## Clean up

```bash
kind delete cluster
```

This deletes Aviary with all agents, conversations and files.

## Next

- [Conversations](../use/conversations.md): exchange files with the agent, and
  learn what it keeps.
- [MCP servers](../use/mcp-servers.md): give the agent tools.
