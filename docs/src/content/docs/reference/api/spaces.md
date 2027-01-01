---
title: Spaces
description: The requests that manage spaces and their members, and read the audit log.
---

A [space](../../operate/spaces.md) has its own members, and holds
[agents and what they use](./registry.md). [Keys](./keys.md) of a space have
their own page.

## Spaces

| Request | Does |
| --- | --- |
| `GET /v1/spaces` | Lists the spaces where the caller has a role, sorted by name. Administrators get all spaces. |
| `PUT /v1/spaces/{space}` | Creates the space. Needs no body. `201 Created`, or `200 OK` if the space exists. |
| `DELETE /v1/spaces/{space}` | Deletes the space and [everything in it](../../operate/spaces.md#delete-a-space). `204 No Content`. |

```json
{
  "editable": true,
  "spaces": [
    {
      "name": "team-a",
      "created_at": "2026-12-01T09:00:00Z",
      "declared": true,
      "editable": ["agents", "keys"],
      "role": "owner",
      "owners": [{"group": "team-a-leads"}]
    }
  ]
}
```

The `editable` of the list is `true` if the caller can create spaces, and
delete the undeclared ones. Each space has these fields:

| Field | Meaning |
| --- | --- |
| `name` | At most 56 characters, and otherwise like the name of any [named resource](./overview.md#named-resources). |
| `declared` | `true` if a [Space resource](../resources.md#space) declares the space. Only the resource can then delete it. |
| `editable` | What people can [change by hand](../../operate/gitops.md#restrict-changes-by-hand): `members`, `keys`, `secret_stores`, `model_providers`, `mcp_servers`, `sandboxes`, `agents`. |
| `role` | The caller's role. Absent for an administrator who has none there. |
| `owners` | The [members](#members) who own the space, each with `user` or `group`, and `person` if known. |

`If-None-Match: *` makes the `PUT` fail with `412 exists` if the space exists.
Spaces have no `ETag`.

## Members

The path names a member by `kind`, which is `users` or `groups`, and by the
user name or the group, with each `/` as `%2F`.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/members` | Lists the members as `members`, groups first, and the people with each role as `roles`. |
| `GET /v1/spaces/{space}/members/{kind}/{name}` | Returns the member. |
| `PUT /v1/spaces/{space}/members/{kind}/{name}` | Adds the member, or changes its role. |
| `DELETE /v1/spaces/{space}/members/{kind}/{name}` | Removes the member. |
| `GET /v1/spaces/{space}/candidates` | [Finds users and groups](#find-users-and-groups) to add. |

```json
{
  "user": "ada.kim",
  "role": "editor",
  "person": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"},
  "also": {"role": "user", "by": "groups/team-a"},
  "active_at": "2026-12-05T14:17:00Z",
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `role` | Required. `user`, `editor` or `owner`. |
| `user`, `group` | The user name in lowercase, or the group, with the [prefix](../../operate/sign-in.md#user-names-and-groups) of the identity provider. At most 255 characters. |
| `person` | Who the user is, after their first sign-in. |
| `also` | The highest role that the user has through another member. Only in the response for one member. |
| `people` | For a group: the `count` of its people who have signed in, and as `latest` a few who were active last. |
| `active_at` | When the user, or someone in the group, last got a token from the identity provider. |
| `added_by` | Who added the member. Absent for a declared one. |

`roles` has the same `count` and `latest` for each role. Everyone counts once,
for their highest role.

A user whom you add is one person. If the user name later belongs to someone
else, they do not get the role, and a `PUT` fails with `409 another_person`
until you remove the member. To add the right person, send their `id` as
`{"person": {"id": "…"}}`. The `PUT` then also fails if the user name is
someone else's.

### Find users and groups

`GET /v1/spaces/{space}/candidates` searches everyone who has signed in to
Aviary, and returns a few users and groups. `q` is a part of a name, a user
name or a group. It ignores case:

```json
{
  "candidates": [
    {
      "user": "ada.kim",
      "person": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"},
      "role": "user",
      "by": "groups/team-a"
    },
    {"group": "team-a-leads", "people": 12}
  ]
}
```

| Field | Meaning |
| --- | --- |
| `people` | How many people of the group have signed in. |
| `role`, `by` | The highest role that they already have in the space, and the member that gives it. |

## Audit log

The [audit log](../../operate/observability.md#audit-log) records changes of
spaces and what they hold, and what people did in the sessions of others.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/audit` | Lists the entries of the space. |
| `GET /v1/audit` | Lists the entries of all spaces, including deleted ones. |

Entries come in [pages](./overview.md#pagination), newest first. A page can be
shorter than `limit` although `more` is `true`. These parameters select
entries:

| Parameter | Meaning |
| --- | --- |
| `kind` | Only entries of this kind. Repeat it for more kinds. |
| `name` | Only entries with this `name`. |
| `q` | Only entries with this text in `name`, `credential`, `agent`, or the name of `by` or `owner`. Ignores case. |

```json
{
  "more": true,
  "entries": [
    {
      "id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714",
      "at": "2026-12-01T09:05:00Z",
      "space": "team-a",
      "by": {"id": "0193a8a1-1b2c-7e4d-9a55-0c4f7d2e6b31", "kind": "person", "name": "Ada Kim"},
      "action": "update",
      "kind": "agents",
      "name": "helper",
      "before": {"model": "gpt-5.2"},
      "after": {"model": "gpt-5.2-mini", "mcp_servers": ["search"]}
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `by` | Who did it. |
| `credential` | The name of the master key or personal token that they used. |
| `resource` | Instead of `by`: the Kubernetes resource that declared the change, such as `Agent/helper`. The audit log of the cluster shows who changed it. |
| `action` | `create`, `update` or `delete`. For a session, `stop`, `answer`, `end`, or `delete` for its record. |
| `kind` | `sessions`, `spaces`, or one of the kinds in `editable` [of a space](#spaces). `GET /v1/audit` also has `tokens`. |
| `name` | The name of what changed, such as `helper`, or `users/ada.kim` for a member. For a session, its ID. |
| `before`, `after` | The fields that changed, with their old and new values. |
| `owner` | Who owns the session or the personal token. |
| `agent` | The agent of the session. |

Values that can be secret are left out. `…` stands for the plain text of a key,
a header or an environment variable. A field that is the same in `before` and
`after` has a secret that was replaced.
