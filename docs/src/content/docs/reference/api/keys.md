---
title: Keys and tokens
description: The requests that manage the keys of a space and the personal tokens of people.
---

A [key](../../operate/spaces.md#keys) belongs to a space and acts as itself. A
[personal token](../../operate/spaces.md#personal-tokens) acts as the person who
created it. Send either one as the bearer token of a request.

## Keys of a space

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/keys` | Lists the keys of the space by name, without revoked ones. |
| `GET /v1/spaces/{space}/keys/{name}` | Returns the key. |
| `PUT /v1/spaces/{space}/keys/{name}` | Creates or changes the key, like any [named resource](./overview.md#named-resources). |
| `POST /v1/spaces/{space}/keys/{name}/rotate` | Gives the key a new secret. |
| `DELETE /v1/spaces/{space}/keys/{name}` | Revokes the key, stops its turns and ends its sessions. `204 No Content`. |
| `GET /v1/keys` | Searches the keys of all spaces, newest first. |

```json
{
  "space": "default",
  "name": "slack-bot",
  "role": "user",
  "agents": ["helper"],
  "max_active_sessions": 50,
  "id": "0193a8a4-2b7e-7c10-8f42-1d9e5a6b3c07",
  "begins": "avk_3fK9",
  "expires_at": "2027-03-01T09:00:00Z",
  "used_at": "2026-12-05T14:17:00Z",
  "created_by": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"},
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `role` | Required. `user` or `editor`. |
| `agents` | The only agents that the key can use, also through other agents. Needs the role `user`. Omit it for all agents. |
| `max_active_sessions` | How many [active sessions](../limits.md#senders) the key can have at once. Omit it for the limit of a person. |
| `expires_at` | When the secret expires. Omit it for a key that does not expire. A later `PUT` does not change it, only a rotation. |
| `secret` | The key itself. Only the response that creates or rotates the key has it. |
| `id` | The key's ID as a [caller](./overview.md#identify-the-caller). |
| `begins` | The first characters of the secret. |
| `used_at` | When the secret was last used, to the minute. |
| `replaced` | Earlier secrets that still work, each with `begins`, `expires_at` and `used_at`. |
| `created_by` | Who created the key. |

A list has the keys as `keys`, and as `max_active_sessions` the limit for keys
that set none.

### Rotate a key

The body is a JSON object, which can be empty:

```json
{"expires_at": "2027-06-01T09:00:00Z", "end_now": true}
```

| Field | Meaning |
| --- | --- |
| `expires_at` | When the new secret expires. Omit it for one that does not expire. |
| `end_now` | `true` ends the earlier secrets at once. Otherwise they work for 24 more hours. |

### Search all keys

In `GET /v1/keys`, `q` finds keys by a part of their name, or by the first
characters of a leaked secret. Results come in [pages](./overview.md#pagination).

## Personal tokens

| Request | Does |
| --- | --- |
| `GET /v1/me/tokens` | Lists the caller's tokens by name, without revoked ones. |
| `POST /v1/me/tokens` | Creates a token. `201 Created`. |
| `DELETE /v1/me/tokens/{name}` | Revokes the caller's token. `204 No Content`. |
| `GET /v1/tokens` | Searches everyone's tokens, newest first. |
| `DELETE /v1/tokens/{token}` | Revokes anyone's token by its ID. `204 No Content`. |

```json
{
  "id": "0193a8a4-2b7e-7c10-8f42-1d9e5a6b3c07",
  "name": "laptop-scripts",
  "role": "user",
  "begins": "avp_Hc4e",
  "expires_at": "2027-03-01T09:00:00Z",
  "used_at": "2026-12-05T14:17:00Z",
  "created_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `name` | Required. Lowercase letters, digits and hyphens, at most 63 characters. |
| `role` | Required. The highest role that the token can use: `user`, `editor`, `owner`, or `admin` for an administrator. |
| `expires_at` | When the token expires. Omit it for one that does not expire. |
| `secret` | The token itself. Only the response that creates it has it. |
| `begins`, `used_at` | The same as for a [key](#keys-of-a-space). |
| `person` | Whose token it is. Only in `GET /v1/tokens`. |
| `paused` | `true` if the token does not work because its owner has not [signed in](../configuration.md#sign-in) recently. Only in `GET /v1/tokens`. |

`GET /v1/me/tokens` returns the tokens as `tokens`, and a reason as `unavailable`
if the caller cannot create any. `GET /v1/tokens` takes the same parameters as the
[search for keys](#search-all-keys), and also finds tokens by the name of their
owner.

| Status | Code | Means |
| --- | --- | --- |
| 409 | `exists` | The caller already has a token with this name. |
| 409 | `tokens_full` | The caller already has 10 tokens. |
