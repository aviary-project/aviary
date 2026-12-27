---
title: Model providers
description: Register the endpoints of the models that agents use, with their keys and headers, which never reach a sandbox.
---

A model provider is an endpoint of models, such as OpenAI's API, an AI
gateway or a model server of your own, with the key and headers that every
request to it carries. Each agent uses one model of one provider.

## Register a provider

```bash
aviary providers create models --url https://api.openai.com/v1 --api-key-file ./openai.key \
  --header openai-organization=org-acme
```

- `--url` is the base URL, to which a harness adds the path of its API, such
  as `/chat/completions`.
- `--api-key-file` reads the key from a file, or from standard input with
  `-`. Requests carry it as `Authorization: Bearer <key>`. A local model
  server may need no key.
- `--header NAME=VALUE` adds a header in plain text, such as a tenant or a
  gateway's routing header. `--header-file NAME=FILE` adds one whose value
  is a secret.

Over the API, see [Model providers](../reference/api/registry.md#model-providers)
in the API reference, which also lists every field. In a
[declared space](../operate/spaces.md#declaring-a-space), a
[`ModelProvider`](../reference/resources.md#modelprovider) resource declares
one.

## Keys and headers stay out of sandboxes

A sandbox never holds a provider's key or header values. The harness gets
placeholders, and the [egress gateway](../operate/egress.md) puts the real
values into each request to the provider.

Each key or header value is stored in one of three ways:

- **A secret**, encrypted with the installation's
  [key](../operate/installation.md#encryption-keys). The API never shows it
  again. `--api-key-file` and `--header-file` send secrets. The API takes
  secrets only if the installation has an encryption key.
- **Plain text**, which the API shows to anyone who can read the provider.
  Use it only for values that are not secret.
- **A key of a [secret store](../operate/spaces.md#secret-stores)** of the
  space: `--api-key-ref vault/openai`, or `--header-ref NAME=vault/team` for a
  header.

## The user's token in place of a key

Where callers [sign in](../operate/sign-in.md#users-tokens), a provider can
use the token of the person who sent the turn in place of a key, such as an
AI gateway that checks your users' tokens:

```bash
aviary providers create gateway --url https://ai-gateway.example.com/v1 --user-token
```

The installation must list the provider's host in `auth.userTokenHosts`.

## Change a provider

```bash
aviary providers update models --url https://gateway.example.com/v1
```

When the URL changes, give the secrets again, so that they never go to an
endpoint they were not meant for. Agents use the new URL from their next
turn. If its scheme, host or port changes, running turns can no longer send
requests that carry the key or a header. A new key or header value applies
from the next request.

## A model on the local machine

The local cluster of the [quick start](../start/quick-start.md) reaches the
machine it runs on at `localhost`, so a model server there is registered at
its usual address, such as `http://localhost:11434/v1`. Other installations
need [`egress.localhost`](../operate/egress.md#localhost) for this.

## Delete a provider

```bash
aviary providers delete models
```

Turns that use the provider lose its key and headers at once, and the next
turns of its agents fail, until the space has a provider of the name again or
the agents get another.
