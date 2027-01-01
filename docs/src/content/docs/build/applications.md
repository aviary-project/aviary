---
title: Build an application
description: What your own application needs to serve agents to many users.
---

An application can have its own users and interface, and run its agents on
Aviary. This page covers what it needs beyond
[calling an agent](./call-an-agent.md).

## Authenticate users

Usually, your backend calls Aviary with a [key](../operate/spaces.md#keys) of
a space. Aviary then sees all your users as one sender. Your application has
to record which user started which session, check it for every request, and
limit what each user can do.

:::caution
Anyone who has the key can read and continue the sessions of all your users.
Keep it out of browsers.
:::

By default, a key has the limits of one person. Ask the operator to
[raise them](../operate/capacity.md#shared-keys).

If your users sign in with the
[identity provider](../operate/sign-in.md#connect-an-identity-provider) that
Aviary uses, you can send their access tokens instead. The tokens must name
one of the installation's `audiences`. Each user then owns their sessions,
with their own [role](../operate/spaces.md#roles) and limits.

In both cases, send the requests through your backend. A web page at another
address [cannot call the API](../reference/api/overview.md#conventions).

## Map teams to spaces

Agents, model providers and MCP servers belong to a
[space](../operate/spaces.md). If others must not use the agents of a team,
give the team its own space. A key works in one space only, so your
application needs one for each.

To create spaces from your application, give it a
[master key](../operate/sign-in.md#master-key), which grants full access to
the installation.

## Show a conversation

1. List the [turns](../reference/api/turns.md#list-turns) of the session with
   `GET /v1/sessions/{session}/turns`. Each contains the user's message, and
   what the agent said and did.
   [Long values](../reference/api/turns.md#long-values) are cut, and have to
   be read separately.
2. Follow a turn that has not ended with `SubscribeToTask`. Ask for the
   [activity extension](../reference/extensions/activity/v1.md) to also
   receive thoughts and tool calls.
3. Follow the
   [events of the session](../reference/api/events.md#events-of-a-session) for
   everything else, such as messages from other clients and background work.

After a turn, an agent can write
[follow-ups](../reference/api/background-work.md#follow-ups) by itself, for
example when a command in the background ends. Show them below the turn, since
no A2A task contains them. Mark turns with
[`forgotten_at`](../reference/api/turns.md#forgotten-turns): the agent no
longer remembers them.

Agents can also draw forms and charts, if your client shows
[surfaces](../reference/api/surfaces.md).

:::caution
Do not load pictures that a reply links to. An agent can
[send data to any host](../operate/security.md#egress) in their addresses.
:::

Aviary keeps a conversation until you
[end its session and delete its record](../reference/api/sessions.md#end-a-session).

## Measure usage

For the requests and tokens of a space and of each agent in a period, read the
[statistics](../reference/api/sessions.md#statistics). They leave out sessions
that the caller cannot read, and all sessions of deleted agents. Read them
before you delete an agent.

To charge users who share a key, add up the `usage` of their
[sessions](../reference/api/sessions.md#session-fields). Do this before you
delete a session's record, which deletes its usage too.

The numbers [come from the harness](../start/overview.md#limitations). They
can leave out some tokens, for example of subagents.
