---
title: API overview
description: The conventions of the Supervisor's API, its errors, and what it does not do.
---

The Supervisors serve the API on port 8080, which the chart's Service
`aviary-supervisor` publishes on port 80. It has two parts:

- **`/v1`** registers model providers, MCP servers, sandboxes and agents, and
  lists, follows and ends sessions: see [Registry](./registry.md) and
  [Sessions](./sessions.md).
- **`/a2a/spaces/{space}/agents/{agent}`** serves each agent over the A2A
  protocol: see [A2A](./a2a.md).

`GET /healthz` answers `204 No Content` while the HTTP server is alive.
Use `GET /readyz` to route traffic. It answers `204` after initial
synchronization while turn processing and event log checks make progress.
It answers `503 Service Unavailable` during startup, a sustained stall
or shutdown.

## Conventions

- **Credentials.** A request carries a token of one of the installation's
  identity providers, a personal token, a key of a space or a master key in
  `Authorization: Bearer`: see [Sign-in](../../operate/sign-in.md). The caller's
  [roles](../../operate/sign-in.md#roles) decide what it may do. A space in
  which the caller has no role, and a session that it may not read, are not
  found for it. An agent in a
  sandbox may call only agents, over A2A: see
  [Agents that call agents](../../operate/egress.md#agents-that-call-agents).
  A page in a browser cannot set the header of a WebSocket. A request that
  opens one may carry the token or the key in `Sec-WebSocket-Protocol`
  instead, as Kubernetes' clients do:
  `base64url.bearer.authorization.k8s.io.` and then the token in base64url
  without padding, beside the protocol that the WebSocket speaks.
- **JSON.** A request with a body must say that it is JSON, with
  `Content-Type: application/json`, which a page in a browser cannot send to
  another site without its leave; the API refuses others with
  `415 Unsupported Media Type`. A request to `/v1` has a body of at most
  1 MiB, and one to an agent at most `limits.maxMessageBytes`. An
  [upload of a file](./files.md) is the exception: its body is the file.
- **Names and IDs.** Paths name a space and what is registered in it by
  their names: lowercase letters, digits and hyphens. A name is unique among
  its kind in the space, and does not change. Sessions, turns and files have
  IDs that the Supervisor makes: UUIDs, whose order follows the time of their
  making.
- **Times** are RFC 3339 strings in UTC.
- **Unknown fields** in a request's body are refused. A response may gain
  fields.
- **Secrets are never read back.** The key of a model provider and the
  values of headers are in plain text, which responses show, or
  [secrets](./registry.md#values), which the installation stores encrypted
  and responses show only as stored.

## Who calls

`GET /v1/auth` tells anyone, without a credential, how people sign in: the
`issuers` whose tokens the API takes, none if it takes only keys, and
the client of one of them with which command-line tools sign people in, if the
installation names one in `auth.cli`.

```json
{
  "issuers": [{"name": "Example", "url": "https://idp.example.com/realms/company"}],
  "cli": {"issuer": "https://idp.example.com/realms/company", "client_id": "aviary-cli", "scopes": ["openid", "offline_access"]}
}
```

`GET /v1/me` answers who the API takes the caller for:

```json
{
  "id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714",
  "kind": "person",
  "name": "Ada Kim",
  "issuer": "https://idp.example.com/realms/company",
  "subject": "f3b1c2d4",
  "user": "ada.kim",
  "groups": ["team-a-leads"],
  "admin": false,
  "roles": {"default": "user", "team-a": "owner"},
  "working": true
}
```

| Field | |
| --- | --- |
| `id` | The caller's ID in Aviary, which stays the same. |
| `kind` | `person` for a caller with a token of one of the identity providers, a person or a service, or with a [personal token](#personal-tokens). `key` for a [key of a space](../../operate/sign-in.md#keys-of-a-space). `admin` for a caller with a master key. |
| `name` | The caller's name, as others see it. |
| `issuer`, `subject` | The caller's identity provider, and its ID there. |
| `user`, `groups` | The [user name and the groups](../../operate/sign-in.md#user-names-and-groups) by which spaces name the caller as a member. |
| `admin` | True for administrators. |
| `roles` | The caller's roles, `user`, `editor` or `owner`, by the names of the spaces in which it has one. |
| `token` | The name of the caller's personal token, if the request has one. |
| `expires_at` | When that token or the caller's key expires, if it does. |
| `working` | True while the caller has a turn that has not ended, queued turns included, or background work. A client that renews its token meanwhile and sends a request with it keeps that work [authorized](../../operate/sign-in.md#users-tokens). |

### Personal tokens

A person who [signs in](../../operate/sign-in.md#personal-tokens) makes tokens
that call the API as them. The first three requests take only a token of an
identity provider.

| Request | Does |
| --- | --- |
| `GET /v1/me/tokens` | Lists the caller's tokens that are not revoked, in the order of their names, as `tokens`. `unavailable` tells why the caller can make none, if so. |
| `POST /v1/me/tokens` | Makes a token. `201 Created` with its `secret`, which only this response has, `409 exists` if the caller has one of the name, or `409 tokens_full` if they have 10 that are not revoked. |
| `DELETE /v1/me/tokens/{name}` | Revokes the token. `204 No Content`. |
| `GET /v1/tokens` | Lists everyone's tokens to administrators, as [`GET /v1/keys`](./registry.md#keys) does the keys, also by the names of whose they are. |
| `DELETE /v1/tokens/{token}` | Revokes the token of the ID, for administrators. `204 No Content`. |

```json
{"id": "0193a8a4-2b7e-7c10-8f42-1d9e5a6b3c07", "name": "laptop-scripts", "role": "user", "begins": "avp_Hc4e", "expires_at": "2027-03-01T09:00:00Z", "used_at": "2026-12-05T14:17:00Z", "created_at": "2026-12-01T09:00:00Z"}
```

| Field | |
| --- | --- |
| `name` | Required. Lowercase letters, digits and hyphens, at most 63 characters. |
| `role` | Required. The most that the token lets the person do in each space: `user`, `editor` or `owner`. `admin` lets an administrator do everything. |
| `expires_at` | When it expires. Never if left out. |
| `secret` | The token itself, to send as the bearer token. |
| `begins`, `used_at` | As of a [key](./registry.md#keys). |
| `person`, `paused` | In the list of everyone's: whose token it is, and `true` if it does not work since the person signed in too long ago. |

## Who may call what

Each request needs a [role](../../operate/sign-in.md#roles). A caller with a
master key is an administrator, and a key of a space counts as a member with the
key's role.

| Request | Who may |
| --- | --- |
| `GET /v1/auth` | Anyone, without a credential. |
| `GET /v1/me`, `GET /v1/spaces` | Every caller. `GET /v1/spaces` lists the spaces in which the caller has a role. |
| Creating and deleting spaces, and removing a space's last owner or giving it another role | Administrators. |
| A space's members: reading, adding, changing and removing them, and finding whom to add among everyone who has signed in | The space's owners. |
| A space's keys: all requests | The space's owners. |
| `GET /v1/keys`, `GET /v1/tokens`, `DELETE /v1/tokens/{token}` | Administrators. |
| Agents: reading and listing | The space's members. |
| Agents: registering, changing and deleting | The space's editors and owners. |
| Model providers, MCP servers, sandboxes and secret stores: all requests | The space's editors and owners. |
| `GET /v1/spaces/{space}/events` | The space's members, who are told what they may read. |
| `GET /v1/spaces/{space}/audit` | The space's owners. Its editors, for what they can change. |
| `GET /v1/audit` | Administrators. |
| An agent's card, a message that begins a session, and uploading a file for a message | The space's members. |
| `GET /v1/files/{file}` | Who may read the session that named the file, and before a message names it, who uploaded it. |
| Sessions: listing and reading them, their turns, tasks, background work and sandbox, and following them and reading their workspace files | The session's owner, and the space's editors and owners. |
| Sending messages, changing the title, running commands, changing workspace files, restarting the sandbox, and forking the session | The session's owner. |
| Answering approval or Surface requests | The session's owner, and the space's owners if that is a key. |
| Turning MCP servers on or off for a session, and resizing its sandbox | The session's owner, if they are an editor or an owner of the space. |
| Cancelling tasks, stopping background work, ending a session and deleting its record | The session's owner and the space's owners. |

Administrators may do what an owner may in every space. An agent in a sandbox
reads and cancels only the tasks of its own conversation, whoever it acts for,
and cannot answer them. Callers without access to the space receive
`404 not_found`. Callers who can read a resource but lack permission to change
it receive `403 forbidden`.

## Concurrent requests

Each Supervisor works on up to 64 requests at once, and up to 32 per
signed-in caller. An agent calling on someone's behalf shares that
caller's limit. Further requests wait a few seconds for their turn and are
then refused with `429 request_busy`. A2A cancellations do not wait in this
line, and neither do answers of up to 64 KiB.

Requests that stay open count apart from those: event streams, terminals,
file transfers, A2A calls that wait for their task, and requests that wait
for a sandbox to wake up. Each Supervisor holds up to 1,024, and up to 512
per signed-in caller. Beyond that it refuses them without a wait.

Each range request counts as a separate download. Large request bodies,
history pages and downloads can reach their own limits sooner.

## Errors

A request that the API refuses gets an error status and a body with a `code`
for programs and a `message` for people:

```json
{"code": "session_ended", "message": "the session has ended"}
```

| Status | Code | Means |
| --- | --- | --- |
| 400 | `invalid_request` | The request is not as the API takes it. The message says why. |
| 400 | `host_not_allowed` | A model provider's or an MCP server's URL is at a host that `egress.allowedHosts` does not allow, so sandboxes would not reach it. |
| 400 | `image_not_allowed` | A sandbox's image is in none of the installation's [registries](../configuration.md#sandboxes). |
| 401 | `unauthenticated` | The request has no credential that the API takes. The response's `WWW-Authenticate` asks for a bearer token. A request from a sandbox has no valid token from the egress gateway. |
| 403 | `forbidden` | The caller may not do this: only an administrator, an owner or an editor of the space, or the session's owner may, or the request is from a sandbox and is not for an agent, the agent is not working in its session, or the person for whom it works last signed in too [long ago](../configuration.md#sign-in). |
| 404 | `not_found` | No such resource, or none that the caller sees. |
| 409 | `session_busy` | A turn of the session has not ended, or something else goes on that keeps it from a [fork](./sessions.md#forks). |
| 409 | `session_ended` | The session has ended. |
| 409 | `not_restarted` | The session's [sandbox](./sessions.md#sandbox) goes on as it was. |
| 409 | `not_forked` | The session cannot be [forked](./sessions.md#forks), or not from that turn. |
| 409 | `cancel_unsupported` | The harness cannot stop this [background work](./sessions.md#stopping-background-work) by itself. |
| 409 | `session_not_ended` | The session has not ended: only the record of one that has is deleted. |
| 409 | `agent_deleted` | The agent is deleted. |
| 409 | `declared` | A [resource](../../operate/spaces.md#declaring-a-space) declares what the request changes, or only resources [change its kind](../../operate/spaces.md#changes-by-hand). |
| 409 | `tokens_full` | The caller has 10 [personal tokens](#personal-tokens), the most that a person can have. |
| 409 | `another_person` | The [member](./registry.md#members)'s user name belongs to someone else now. |
| 410 | `body_gone` | The [long value](./sessions.md#long-values) has changed. Read the turn again. |
| 412 | `changed` | The resource changed since the caller read it: see [Changes by others](./registry.md#changes-by-others). |
| 412 | `exists` | The request has `If-None-Match: *`, and there is one of the name. |
| 413 | `too_large` | The request's body is too large. |
| 415 | `unsupported_media_type` | The request's body is not JSON, or does not say so. |
| 416 | `invalid_range` | Request one byte range within the file or the long value. |
| 422 | `not_base64` | The [long value](./sessions.md#long-values) is no file in base64. Read it without `decode`. |
| 429 | `request_busy` | The request did not start. Reduce concurrency and retry later. |
| 429 | `storage_rate` | The upload or the fork exceeds the sender's [creation rate](../configuration.md#storage-per-sender). Retry later. |
| 429 | `storage_full` | The upload or the fork exceeds the sender's [storage allowance](../configuration.md#storage-per-sender). Free space before retrying. |
| 500 | `internal` | The Supervisor failed. Its log says why. |

For HTTP and protocol errors on agent requests, see [A2A errors](./a2a.md#errors).
