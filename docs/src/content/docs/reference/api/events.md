---
title: Event streams
description: The server-sent events that report changes in a space and in a session.
---

Two requests stay open and send an event when something changes:

| Request | Reports |
| --- | --- |
| `GET /v1/spaces/{space}/events` | [Changes in a space](#events-of-a-space): its agents, its sessions and what the agents use. |
| `GET /v1/sessions/{session}/events` | [Changes in a session](#events-of-a-session): its turns, its background work and its sandbox. |

For the output of a turn, [subscribe to its task](./a2a.md#streams) instead.

Both streams send server-sent events with JSON as `data`:

- An event contains the whole object in its current state, not the difference. Keep the
  newest one.
- Events of different objects can arrive in any order.
- In quiet periods, a stream sends comments.
- A stream ends after a [few minutes](../limits.md#timeouts), or earlier if the
  caller's access changes or the client reads too slowly. Connect again.

## Events of a space

```http
event: agent
data: {"space": "default", "name": "helper", "sandbox": "codex", "provider": "openai", "model": "gpt-5.2", …}

event: deleted
data: {"kind": "mcp_server", "name": "search"}
```

The stream does not start with the current state. Open it first, and then read what
you show. Do the same each time that you connect again.

| Event | Data | Sent when |
| --- | --- | --- |
| `space` | The [space](./spaces.md#spaces). | The space, its members, its keys or its secret stores change. |
| `agent` | The [agent](./registry.md#agents). | An agent is created or changes. |
| `model_provider`, `mcp_server`, `sandbox` | The [model provider](./registry.md#model-providers), [MCP server](./registry.md#mcp-servers) or [sandbox definition](./registry.md#sandboxes). | One is created or changes. |
| `session` | The [session](./sessions.md#session-fields). | A session that the caller can read starts, changes or ends. |
| `deleted` | The `kind`, which is the name of an event above, and the `name`. For a session, the `kind` and the `id`. | Something is deleted. For a session, this means its [record](./sessions.md#end-a-session). |

After the space itself is deleted, the stream ends.

## Events of a session

```http
event: session
data: {"id": "0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4", "space": "default", "agent": "helper", "sandbox": "awake", …}

event: background
data: {"work": [], "approvals": [], "tracked": true}

id: 1733400000000-0
event: task
data: {"task": "0193a8b5-91c4-7e0a-b6d8-4f2a7c9e1b35", "seq": 2, "sender": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"}}
```

The stream starts with the current `session` and `background`, and the newest
`context`, `title`, `sandbox` and `resources`, if there are any. It ends after the
`session` event with an `ended_at`.

| Event | Data | Sent when |
| --- | --- | --- |
| `session` | The [session](./sessions.md#session-fields). | One of its fields changes. |
| `background` | The [list of background work](./background-work.md#list-background-work). `response` is the last [follow-up](./background-work.md#follow-ups) to the newest turn. | The stream starts. |
| `work` | A [piece of background work](./background-work.md#list-background-work). | It starts, changes or ends. |
| `approval` | An [approval request](./background-work.md#approvals) of background work. | It arrives, is answered or is closed. |
| `output` | Empty. | Background work has more [events](./background-work.md#events). Read the events of the work that you show. |
| `task` | `task`: the ID of the turn. `seq`, `sender` and `replaces` are [fields of the turn](./turns.md#turn-fields). | Someone sends a message. |
| `context` | `used`: the tokens in the harness's context. `size`: how many fit in it. Without `size`, `used` is an estimate. | The harness reports it, or a turn ends. |
| `title` | `title`: a name for the conversation. | The harness gives it one. |
| `sandbox` | `task`, and the `state` of its sandbox: `starting` for a new one or `waking`, then `ready`, or `ended` if the turn ended first. | The sandbox gets ready for a turn. |
| `resources` | `cpu` in cores and `memory` in bytes, each with `used` and `limit`, and the time as `at`. | Every few seconds while a turn runs and does not wait for an answer. |

Turns run in the order of their `seq`, which can differ from the order of the `task`
events. A `title` event does not change the title of the session. To use the title,
send it with `PUT /v1/sessions/{session}`.

### Connect again

Some events have an `id`. To get the events after it, send the last `id` that you
received in the `Last-Event-ID` header. The stream starts with `session` and
`background` again, and continues from there.

Events that are no longer in the [event log](../configuration.md#event-log) are
missing. If the `last_turn` of the session is newer than the turns that you have,
[list the turns](./turns.md#list-turns).
