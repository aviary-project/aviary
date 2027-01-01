---
title: Spaces and access
description: Give each team its own agents, and decide who and what can use them.
---

A space holds agents and everything that they use, and has its own members. Give
each team its own space. A new installation has none.

You can manage spaces in the app, or with the
[CLI](../use/command-line.md#install) as shown here. To keep them in Git,
[declare them](./gitops.md) as Kubernetes resources.

## Create a space

```bash
aviary spaces create team-a
```

## Roles

| Role | Can |
| --- | --- |
| User | Talk to the space's agents, and read their own sessions |
| Editor | Also change what the space holds, and read everyone's sessions |
| Owner | Also manage members and keys, and end everyone's sessions |
| Administrator | Do all that an owner can, in every space, and create and delete spaces |

Members of a space are users, editors or owners. Administrators are the people in
[`auth.admins`](./sign-in.md#connect-an-identity-provider) and everyone who has a
[master key](./sign-in.md#master-key).

If someone has several roles in a space, such as through two groups, the highest
one counts. People without a role in a space cannot see it. The API reference
lists the [role that each request needs](../reference/api/overview.md#permissions).

## Add members

Members sign in with your
[identity provider](./sign-in.md#connect-an-identity-provider). Add them by group
or by user name:

```bash
aviary --space team-a members create groups/team-a-leads --role owner
aviary --space team-a members create groups/team-a --role user
aviary --space team-a members create users/ada.kim --role editor
```

Use the names that [Aviary reads from tokens](./sign-in.md#user-names-and-groups).
A member that you add by user name is the person who has signed in with it, or else
the first who does. If your provider later gives the name to someone else, they do
not get the role. Administrators in `auth.admins` and
[declared members](./gitops.md#add-members) are different: they follow the name.

## Keys

Bots, pipelines and other programs call the API with a key of the space:

```bash
aviary --space team-a keys create slack-bot --role user > slack-bot.key
```

The key is shown only once. It acts as itself, not as the person who created it.
It owns its sessions, and keeps working after that person leaves.

Give each program its own key, with only the rights that it needs:

- `--role` is `user` or `editor`. A key cannot be an owner.
- `--agent helper` limits the key to this agent. Repeat it for more agents.
- `--expires` sets the lifetime: a duration such as `30d`, or `never`. The
  default is 90 days.

A key that serves many people needs [higher limits](./capacity.md#shared-keys).

To replace the secret of a key and keep its sessions, rotate it:

```bash
aviary --space team-a keys rotate slack-bot > slack-bot.key
```

The new secret expires after 90 days, unless you set `--expires`. The old one works
for 24 more hours. If it leaked, add `--end-now`. Administrators can find a leaked
key in any space by its first characters, as in `aviary keys find avk_3fK9`.

:::caution
`aviary keys delete` also ends the sessions of the key and deletes their
sandboxes, with all files in them. You cannot undo it.
:::

## Personal tokens

People who sign in can create tokens for their own scripts:

```bash
aviary tokens create laptop-scripts --role user > laptop.token
```

The token acts as this person, in each space with at most the given role. Its
sessions are the person's own. Like a key, it expires after 90 days unless you set
`--expires`.

A token pauses if the person does not sign in for the number of days in
[`auth.signInDays`](../reference/configuration.md#sign-in), until the next
sign-in. Give programs that run unattended a [key](#keys) instead.

A token with the role `owner` or `admin` can add members and create keys, which
stay after you revoke the token. The [audit log](./observability.md#audit-log)
shows what was changed with each token.

People can create tokens only if their provider has
[`audiences`](./sign-in.md#connect-an-identity-provider). To turn personal tokens
off, set `auth.personalTokens` to `false`.

## Access to sessions

The person or key that started a session owns it. Only the session owner can
continue it: send messages, answer requests and work in its sandbox. Not even an
administrator can do this for someone else. The only exception is a session of a
key, where space owners can answer requests.

Sessions that were started with a master key belong to everyone who has one. They
can only be continued with a master key, not by an administrator who signs in.

Reading a session includes its files. Editors can therefore also read what an agent
fetched with the session owner's own [token](./secrets.md#user-tokens).

## Revoke access

```bash
aviary --space team-a members delete users/ada.kim
```

This takes effect with the next request. Open streams and terminals end within a
minute, and queued messages do not start after that. A turn that is already running
continues.

If someone leaves a group or the company, change that at your identity provider.
The change takes effect with their next token. If they do not sign in again, their
last access token works until it expires. Their personal tokens and open terminals
work for up to `auth.signInDays`, 30 days by default.

An administrator can revoke personal tokens at once. `find` shows their IDs:

```bash
aviary tokens find ada
aviary tokens delete --id <id>
```

## Delete a space

```bash
aviary spaces delete team-a
```

:::caution
This cancels all turns, ends all sessions and deletes their sandboxes, with all
files in them. It also deletes everything that the space holds, and revokes its
keys. You cannot undo it.
:::

The messages of its sessions stay. If they must go too,
[delete them first](./storage.md#retention).
