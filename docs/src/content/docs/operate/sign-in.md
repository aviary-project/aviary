---
title: Sign-in
description: The credentials that the API takes, which are tokens of OpenID Connect identity providers, personal tokens, keys of spaces and master keys, and what each caller may do in each space.
---

Every request to the API needs a credential, which it carries as a bearer
token: a token of one of your identity providers, with which people and
services sign in, a personal token that a person made, a key of a space, or a
master key of the installation.

```http
GET /v1/me HTTP/1.1
Authorization: Bearer eyJhbGciOiJSUzI1NiIs...
```

## Master keys

Whoever has a master key is an administrator, who may do everything. The chart
creates one in the Secret `aviary-master-key` of the release's namespace. This
prints it:

```bash
kubectl --namespace aviary-system get secret aviary-master-key --output jsonpath='{.data.key}' | base64 --decode
```

Each entry of the Secret is a key, and the logs and the
[audit log](./observability.md#the-audit-log) tell keys apart by the names of
their entries. To replace a key, add an entry, wait about a minute for the
Supervisors to see it, have whoever uses the old key change to the new one, and
delete the old entry. `auth.masterKey.secret` names a Secret of your own in
place of the chart's.

## Keys of a space

A bot, a pipeline or another program calls the API with a key of its space. The
space's owners make it in the app, in the settings of the space, or with the
command:

```bash
aviary --space team-a keys create slack-bot --role user > slack-bot.key
```

The key is shown only then. It is a caller of its own, and not the person who
made it: its sessions are its own, and it stays when that person leaves. With the
role `user` it talks to the space's agents, and with `editor` it also changes
what the space holds and reads everyone's [sessions](#sessions). No key decides
who uses the space.

Give each program a key of its own that can do no more than it needs:

- `--agent reviewer`, which you can repeat, lets the key use only these agents,
  also through each other.
- `--expires 30d` has it expire sooner than after 90 days, and `--expires never`
  not at all.
- `--max-active-sessions 50` lets it have more sessions
  [at work](../reference/configuration.md#per-sender-limits) at once than a
  person, or fewer.

`aviary keys rotate slack-bot` gives the key another secret, and its sessions go
on. The secret before it works for 24 more hours, or no longer with `--end-now`,
for one that has leaked. An administrator finds a leaked key in any space by how
it begins: `aviary keys find avk_3fK9`.

:::caution
`aviary keys delete slack-bot` revokes the key at once. It stops the key's turns,
ends its sessions and deletes their sandboxes, which cannot be undone.
:::

## Identity providers

`auth.issuers` names the identity providers whose tokens the API takes, and
`auth.admins` the users and groups who are administrators:

```yaml
auth:
  issuers:
    - name: Example
      url: https://idp.example.com/realms/company
  admins:
    users: [ada.kim]
    groups: [aviary-admins]
```

An identity provider is named by its issuer URL, exactly as its tokens name
it in `iss`. The Supervisors find its keys through its OpenID Connect
discovery document. A token is accepted if one of the issuers signed it, it
has not expired, and it has a subject (`sub`).

| Field | Means |
| --- | --- |
| `name` | What the app calls the provider, or else the host of its `url`. |
| `url` | The issuer, exactly as its tokens name it. |
| `audiences` | If set, a token must name one of them in `aud`. |
| `claims` | The claims with [the names of a caller](#user-names-and-groups). |
| `prefix` | What the names of the provider's users and groups begin with in Aviary. |
| `replaces` | The `url` of the provider in whose place this one is. |
| `caBundle` | If set, the PEM certificates that sign the issuer's, in place of the public authorities. |

Without `audiences`, the API accepts a token that the issuer gave for any
application. That lets a person reuse a token from another service, such as
an AI gateway in front of both, but it also lets anyone who holds such a
token call Aviary as its owner. Set `audiences` if that is not what you
want.

Aviary does not issue tokens: a person signs in to the identity provider in
a browser, as [`aviary login`](#the-aviary-command) has them do, and a
service uses its own credentials, such as the client credentials grant. To
try sign-in on a local cluster, see
[Development](../contribute/development.md#sign-in-with-the-local-keycloak).

### User names and groups

Spaces and `auth.admins` name people and services by their user name or by their
groups, which Aviary reads from their tokens. `claims` says where to find them:

```yaml
claims:
  username: preferred_username
  name: name # shown to others
  groups: groups
```

These are the defaults. Name a nested claim by its dotted path, such as
`realm_access.roles` in Keycloak's tokens. A caller without a user name in the
token has its `sub` in place of one. The case of a user name does not matter,
and that of a group does.

:::caution
Use a claim that people cannot change themselves at the provider. Whoever has
the user name of an administrator is one.
:::

If there are several providers, all but one need a `prefix`, such as `partner:`.
The provider's user `ada` is then `partner:ada` in Aviary. Choose a prefix that
no name of the other providers begins with.

### Replacing a provider

People who come from a new provider are new to Aviary, even if they had an
account at the old one. To have them keep their sessions and roles, set
`replaces` of the new provider to the `url` of the old one. Whoever signs in is
then the person who had the same user name at the old provider, so set it only
if the user names at both are the same people's.

## Personal tokens

A person who signs in makes tokens for their own scripts and tools, which call
the API as that person. They do so in the app, in their settings, or with the
command:

```bash
aviary tokens create laptop-scripts --role user > laptop.token
```

The token is shown only then. Its sessions are the person's, so they go on with
them in the app. With `--role`, `user` by default, it does what this role does,
in each space no more than the person may. `--expires` is that of
[keys](#keys-of-a-space).

Personal tokens work while the person signs in now and then: they stop
[`auth.signInDays`](../reference/configuration.md#sign-in) after the last time,
30 by default, and go on once the person signs in again. Give a program that runs
without anyone a key of its space instead.

`aviary tokens delete laptop-scripts` revokes a token. An administrator finds
anyone's by how it begins or by the person's name, with
`aviary tokens find avp_Hc4e`, and revokes it with `aviary tokens delete --id`.

People make personal tokens only if their provider has `audiences`: otherwise a
token that they gave another application could make one. Set
`auth.personalTokens` to `false` for an installation without them.

:::caution
A token with the role `owner` or `admin` can add members and make keys, which stay
when the token is revoked. The [audit log](./observability.md#the-audit-log) tells
what was done with each token.
:::

## Roles

A caller who signs in has the highest role that its user name and its groups give
it.

| Role | Given by | Can |
| --- | --- | --- |
| Administrator | `auth.admins` | Create and delete spaces, do what an owner can in every space, and read the whole [audit log](./observability.md#the-audit-log). |
| Owner of a space | The space's [members](./spaces.md#who-uses-a-space) | Do what an editor can, decide who the space's members are, make its [keys](#keys-of-a-space), stop and end everyone's sessions, and read the space's [audit log](./observability.md#the-audit-log). |
| Editor of a space | The space's members, or a key | Do what a user can, see and change the space's agents, sandboxes, model providers, MCP servers and secret stores, and read who changed them and everyone's [sessions](#sessions). |
| User of a space | The space's members, or a key | See the space's agents, talk to them, and read their own sessions. |

A caller without a role in a space does not see it or anything in it. The
API reference lists which requests each role may make: see
[Who may call what](../reference/api/overview.md#who-may-call-what).

[`GET /v1/me`](../reference/api/overview.md#who-calls), or
`aviary whoami`, shows the user name and the groups that Aviary read from the
caller's token, and its roles.

## Sessions

Only the session owner can send messages, answer requests, run commands,
change workspace files, restart the sandbox and fork the session. The owners of its
space can also cancel tasks, stop background work, end sessions and delete
their records. In the sessions of a [key](#keys-of-a-space), they can also
answer requests.

A space's editors and owners can read and follow all sessions in the space, and
its users only their own. This includes files and output that an agent fetched
with the session owner's token. A turn's record identifies who answered or
cancelled it.

Changing sign-in settings leaves session ownership intact. A session that was
opened with a master key continues only with one. If you remove the identity
providers, you can read and administer the sessions of those who signed in, but
not act as their owners. The gateway stops forwarding user tokens.

## Users' tokens

A model provider or an MCP server can use the token of the turn's sender in
place of a key of its own, such as an AI gateway that knows your users.
Register it with `--user-token`, or `"auth": "user_token"` over the API.
Its host must be listed in `auth.userTokenHosts`:

```yaml
auth:
  userTokenHosts:
    - https://ai-gateway.example.com
```

The egress gateway adds the token to the requests, so the sandbox never
holds it. The Supervisors keep one token of each caller in the event log
until it expires, sealed with the installation's
[encryption key](./installation.md#encryption-keys). Of the tokens that a
caller's requests bring, it is the one that was issued last. If people use
several clients, the hosts must take the tokens of each. Without an
encryption key, providers and servers cannot use users' tokens.

A turn can outlast its sender's token as long as one of their clients sends
requests with newer ones. The app does so while it is open, even in a hidden
tab: it renews its token ahead of time while the person has unfinished turns
or background work. For this, the identity provider must give the app a
refresh token, and its access tokens should last at least five minutes,
since browsers slow down hidden tabs. If it gives one only with the scope
`offline_access`, set the app's scopes in `AVIARY_SCOPES`, an environment
variable of its image, such as `openid offline_access`.

When the last token expires, requests that need it are refused until the
person opens the app again or sends a request with a newer one. For agents that work
unattended, such as overnight, or for a [key](#keys-of-a-space), give the
provider or the server a key of its own instead. Aviary passes on neither keys
nor personal tokens.

Whoever runs such a host can act as the people whose tokens it gets, and make
personal tokens as them. List only hosts that you trust with that.

## Clients

**A2A clients** find the identity providers in each Agent Card's
`securitySchemes`. Reading the card takes a credential too.

**Agents** in sandboxes call other agents as the sender of their turn, with
the sender's space roles, for up to 30 days after the sender last signed in:
[`auth.signInDays`](../reference/configuration.md#sign-in) changes that. They
see only the tasks of their own conversation, and cannot answer what a task
asks.

`GET /healthz`, `GET /readyz`, `GET /v1/auth` and the metrics port need no
credential.

### The app

The app has people sign in with the identity provider, or with a key at its
address `/sign-in`. Without an identity provider, it asks for a key.

To open it on your own machine without signing in, give its image a master key
in the environment variable `AVIARY_KEY`. Its server then adds the key to the
requests of whoever opens the app at `localhost`, for example through
`kubectl port-forward`. **Never expose an app that has a key**: whoever reaches
it by that name, such as another pod or through a proxy, is an administrator.
With an identity provider, the API does not take the key from the app.

### The aviary command

Without an identity provider, the command reads the master key from the cluster
with your kubeconfig, and there is nothing to set up.

`aviary login` signs a person in through a public client of one of the
identity providers, which `auth.cli` names:

```yaml
auth:
  cli:
    issuer: https://idp.example.com/realms/company
    clientId: aviary-cli
```

Register the client as a public client that allows the device
authorization grant. The command then shows a page and a code to enter
there, in a browser on any device, which also works over SSH. Without that
grant, the client must allow the authorization code flow with PKCE,
redirecting to `http://127.0.0.1` at any port, and the person opens the
page in a browser on the same machine. If `audiences` is set, the client's
tokens must name one of them. The command asks for the scopes `openid` and
`offline_access`, for a refresh token that outlasts the sign-in session:
set `auth.cli.scopes` if the identity provider needs others.

```bash
aviary login
```

With a key or a personal token in place of that, `aviary login --key` asks for
it.

The token goes to `~/.config/aviary/token`, or to the file at
`--token-file` or `$AVIARY_TOKEN_FILE`, with its refresh token next to it,
both readable only by you. The command renews the token before it expires.
`aviary logout` deletes both. A tool that gets tokens in another way can
write the file instead: the command reads it for each request.

## Logs

The Supervisors log each request with its caller's `user` (subject) and
`issuer`, and the name of a personal token or a key as its `credential`, with the
`space` of a key of a space. A refused credential is logged with the reason, and of
a key or a personal token only how it begins. For a request about someone else's
session, `owner` is the ID of whose it is. The egress gateway's
[log](./egress.md#the-log) names whose session the traffic is for.
