---
title: Registry
description: The requests that create and delete spaces, decide who uses them, make their keys, register secret stores, model providers, MCP servers, sandboxes and agents, and read the audit log.
---

Secret stores, model providers, MCP servers, sandboxes and agents are registered
in a space, each by a name of its own. A request for a space that does not exist,
or in which the caller has no role, is refused with `404 not_found`. The
requests and responses are the Go types of the package `aviary/api/v1`.

## Spaces

| Request | Does |
| --- | --- |
| `GET /v1/spaces` | Lists the [spaces](../../operate/spaces.md), in the order of their names: where callers [sign in](../../operate/sign-in.md#roles), those in which the caller has a role, and every space for an administrator. |
| `PUT /v1/spaces/{space}` | Creates the space of the name. `201 Created` with the space, or `200 OK` if there is one already. With `If-None-Match: *`, that is refused with `412 exists`. |
| `DELETE /v1/spaces/{space}` | Deletes the space with [all that is in it](../../operate/spaces.md#deleting-a-space). `204 No Content`. |

```json
{"editable": true, "spaces": [
  {"name": "default", "created_at": "2026-12-01T09:00:00Z", "editable": ["members", "secret_stores", "model_providers", "mcp_servers", "sandboxes", "agents", "keys"], "role": "user"},
  {"name": "team-a", "created_at": "2026-12-01T09:00:00Z", "declared": true, "editable": ["agents"], "role": "owner", "owners": [{"group": "team-a-leads"}]}
]}
```

| Field | |
| --- | --- |
| `editable` | Of the list: whether the caller may create spaces, and delete those that are not declared. |
| `name` | Lowercase letters, digits and hyphens, at most 56 characters. |
| `editable` | Of a space: the kinds of what it holds that people [change by hand](../../operate/spaces.md#changes-by-hand). A request that changes another kind, or checks what its body gives of one, is refused with `409 declared`. |
| `declared` | `true` if a [Space resource](../../operate/spaces.md#declaring-a-space) declares the space, which is then deleted only there. |
| `role` | The caller's role, `user`, `editor` or `owner`, if it has one. |
| `owners` | The [members](#members) who own the space, each with its `user` or `group`, and the `person`. |

### Members

A space's members decide [who uses it](../../operate/spaces.md#who-uses-a-space)
among those who sign in. The path of a member has its `kind`, `users` or
`groups`, and as its `name` the user name or the group, with each `/` as `%2F`.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/members` | Lists the members, in the order of their names, and the people with each role: `{"members": […], "roles": {"owner": …, "editor": …, "user": …}}`. |
| `GET /v1/spaces/{space}/members/{kind}/{name}` | Returns the member. |
| `PUT /v1/spaces/{space}/members/{kind}/{name}` | Adds the member, or gives the one of the name another role. `201 Created` or `200 OK` with the member. With `If-None-Match: *` it only adds, and with `If-Match` it [only replaces](#changes-by-others) the version that the caller read. |
| `DELETE /v1/spaces/{space}/members/{kind}/{name}` | Removes the member. `204 No Content`. |
| `GET /v1/spaces/{space}/candidates` | Finds [whom to add](#find-whom-to-add). |

```json
{"user": "ada.kim", "role": "editor", "person": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"}, "active_at": "2026-12-05T14:17:00Z", "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-01T09:00:00Z"}
```

| Field | |
| --- | --- |
| `user`, `group` | The user name, in lowercase, or the group, with the `prefix` of its [identity provider](../../operate/sign-in.md#user-names-and-groups). At most 255 characters. |
| `role` | Required. `user`, `editor` or `owner`. |
| `also` | Of a single user: the greatest `role` that another member gives them, and `by` which one, such as `groups/team-a`. |
| `person` | Who the user is, once they signed in. Whoever gets the user name later is not the member: a `PUT` that would mean them is refused with `409 another_person` until the member is removed. A `PUT` can give the `id` of the person that it means, and is refused alike if the user name is someone else's. |
| `people` | Of a group: how many of it have signed in, as `count`, and the `latest` of them to be active, at most 5 in the list and 100 of a single member. |
| `active_at` | When the user, or someone of the group, last got a token from the identity provider. |
| `declared` | `true` if a Member resource declares the member, which is then changed only there. Its user is whoever has the user name at the time. |
| `added_by` | Who added the member by hand. |

The people with a role are told as the `people` of a group. Everyone counts
once, by the greatest role that they have, and so does a user who has not signed
in yet.

#### Find whom to add

`GET /v1/spaces/{space}/candidates` finds at most 8 users and 8 groups among
everyone who has signed in to the installation, by the text `q` in a name, a user
name or a group, whatever its case:

```json
{"candidates": [
  {"user": "ada.kim", "person": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"}, "role": "user", "by": "groups/team-a"},
  {"group": "team-a-kim", "people": 12}
]}
```

| Field | |
| --- | --- |
| `user`, `group`, `person` | As of a member. |
| `people` | How many of the group have signed in. |
| `role`, `by` | The greatest role that the space gives them already, and the member by which it does. |

### Keys

A space's [keys](../../operate/sign-in.md#keys-of-a-space) call the API as
themselves.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/keys` | Lists the keys that are not revoked, in the order of their names, as `keys`. `max_active_sessions` is how many of a key's sessions can be at work at once if it does not say so itself. |
| `GET /v1/spaces/{space}/keys/{name}` | Returns the key. |
| `PUT /v1/spaces/{space}/keys/{name}` | Makes the key, or changes the one of the name, as for a [member](#members). Only the response that makes it has the `secret`. |
| `POST /v1/spaces/{space}/keys/{name}/rotate` | Gives the key another `secret`, which only the response has. |
| `DELETE /v1/spaces/{space}/keys/{name}` | Revokes the key, stops its turns, and ends its sessions. `204 No Content`. |
| `GET /v1/keys` | Lists the keys of all spaces, newest first: those with the text `q` in their names, or whose secrets begin with it. It takes `limit` and `before`, as the [audit log](#audit-log) does. |

```json
{"space": "default", "name": "slack-bot", "role": "user", "agents": ["reviewer"], "id": "0193a8a4-2b7e-7c10-8f42-1d9e5a6b3c07", "begins": "avk_3fK9", "expires_at": "2027-03-01T09:00:00Z", "used_at": "2026-12-05T14:17:00Z", "created_by": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"}, "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-01T09:00:00Z"}
```

| Field | |
| --- | --- |
| `space`, `name` | Those of the path, which a request may leave out. A name has at most 63 characters. |
| `role` | Required. `user` or `editor`. |
| `agents` | The names of the only agents that the key may use, also through each other. All if left out. Only for the role `user`. |
| `max_active_sessions` | How many of the key's sessions can be [at work](../configuration.md#per-sender-limits) at once. As many as a person's if left out. |
| `expires_at` | When the secret expires. Never if left out as the key is made. Only a rotation changes it. |
| `secret` | The key itself, to send as the bearer token. |
| `id` | The key's ID as a [caller](./overview.md#who-calls). |
| `begins`, `used_at` | How the secret begins, and when it was last used, to the minute. |
| `replaced` | The secrets before a rotation that still work, each with its `begins`, `expires_at` and `used_at`. |
| `created_by` | Who made the key. |

A rotation takes the next secret's `expires_at`, never if left out, and
`end_now` to end the secrets before it at once, which else work for 24 more
hours:

```json
{"expires_at": "2027-06-01T09:00:00Z", "end_now": true}
```

### Secret stores

The values of a space's model providers and MCP servers can name the keys of
its [secret stores](../../operate/spaces.md#secret-stores).

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/secret-stores` | Lists the stores, in the order of their names. |
| `GET /v1/spaces/{space}/secret-stores/{name}` | Returns the store. |
| `PUT /v1/spaces/{space}/secret-stores/{name}` | Creates the store, or replaces the one of the name, as for a [member](#members). |
| `DELETE /v1/spaces/{space}/secret-stores/{name}` | Deletes the store, also while values name its keys: requests that need one fail then. `204 No Content`. |
| `POST /v1/spaces/{space}/secret-stores/{name}/check` | Reads the store, and tells which of the keys that the space's values name it has. |

```json
{"name": "vault", "vault": {"address": "https://vault.example.com", "path": "team-a/aviary", "token": {"secret": {"value": "…"}}}}
```

| Field of `vault` | |
| --- | --- |
| `address` | Required. The URL of the Vault or OpenBao server. |
| `mount` | The mount path of its KV version 2 secrets engine. `secret` if it is left out. |
| `path` | Required. The path of the secret, below the mount path. |
| `token` | Required. The token that reads the secret, as a [value](#values) that is not in a secret store. A response never shows a token, also not one in plain text. When the address, the mount or the path changes, the token must be given again. |

A check answers without the values:

```json
{"reached": true, "keys": [{"key": "github", "present": true}, {"key": "openai", "present": false}]}
```

| Field | |
| --- | --- |
| `reached` | Whether the store could be read. |
| `reason` | Why it could not, if it could not. |
| `keys` | The keys that the values of the space's providers and MCP servers name, sorted, each with whether the store has a value under it: `present` is `false` for each key if the store could not be read. |

### Events of a space

`GET /v1/spaces/{space}/events` tells, as server-sent events, what changes
in the space, by any client or by Aviary, each as it is now:

```http
event: agent
data: {"space": "default", "name": "reviewer", "sandbox": "opencode", "provider": "models", "model": "gpt-4o", "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-01T09:05:00Z"}

event: deleted
data: {"kind": "mcp_server", "name": "search"}
```

| Event | |
| --- | --- |
| `space` | The space as `GET /v1/spaces` lists it to the caller, as it, one of its members, one of its keys or one of its secret stores changes. |
| `agent` | An [agent](#agents), as it is registered or changes. |
| `model_provider`, `mcp_server`, `sandbox` | A [model provider](#model-providers), an [MCP server](#mcp-servers) or a [sandbox](#sandboxes) that the space defines, likewise, for editors and owners. A built-in sandbox, once the space deletes the one that took its place. |
| `session` | A session that the caller reads, as `GET /v1/sessions/{session}` returns it, as it begins or changes: its title, its sandbox, its MCP servers, its newest turn and its end. |
| `deleted` | What is gone: its `kind`, `space`, `agent`, `model_provider`, `mcp_server` or `sandbox`, with its `name`, or `session` with its `id`. A session is gone once its [record](./sessions.md) is deleted. The stream ends after the space is gone. |

The stream tells only what changes after it opens: a client reads what it
shows after the stream opens, and again whenever it opens another, and takes
the newest of each. Changes that come at once can come in any order. The
stream sends a comment when it has been silent for a while, and ends after
about five minutes, so that the next one checks the caller's token and roles
again, when the caller's role in the space or the agents of its [key](#keys)
change, when the client falls behind, when the Supervisor may have missed changes
and when it stops: connect again.

### Changes by others

`GET` of one member, key, secret store, model provider, MCP server, sandbox or
agent sends its version in the `ETag` header, which changes with its `updated_at`.
A `PUT` that sends the version back in `If-Match` replaces the resource only
if no one replaced it since, and is refused with `412 changed` otherwise: read
the resource again and redo the change. A `PUT` without `If-Match`, or with
`If-Match: *`, replaces the resource whatever its version. A `DELETE` and the
rotation of a key take `If-Match` alike.

## Model providers

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/model-providers` | Lists the providers, in the order of their names: `{"model_providers": […]}`. |
| `GET /v1/spaces/{space}/model-providers/{name}` | Returns the provider. |
| `PUT /v1/spaces/{space}/model-providers/{name}` | Registers the provider, or replaces the one of the name, as for a [member](#members). |
| `DELETE /v1/spaces/{space}/model-providers/{name}` | Deletes the provider, also while agents use it: turns that run get its key and headers no more, and the next ones fail with `no_model_provider`. `204 No Content`. |
| `POST /v1/spaces/{space}/model-providers/{name}/check` | [Checks](#check-a-provider) the provider. |
| `POST /v1/spaces/{space}/model-providers/check` | Checks the provider in the body, without keeping it. |

```json
{
  "space": "default",
  "name": "models",
  "url": "https://api.openai.com/v1",
  "headers": [{"name": "openai-organization", "value": "org-acme"}],
  "api_key": {"secret": {"stored": true}},
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | |
| --- | --- |
| `space`, `name` | Those of the path, which a request may leave out. A name has at most 63 characters. |
| `url` | Required. The base URL of the model endpoint: `https://` or `http://`, without a user name, query or fragment, at a host name rather than an IP address. A URL at `localhost` or a loopback address is taken only if the installation names its place in `egress.localhost`. Its host must be one that `egress.allowedHosts` allows, or the host of `egress.localhost`: `400 host_not_allowed` otherwise. |
| `headers` | Headers that every request to the endpoint carries besides the key, at most 15, each a `name` with a [value](#values). A name has only lowercase letters, digits, `-`, `.`, `_` and `~`, and is not `authorization`, a header that says where a request goes or how it is carried, or one that begins with `x-aviary-`, `x-envoy-` or `mcp-`. Names and values have at most 8192 bytes together. |
| `api_key` | The key, if the endpoint takes one, as a [value](#values). Every request to the endpoint carries it as `Authorization: Bearer <key>`. |
| `declared` | `true` if a ModelProvider resource declares the provider, which is then changed only there. |
| `auth` | `user_token` for a provider whose requests carry the token of the turn's sender as `Authorization: Bearer`, in place of a key, where callers [sign in](../../operate/sign-in.md#users-tokens), the installation has an encryption key, and `auth.userTokenHosts` names the URL's host. Left out for a key, or none. |

`PUT` replaces the provider: a header or a key that the request leaves out
is gone. What a response shows can be sent back as it is, and keeps the
stored secrets, while the URL stays the same.

### Values

A key or a header's value is in plain text, or a secret:

| Form | Stored | Shown |
| --- | --- | --- |
| `{"value": "…"}` | As it is. | As it is, to the space's editors and owners. |
| `{"secret": {"value": "…"}}` | Encrypted with the installation's [key](../../operate/installation.md#encryption-keys). The API refuses it if the installation has none. | As `{"secret": {"stored": true}}`. |
| `{"secret": {"stored": true}}` | The secret that is stored, unchanged. Only while the URL stays the same: when the URL changes, the secret's value must be given again, so that it goes to no other endpoint. | |
| `{"store_ref": {"name": "…", "key": "…"}}` | The name of a [secret store](#secret-stores) of the resource's space and of a key in it, which must have a value. The value is read when a request needs it. | As it is. |
| `{"secret_ref": {"name": "…", "key": "…"}}` | A key of a Kubernetes Secret, which only what a resource declares has. The API refuses it. | As it is. |

A header has its form beside its name, as in
`{"name": "x-tenant", "value": "acme"}`. Either way, the egress gateway puts
the value into the requests, and sandboxes never get it.

### Check a provider

A provider is checked by its name, or as the body gives it, as `PUT` takes
it. With the `name` of a registered provider, the body's stored secrets are
that provider's. The Supervisor asks the endpoint for its models, at
`GET {url}/models`, with the provider's key and headers as the turns' model
requests carry them, or with the caller's token for a provider that takes
the users' tokens, and tells what it found:

```json
{"reached": true, "status": 200, "models": ["gpt-4o", "gpt-4o-mini"]}
```

| Field | |
| --- | --- |
| `reached` | Whether the endpoint answered, whatever it answered: some endpoints do not list their models to everyone. |
| `status` | The HTTP status of the endpoint's answer, if it answered. |
| `reason` | Why the endpoint was not reached, such as that it did not answer within 10 seconds or refused the connection, or why it listed no models. |
| `message` | What the endpoint said as it refused to list: the message of its error, in the JSON forms of the APIs of models, their gateways and MCP servers, or else the first line of its text. |
| `models` | The names of the models that the endpoint listed in the OpenAI API's form, `{"data": [{"id": "…"}]}`, sorted, if it listed them. |

The Supervisor asks the endpoint itself, rather than a sandbox. It does not
reach the loopback and link-local addresses of its own host, nor the
metadata servers of clouds, and it follows no redirect.

## MCP servers

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/mcp-servers` | Lists the servers, in the order of their names: `{"mcp_servers": […]}`. |
| `GET /v1/spaces/{space}/mcp-servers/{name}` | Returns the server. |
| `PUT /v1/spaces/{space}/mcp-servers/{name}` | Registers the server, or replaces the one of the name, as for a [member](#members). |
| `DELETE /v1/spaces/{space}/mcp-servers/{name}` | Deletes the server, also while agents use it: they go on without it. `204 No Content`. |
| `POST /v1/spaces/{space}/mcp-servers/{name}/check` | [Checks](#check-an-mcp-server) the server. |
| `POST /v1/spaces/{space}/mcp-servers/check` | Checks the server in the body, without keeping it. |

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

| Field | |
| --- | --- |
| `space`, `name` | Those of the path, which a request may leave out. The harness names the server's tools after it. A name has at most 32 characters, and is not `aviary`. |
| `transport` | Required. `http` for a server at a URL, over Streamable HTTP, or `stdio` for a command that the harness runs in the sandbox. |
| `url`, `headers`, `auth` | With `http` only. As a provider's, with at most 20 headers, which may include `authorization` unless `auth` is `user_token`, and with [values](#values) of the same forms. |
| `command`, `args`, `env` | With `stdio` only. The command, required, its arguments, and its environment variables, as an object of names and values. They reach the sandbox as they are. Names have letters, digits and `_`, and do not begin with a digit. |
| `declared` | `true` if an MCPServer resource declares the server, which is then changed only there. |

### Check an MCP server

A server at a URL is checked as a [provider](#check-a-provider) is. The
Supervisor connects to it as a harness does, with its headers, and asks for
its tools: `tools` are their names, sorted, if it listed them. Where the server answered with a JSON-RPC error in their place,
as a gateway may when the servers behind it fail, `message` is the error's.
A server over `stdio` is not checked, since the harness runs it in the
sandbox: `400 invalid_request`.

## Sandboxes

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/sandboxes` | Lists the sandboxes that the space's agents can name, in the order of their names: those that it defines, and the installation's [built-in ones](../configuration.md#sandboxes). |
| `GET /v1/spaces/{space}/sandboxes/{name}` | Returns the sandbox. |
| `PUT /v1/spaces/{space}/sandboxes/{name}` | Defines the sandbox, or replaces the one of the name, as for a [member](#members). It takes the place of a built-in one of the name. |
| `DELETE /v1/spaces/{space}/sandboxes/{name}` | Deletes the sandbox, also while agents use it. `204 No Content`. The space then has the built-in one of the name, if there is one. |

```json
{
  "sandboxes": [{
    "space": "default",
    "name": "codex",
    "builtin": true,
    "image": "registry.example.com/aviary-harness-codex@sha256:…",
    "resources": {"limits": {"cpu": "2", "memory": "2Gi"}}
  }, {
    "space": "default",
    "name": "codex-large",
    "image": "registry.example.com/aviary-harness-codex@sha256:…",
    "resources": {"limits": {"cpu": "4", "memory": "8Gi"}},
    "created_at": "2026-12-01T09:00:00Z",
    "updated_at": "2026-12-01T09:00:00Z"
  }]
}
```

| Field | |
| --- | --- |
| `space`, `name` | Those of the path, which a request may leave out. A name has at most 63 characters. |
| `builtin` | `true` for one that the installation has for every space, without a version and times. |
| `image` | Required. The address of a [harness image](../../operate/harness-images.md), with its digest. It must be in one of the installation's [registries](../configuration.md#sandboxes), if it has any: else `400 image_not_allowed`. |
| `resources` | Required. `limits`, with a `cpu` and a `memory` in Kubernetes quantities. |
| `declared` | `true` if a Sandbox resource declares the sandbox, which is then changed only there. |

A session gets a change of its sandbox the
[next time it wakes](../../operate/upgrades.md#sandboxes).

## Agents

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/agents` | Lists the agents, in the order of their names: `{"agents": […]}`. |
| `GET /v1/spaces/{space}/agents/{name}` | Returns the agent. |
| `PUT /v1/spaces/{space}/agents/{name}` | Registers the agent, or replaces the one of the name, as for a [member](#members). |
| `DELETE /v1/spaces/{space}/agents/{name}` | Deletes the agent, stops its turns, ends its sessions and deletes their sandboxes. `204 No Content`. From then on the agent is not found and takes no message. A session with a running turn ends once the turn has stopped. |

```json
{
  "space": "default",
  "name": "reviewer",
  "display_name": "Code reviewer",
  "description": "Reviews changes",
  "sandbox": "codex",
  "instructions": "Review the change that you are given.",
  "provider": "models",
  "model": "gpt-5.2",
  "mcp_servers": ["search"],
  "a2ui": true,
  "examples": ["Review the open pull request", "What changed in the API this week?"],
  "look": "kingfisher",
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | |
| --- | --- |
| `space`, `name` | Those of the path, which a request may leave out. A name has at most 63 characters. |
| `display_name` | What clients show in place of the name, on the agent's card too. At most 100 characters. |
| `description` | What the agent does, on its card. |
| `sandbox` | Required. The name of the [sandbox](#sandboxes) that the agent's sessions run in. |
| `instructions` | Given to the agent before every turn. |
| `provider`, `model` | Required. The name of the model's provider, and the provider's name for the model. |
| `mcp_servers` | The names of the MCP servers that the agent uses, each once. |
| `a2ui` | `true` to let the agent draw [surfaces](./a2a.md#surfaces), such as charts, tables and forms, for clients that show them. `false` if left out. |
| `examples` | Up to 6 messages with which a person may begin, each of at most 500 characters. Clients offer them, and the agent's card has them. |
| `look` | How clients draw the agent, in at most 64 bytes. The API keeps it as given. |
| `declared` | `true` if an Agent resource declares the agent, which is then changed only there. |

The sandbox, the provider and the MCP servers are those that the agent's space
has under the names when a turn begins. They can be registered after the agent.
A turn fails with `sandbox_undefined` without the sandbox and with
`no_model_provider` without the provider, and goes on without a server that the
space does not have.

Changes apply to each session from its next turn, and another sandbox from the
next time that the session wakes. The agent's address over
A2A is `/a2a/spaces/{space}/agents/{agent}`: see [A2A](./a2a.md).

## Audit log

The [audit log](../../operate/observability.md#the-audit-log) tells who
created, changed and deleted spaces and what they hold, and who stopped, ended
or deleted the session of someone else or answered in it.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/audit` | Lists what was done in the space, newest first. |
| `GET /v1/audit` | Lists what was done in every space, also in deleted ones. |

| Parameter | |
| --- | --- |
| `kind` | Only entries of this kind. Repeatable. |
| `name` | Only entries of what has this name. |
| `q` | Only entries with this text in `name`, `credential` or `agent`, or in the name of `by` or `owner`, whatever its case. |
| `limit` | The most entries on a page: 20 by default, and at most 100. |
| `before` | Only entries older than the one with this `id`, for the next page. |

```json
{"more": true, "entries": [{
  "id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714",
  "at": "2026-12-01T09:05:00Z",
  "space": "team-a",
  "by": {"id": "0193a8a1-1b2c-7e4d-9a55-0c4f7d2e6b31", "kind": "person", "name": "ada"},
  "action": "update",
  "kind": "agents",
  "name": "reviewer",
  "before": {"model": "gpt-4o"},
  "after": {"model": "gpt-5.2", "mcp_servers": ["search"]}
}]}
```

| Field | |
| --- | --- |
| `more` | `true` if there are older entries. A page can have fewer than `limit` and still have more after it. |
| `by` | Who did it. |
| `credential` | If `by` used a [master key](../../operate/sign-in.md#master-keys) or a [personal token](../../operate/sign-in.md#personal-tokens), its name. |
| `resource` | In place of `by`, the resource that declares what changed, by its kind and name in the space's namespace, such as `Agent/reviewer`. The audit log of the Kubernetes cluster tells who changed the resource. |
| `action` | `create`, `update` or `delete`. For a session, `stop` for a turn or background work, `answer` for what it asked, `end`, or `delete` for its record. |
| `kind`, `name` | What it was done to: one of the `spaces`, `members`, `keys`, `secret_stores`, `model_providers`, `mcp_servers`, `sandboxes` or `agents`, by its name, which for a member is as in its path, such as `users/ada.kim`, or of the `sessions`, by its ID. `GET /v1/audit` also has the personal `tokens`, which are in no space. |
| `before`, `after` | The fields that changed, as they were and as they are, in the form in which `GET` of the resource shows them. |
| `owner`, `agent` | For a session: its owner, and the name of its agent. For a personal token: whose it is. |

Values that can be secret are left out: a field that is the same in `before` and
`after` has a secret that was replaced, and `…` stands for the value of a key, a
header or an environment variable in plain text.
