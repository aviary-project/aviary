---
title: API overview
description: The conventions, permissions and errors that all requests of the API share.
---

The API has two parts. Requests under `/v1` manage spaces, agents and sessions.
Requests under `/a2a` talk to agents over the [A2A protocol](./a2a.md).

## Conventions

- **Address.** Inside the cluster, the API is at
  `http://aviary-supervisor.<namespace>`, with the namespace of the release.
  The address of the [app](../../operate/installation.md#install-the-app)
  serves it too. Web pages can only call the API at their own address, since it
  allows no cross-origin requests.
- **Credentials.** Send a bearer token in the `Authorization` header: a token
  of an [identity
  provider](../../operate/sign-in.md#connect-an-identity-provider), a
  [personal token](./keys.md#personal-tokens), a
  [key](./keys.md#keys-of-a-space) or the
  [master key](../../operate/sign-in.md#master-key).
- **Bodies.** Send JSON with `Content-Type: application/json`, or the file
  itself if you upload a [file](./a2a.md#files) or a
  [workspace file](./sandbox.md#workspace-files). Unknown fields are refused
  under `/v1`, and ignored in requests to agents.
- **Responses.** Ignore fields that you do not know. Fields without a value,
  and some counts of 0, are left out.
- **IDs.** Sessions, turns and files have UUIDs. To sort the turns of a
  session, use their `seq`, not their ID.
- **Times.** RFC 3339 in UTC. Only [statistics](./sessions.md#statistics) use
  the time zone that you ask for.

## Errors

A refused request returns a `code` for programs and a `message` for people:

```json
{"code": "session_ended", "message": "the session has ended"}
```

After `503` or `429`, except for `storage_full`, retry later. These codes are
common to many requests. The others are on the pages of the requests, and
agents have [their own errors](./a2a.md#errors).

| Status | Code | Means |
| --- | --- | --- |
| 400 | `invalid_request` | The request is not valid, for the reason in the message. |
| 400 | `host_not_allowed` | The URL's host is not an [allowed host](../../operate/egress.md#allowed-hosts). |
| 400 | `image_not_allowed` | The image is not in an [allowed registry](../configuration.md#sandboxes). |
| 401 | `unauthenticated` | The [credential](#conventions) is missing, unknown, expired or revoked. |
| 403 | `forbidden` | The caller lacks the [permission](#permissions). |
| 404 | `not_found` | There is no such resource, or the caller cannot see it. |
| 409 | `agent_deleted` | The agent is deleted. |
| 409 | `declared` | Only [Kubernetes resources](#named-resources) can change this. |
| 409 | `session_ended` | The session has [ended](./sessions.md#end-a-session). |
| 412 | `changed` | The resource has changed since you [read it](#named-resources). |
| 412 | `exists` | The request has `If-None-Match: *`, and the [name](#named-resources) is taken. |
| 413 | `too_large` | The body is larger than its [limit](../limits.md#api-requests). |
| 415 | `unsupported_media_type` | The request has a body without `Content-Type: application/json`. |
| 429 | `request_busy` | There are too many [requests at once](../limits.md#api-requests). |
| 429 | `storage_full` | The sender's [storage](../limits.md#storage-per-sender) is full until records are deleted. |
| 429 | `storage_rate` | The sender stores data [too fast](../limits.md#storage-per-sender). |
| 500 | `internal` | The Supervisor failed, and logged the cause. |

## Pagination

Long lists come in pages, newest first. They take these parameters, unless
their page says otherwise:

| Parameter | Meaning |
| --- | --- |
| `limit` | Entries per page, from 1 to 100. The default is 20. |
| `before` | Only entries older than this one. Pass the ID of the last entry that you have. |

The [audit log](./spaces.md#audit-log) and the
[searches for keys and tokens](./keys.md#search-all-keys) return `"more": true`
while there are older entries. For other lists, continue until a page is empty.

## Identify the caller

`GET /v1/me` returns who the caller is to Aviary:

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

| Field | Meaning |
| --- | --- |
| `id` | The caller's ID in Aviary. It does not change. |
| `kind` | `person` for people and services that sign in, also with a personal token. `key` for a key of a space, `admin` for a master key. |
| `name` | The name that others see. |
| `issuer`, `subject` | The caller's identity provider, and the ID there. |
| `user`, `groups` | The [names](../../operate/sign-in.md#user-names-and-groups) that make the caller a [member](./spaces.md#members) of spaces. |
| `admin` | `true` for administrators. |
| `roles` | The caller's role in each space: `user`, `editor` or `owner`. |
| `token` | The name of the personal token that the request used. |
| `expires_at` | When that token, or the key, expires. |
| `working` | `true` while the caller has an unfinished turn or background work. |

`GET /v1/auth` returns how people sign in. It needs no credential:

```json
{
  "issuers": [{"name": "Example", "url": "https://idp.example.com/realms/company"}],
  "cli": {
    "issuer": "https://idp.example.com/realms/company",
    "client_id": "aviary",
    "scopes": ["openid", "offline_access"]
  }
}
```

`issuers` is empty if the API accepts only keys. `cli` is the
[client](../../operate/sign-in.md#register-a-client) that the CLI and the app
sign people in with, if the installation names one.

## Permissions

The caller's [role](../../operate/spaces.md#roles) in a space decides what it
can do there. In a session, it also matters who owns it: the person or key that
started it. All master keys count as one owner.

Without the permission, a request fails with `403 forbidden`. Spaces, agents
and sessions that the caller cannot see are reported as `404 not_found`.

### Every caller

Every caller can use `GET /v1/me` and `GET /v1/spaces`. People who signed in
with an identity provider can also manage their own
[personal tokens](./keys.md#personal-tokens).

### Roles in a space

| Action | User | Editor | Owner |
| --- | --- | --- | --- |
| Read agents and their cards | ✓ | ✓ | ✓ |
| Start sessions, and upload files for messages | ✓ | ✓ | ✓ |
| Follow the [events](./events.md#events-of-a-space) of what they can read | ✓ | ✓ | ✓ |
| Create, change and delete agents | | ✓ | ✓ |
| All requests for sandbox definitions, model providers, MCP servers and secret stores | | ✓ | ✓ |
| Read the [audit log](./spaces.md#audit-log) | | For what they can change | ✓ |
| All requests for members and keys | | | ✓ |

### Roles in a session

| Action | Session owner | Editor of the space | Owner of the space |
| --- | --- | --- | --- |
| List, read and follow the session, with its turns, tasks, files and background work | ✓ | ✓ | ✓ |
| Send messages, fork the session, change its title | ✓ | | |
| Run commands, change workspace files, restart the sandbox | ✓ | | |
| Resize the sandbox, turn MCP servers on or off | If also an editor | | |
| Answer approval requests and surfaces | ✓ | | If a key owns the session |
| Cancel tasks, stop background work, end the session, delete its record | ✓ | | ✓ |

The session owner also needs a role in the space. Until a message names an
uploaded file, only its uploader can read it.

### Administrators

Administrators can do what an owner can, in every space. Only they can:

- create and delete spaces
- remove the last owner of a space, or give them another role
- read the audit log of all spaces
- search everyone's [keys](./keys.md#search-all-keys) and
  [personal tokens](./keys.md#personal-tokens), and revoke those tokens

### Agents

An [agent that calls from its
sandbox](../../operate/egress.md#agents-that-call-agents) acts as the owner of
its session, but can only call agents. It can do so while it works, but not
from a command that outlives the turn. It reads and cancels only tasks in its
own conversation, and cannot answer requests or edit messages.

## Named resources

[Agents and what they use](./registry.md), [members](./spaces.md#members) and
[keys](./keys.md#keys-of-a-space) are addressed by name and follow the same
rules:

- **Names** have lowercase letters, digits and hyphens, with a letter or digit
  at both ends, and at most 63 characters, or 32 for an MCP server. They cannot
  change. Members have the names of their
  [users and groups](./spaces.md#members) instead.
- **`PUT`** creates the resource, or replaces the one with this name. It
  returns the result with `201 Created` or `200 OK`.
- **The body of a `PUT`** is the whole resource: a field that you leave out is
  removed. To change one field, get the resource, edit it and send it back.
  Fields that Aviary sets, such as `created_at`, are ignored. Leave out `space`
  and `name`, or send them as in the response.
- **`DELETE`** returns `204 No Content`.
- **To create only**, send `If-None-Match: *`. If the name is taken, the `PUT`
  fails with `412 exists`.
- **To avoid overwriting a change**, send the `ETag` header from the `GET` of
  the resource as `If-Match`. If the resource has changed since, a `PUT`, a
  `DELETE` or the rotation of a key fails with `412 changed`. Read it again and
  repeat your change.
- **Declared resources** have `"declared": true`. Only their
  [Kubernetes resource](../resources.md) can change them: `PUT` and `DELETE`
  fail with `409 declared`. The same applies to kinds that the space
  [restricts](../../operate/gitops.md#restrict-changes-by-hand), except that a
  key can always be revoked.

## Health checks

`GET /healthz` returns `204 No Content` while the server runs. `GET /readyz`
returns `204` when the Supervisor is ready for traffic, and `503` while it
starts, stops or is stuck. Both need no credential.
