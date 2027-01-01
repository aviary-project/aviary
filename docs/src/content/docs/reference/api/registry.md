---
title: Agents and connections
description: The requests that register agents and what they use.
---

These requests register the agents of a space, and what the agents use. All
kinds on this page are [named resources](./overview.md#named-resources), with
the same rules for `PUT`, `DELETE`, versions and declared resources.

## Agents

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/agents` | Lists the agents as `agents`. |
| `GET /v1/spaces/{space}/agents/{name}` | Returns the agent. |
| `PUT /v1/spaces/{space}/agents/{name}` | Creates or replaces the agent. Its sessions [use the change](../../use/agents.md#change-an-agent) from their next turn. |
| `DELETE /v1/spaces/{space}/agents/{name}` | Deletes the agent, cancels its turns, ends its sessions and deletes their sandboxes. |

```json
{
  "space": "default",
  "name": "helper",
  "display_name": "Code helper",
  "description": "Answers questions about our code",
  "sandbox": "codex",
  "provider": "openai",
  "model": "gpt-5.2",
  "instructions": "Link to the code that you talk about.",
  "mcp_servers": ["search"],
  "a2ui": true,
  "examples": ["Where do we check permissions?"],
  "look": "kingfisher",
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `sandbox` | Required. The name of the [sandbox](#sandboxes) for the agent's sessions. |
| `provider`, `model` | Required. The name of a [model provider](#model-providers), and its name for the model. |
| `display_name` | The name that clients show. At most 100 characters. |
| `description` | What the agent does, for its [card](./a2a.md#agent-card). |
| `instructions` | What the agent is told before every turn. |
| `mcp_servers` | The names of the [MCP servers](#mcp-servers) that the agent uses, each once. |
| `a2ui` | `true` lets the agent draw [surfaces](./surfaces.md). The default is `false`. |
| `examples` | Messages that clients offer as a start. At most 6, of up to 500 characters each. |
| `look` | How clients draw the agent, in at most 64 bytes. The API does not interpret it. |

The sandbox, provider and MCP servers are looked up by name when a turn starts,
so you can register them after the agent. Without the sandbox, turns fail with
`sandbox_undefined`, and without the provider with `no_model_provider`. Missing
MCP servers are left out.

## Sandboxes

A sandbox definition is the image and the size of the sandboxes that sessions
run in.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/sandboxes` | Lists the definitions of the space and the [built-in ones](../configuration.md#sandboxes) as `sandboxes`. |
| `GET /v1/spaces/{space}/sandboxes/{name}` | Returns the definition. |
| `PUT /v1/spaces/{space}/sandboxes/{name}` | Creates or replaces the definition, or hides a built-in one. Sessions [get the change](../../use/agents.md#change-an-agent) when their sandbox next wakes without unfinished work. |
| `DELETE /v1/spaces/{space}/sandboxes/{name}` | Deletes the definition. A built-in one with the same name applies again. |

```json
{
  "space": "default",
  "name": "codex-large",
  "image": "ghcr.io/aviary-project/aviary-harness-codex@sha256:…",
  "resources": {"limits": {"cpu": "4", "memory": "8Gi"}},
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `image` | Required. The address of a [harness image](../../operate/harness-images.md) with its digest, in an [allowed registry](../configuration.md#sandboxes). |
| `resources` | Required. The `cpu` and `memory` limits, as Kubernetes quantities. They must fit on a [worker](../../operate/capacity.md#workers). |
| `builtin` | `true` for a built-in definition. It has no `created_at` and `updated_at`, and cannot be deleted. |

## Model providers

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/model-providers` | Lists the providers as `model_providers`. |
| `GET /v1/spaces/{space}/model-providers/{name}` | Returns the provider. |
| `PUT /v1/spaces/{space}/model-providers/{name}` | Creates or replaces the provider. |
| `DELETE /v1/spaces/{space}/model-providers/{name}` | Deletes the provider. Running turns lose its credentials at once, and later turns fail with `no_model_provider`. |
| `POST /v1/spaces/{space}/model-providers/{name}/check` | [Checks](#checks) the provider. |
| `POST /v1/spaces/{space}/model-providers/check` | [Checks](#checks) the provider in the body. |

```json
{
  "space": "default",
  "name": "openai",
  "url": "https://api.openai.com/v1",
  "api_key": {"secret": {"stored": true}},
  "headers": [{"name": "openai-organization", "value": "org-acme"}],
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `url` | Required. The base URL, without a user name, query or fragment. The host is an [allowed](../../operate/egress.md#allowed-hosts) name, not an IP address. |
| `api_key` | A [value](#values) that every request carries as `Authorization: Bearer <key>`. |
| `headers` | Up to 15 other headers of every request, each a `name`, stored in lowercase, with a [value](#values). |
| `auth` | `user_token` sends the [token of the turn's sender](../../operate/secrets.md#user-tokens) instead of an `api_key`. |

A URL at `localhost` or a loopback address needs
[`egress.localhost`](../configuration.md#egress) instead of an allowed host.

## MCP servers

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/mcp-servers` | Lists the servers as `mcp_servers`. |
| `GET /v1/spaces/{space}/mcp-servers/{name}` | Returns the server. |
| `PUT /v1/spaces/{space}/mcp-servers/{name}` | Creates or replaces the server. |
| `DELETE /v1/spaces/{space}/mcp-servers/{name}` | Deletes the server. Its agents continue without it. |
| `POST /v1/spaces/{space}/mcp-servers/{name}/check` | [Checks](#checks) the server. |
| `POST /v1/spaces/{space}/mcp-servers/check` | [Checks](#checks) the server in the body. |

A server is at a URL, or is a command that runs in the sandbox:

```json
{
  "space": "default",
  "name": "search",
  "transport": "http",
  "url": "https://mcp.example.com/mcp",
  "headers": [{"name": "authorization", "secret": {"stored": true}}],
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

```json
{
  "space": "default",
  "name": "time",
  "transport": "stdio",
  "command": "uvx",
  "args": ["mcp-server-time"],
  "env": {"TZ": "Asia/Seoul"}
}
```

| Field | Meaning |
| --- | --- |
| `name` | At most 32 characters, and not `aviary`. Harnesses name the server's tools after it. |
| `transport` | Required. `http` for Streamable HTTP at a URL, or `stdio` for a command. |
| `url`, `headers`, `auth` | For `http`. The same as for a [model provider](#model-providers), but with up to 20 headers, including `authorization` unless `auth` is set. |
| `command`, `args`, `env` | For `stdio`. The command, its arguments, and an object of environment variables. Only `command` is required. |

Do not put secrets in `args` or `env`: the agent and the editors of the space
can read them.

## Secret stores

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/secret-stores` | Lists the [secret stores](../../operate/secrets.md#secret-stores) as `secret_stores`. |
| `GET /v1/spaces/{space}/secret-stores/{name}` | Returns the store. |
| `PUT /v1/spaces/{space}/secret-stores/{name}` | Creates or replaces the store, without reading it. |
| `DELETE /v1/spaces/{space}/secret-stores/{name}` | Deletes the store. Requests that need its values fail from then on. |
| `POST /v1/spaces/{space}/secret-stores/{name}/check` | [Checks](#checks) the store. |

```json
{
  "name": "vault",
  "vault": {
    "address": "https://vault.example.com",
    "mount": "secret",
    "path": "team-a/aviary",
    "token": {"secret": {"stored": true}}
  },
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field of `vault` | Meaning |
| --- | --- |
| `address` | Required. The URL of the Vault or OpenBao server. |
| `mount` | The mount path of a KV version 2 engine. The default is `secret`. |
| `path` | Required. The path of the secret below the mount path. |
| `token` | Required. A token that can read the secret, as a [value](#values) outside of secret stores. Responses never show it. |

## Values

API keys, tokens and headers have their values in one of these forms. To choose
one, see
[Where values are kept](../../operate/secrets.md#where-values-are-kept).

| Form | Value | In responses |
| --- | --- | --- |
| `{"value": "…"}` | Plain text | The same |
| `{"secret": {"value": "…"}}` | A secret, stored encrypted | `{"secret": {"stored": true}}` |
| `{"secret": {"stored": true}}` | The secret that is stored already | The same |
| `{"store_ref": {"name": "vault", "key": "openai"}}` | A key of a [secret store](#secret-stores), which must have it | The same |
| `{"secret_ref": {"name": "openai", "key": "api-key"}}` | A key of a Kubernetes Secret, for [declared](../resources.md#values) resources only | The same |

A stored secret stays with its destination. If you change the `url` of a
provider or MCP server, or the `address`, `mount` or `path` of a store, send
the secret itself again.

## Checks

A check tries an endpoint from the Supervisor, with the same credentials as the
requests of agents. It asks a provider for its models at `GET {url}/models`,
and an MCP server for its tools. The response is `200 OK` even if the endpoint
fails:

```json
{"reached": true, "status": 200, "models": ["gpt-5.2", "gpt-5.2-mini"]}
```

| Field | Meaning |
| --- | --- |
| `reached` | Whether the endpoint answered [in time](../limits.md#timeouts), with any status. Some endpoints work but do not list their models. |
| `status` | The HTTP status of the answer. |
| `models`, `tools` | The names that the endpoint listed, sorted. |
| `reason` | Why the endpoint was not reached, or did not list anything. |
| `message` | The endpoint's own error message. |

- A check with a body takes the body of a `PUT` and registers nothing. If the
  `name` in it is registered, `{"secret": {"stored": true}}` refers to the
  secrets there. The check fails with `409 declared` if only Kubernetes
  resources can change this kind in the space.
- With `auth` set to `user_token`, the endpoint gets the caller's own token.
- An MCP server that is a command cannot be checked: `400 invalid_request`.
- The Supervisor does not follow redirects. It does not connect to loopback and
  link-local addresses, or to the metadata servers of clouds.

The check of a secret store returns the keys that the providers and MCP servers
of the space refer to:

```json
{"reached": true, "keys": [{"key": "github", "present": true}, {"key": "openai", "present": false}]}
```

If the store could not be read, `reached` is `false`, `reason` says why, and no
key is `present`.
