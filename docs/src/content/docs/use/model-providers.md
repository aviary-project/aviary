---
title: Model providers
description: Connect agents to the models of OpenAI, an AI gateway or a model server on your own computer.
---

A model provider is an endpoint that serves models, such as OpenAI's API, an AI
gateway or a model server on your own computer. Add and change providers in the app,
under **Connections**, or with the [`aviary` command](./command-line.md).

The provider needs the API that the agent's harness uses. For the built-in `codex`
sandbox, that is OpenAI's Responses API. For a provider that has only Chat
Completions, [build an image](../operate/harness-images.md#opencode) with another
harness.

## Add a provider

```bash
aviary providers create openai --url https://api.openai.com/v1 --api-key-file ./openai.key
```

`--url` is the base URL of the API, without the path of a request such as
`/responses`. Aviary encrypts the key, and sandboxes never hold it.

If an AI gateway needs more headers, add them with `--header NAME=VALUE`, or with
`--header-file NAME=FILE` if the value is secret.

## Use a model on your computer

For a model server on your own computer, such as Ollama, Aviary needs to know how
containers reach the computer. This command prints the address in its first column:

```bash
docker run --rm --add-host host:host-gateway alpine getent ahostsv4 host
```

Add `--set egress.localhost=<address>` to the `helm install` command of the
[quick start](../start/quick-start.md#install). If Aviary is already installed,
[change the value](../reference/configuration.md#change-a-value) instead.

Then add a provider at the usual address of the server, such as
`http://localhost:11434/v1`, and create an agent with one of its models.

- Agents need a large context window. For Ollama, set the
  [context length](https://docs.ollama.com/context-length) to at least 64,000 tokens.
- On Linux without Docker Desktop, the server must also listen on `<address>`, not
  only on `127.0.0.1`.

## Change a provider

```bash
aviary providers update openai --api-key-file ./new.key
```

Agents use a new key at once, and a new URL from their next turn. If you change the
scheme, the host or the port of the URL, running turns lose access to the provider.

## Delete a provider

```bash
aviary providers delete openai
```

Agents that use the provider fail until you add it again or give them another one.
