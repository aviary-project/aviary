---
title: Sessions
description: The requests that list, read, fork and end sessions.
---

A session is one conversation with an agent, in its own sandbox. It starts with
the first message that a client [sends](./a2a.md#send-a-message) without a
context, and has the same ID as its A2A context.

| Request | Does |
| --- | --- |
| `GET /v1/spaces/{space}/sessions` | [Lists](#list-sessions) the sessions of a space. |
| `GET /v1/spaces/{space}/agents/{agent}/sessions` | Lists the sessions of an agent. |
| `GET /v1/spaces/{space}/sessions/recent` | Lists the [recent sessions](#recent-sessions) of each agent. |
| `GET /v1/spaces/{space}/sessions/stats` | Returns [statistics](#statistics). |
| `GET /v1/sessions/{session}` | Returns the session. |
| `PUT /v1/sessions/{session}` | Sets the `title` from the body, not blank and at most 200 characters, and returns the session. |
| `PUT /v1/sessions/{session}/mcp-servers/{server}` | Turns an [MCP server](#mcp-servers) on or off. |
| `DELETE /v1/sessions/{session}/mcp-servers` | Undoes the session's changes to its [MCP servers](#mcp-servers). |
| `POST /v1/sessions/{session}/fork` | [Forks](#forks) the session. `201 Created`. |
| `GET /v1/sessions/{session}/calls` | Lists the [calls](#calls) to other agents. |
| `DELETE /v1/sessions/{session}` | [Ends](#end-a-session) the session and returns it. |
| `DELETE /v1/sessions/{session}/record` | Deletes the [record](#end-a-session) of an ended session. `204 No Content`. |

## List sessions

The lists of a space and of an agent return `{"sessions": […]}` in
[pages](./overview.md#pagination), newest first. They leave out sessions that the
caller [cannot read](./overview.md#permissions), and sessions of deleted agents, which
only `id` finds. Filters combine.

| Parameter | Lists |
| --- | --- |
| `mine=true` | Sessions that the caller owns. |
| `ended` | `true`: ended sessions. `false`: open sessions. |
| `status` | Open sessions with this [status](#status). Repeat it for several. |
| `needs_response=true` | The caller's own sessions that are `waiting`. |
| `called` | `true`: sessions that [agents opened](#calls). `false`: sessions that clients opened. |
| `q` | Those with this text in the title, the agent's name or display name, the owner's name, or the end of the ID. Ignores case. |
| `agent` | Sessions of this agent. Repeat it for several. Only in the list of a space. |
| `id` | The session with this ID. Repeat it for up to 100, without other parameters. Only in the list of a space. |
| `order` | All of them, in another [order](#order). |

### Order

| `order` | First in the list | `before` takes |
| --- | --- | --- |
| `created` | The newest. This is the default. | `id` |
| `active` | The last active. | `active_at`, `id` |
| `inactive` | The longest inactive. | `active_at`, `id` |
| `waiting` | The longest waiting. Needs `needs_response=true`, or `status=waiting` as the only status. | `waiting_since`, `id` |
| `tokens` | The one with the most tokens, not counting those read from a cache. | `total_tokens` minus `cached_read_tokens` of the `usage`, `id` |

For the next page, join these values of the last session with a comma, such as
`before=<active_at>,<id>`.

### Recent sessions

`GET /v1/spaces/{space}/sessions/recent` returns one list, `{"sessions": […]}`, with the
last active sessions of each agent, one agent after the other. `limit` is the number
for each agent: 1 to 20, and 20 by default. `agent` and `mine` work like in the other
lists.

Each entry contains the `id`, `agent`, `title` and `active_at` of the session. Its
`status` is one of the [statuses](#status), `ended` or `unknown`. `needs_response` is
`true` if the session waits for the caller.

## Session fields

```json
{
  "id": "0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4",
  "space": "default",
  "agent": "helper",
  "title": "Review the release notes",
  "created_at": "2026-12-01T09:00:01Z",
  "active_at": "2026-12-01T09:05:40Z",
  "owner": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"},
  "sandbox": "awake",
  "turns": 2,
  "last_turn": {
    "id": "0193a8b5-91c4-7e0a-b6d8-4f2a7c9e1b35",
    "seq": 2,
    "state": "running",
    "waiting": true,
    "created_at": "2026-12-01T09:05:40Z",
    "started_at": "2026-12-01T09:05:42Z"
  },
  "waiting_turn_id": "0193a8b5-91c4-7e0a-b6d8-4f2a7c9e1b35",
  "waiting_since": "2026-12-01T09:06:03Z",
  "waiting_for": {
    "kind": "approval",
    "tool_kind": "execute",
    "title": "git push origin main",
    "description": "Publish the release notes"
  },
  "background": {"running": 1},
  "mcp_servers": ["search"],
  "usage": {"total_tokens": 18, "input_tokens": 11, "output_tokens": 7}
}
```

| Field | Meaning |
| --- | --- |
| `title` | The title that a client set. Until then, it comes from the first message. |
| `folder` | Where the session works, if that is a folder outside its sandbox. The folder stays when the session ends. Such a session cannot be forked. |
| `active_at` | When the last message arrived, or when the session was opened as a [fork](#forks). |
| `ended_at`, `end_reason` | When the session ended, and why: `agent_deleted`, `key_revoked`, or `expired` after [`sandbox.retentionSeconds`](../configuration.md#sandboxes) without a message. No reason if a client ended it. |
| `owner` | Who opened the session, as a [caller](./overview.md#identify-the-caller). |
| `parent_session`, `root_session` | If an agent opened the session: the session that [called](#calls), and the first session of the chain. Absent after their records are deleted. |
| `sandbox` | `awake`, `asleep`, or `lost`. After `lost`, the next turn gets a new sandbox. Absent while the session has none. |
| `turns` | The number of turns, without [replaced](../extensions/edit/v1.md#replaced-tasks) ones. |
| `last_turn` | The newest [turn](./turns.md#turn-fields), without its message, its items and some other fields. |
| `waiting_turn_id`, `waiting_since` | The turn that waits for an answer, which can be older than `last_turn`, and since when the session waits. |
| `waiting_for` | What the session asks first, in short. `kind` is `approval` for a tool call, or `surface`. Read the whole request before you answer it. |
| `background` | [Background work](./background-work.md): the commands and subagents `running`, the approval requests `waiting`, and `responding: true` while the agent writes a [follow-up](./background-work.md#follow-ups). |
| `mcp_servers` | The [MCP servers](#mcp-servers) that the next turn uses. |
| `usage` | The sum of the [usage](./turns.md#usage) of all ended turns and follow-ups, including replaced turns. |

## Status

An open session has the first status in this table that applies:

| Status | Means |
| --- | --- |
| `waiting` | A turn or background work waits for an answer. |
| `running` | The newest turn runs. |
| `queued` | The newest turn is in the queue. |
| `failed` | The newest turn failed. |
| `background` | Only background work runs. |
| `idle` | Nothing runs. |

## Statistics

`GET /v1/spaces/{space}/sessions/stats` counts the sessions that the caller can read.
Sessions of deleted agents do not count.

| Parameter | Meaning |
| --- | --- |
| `agent`, `mine` | The same as in the [lists](#list-sessions). |
| `since` | Adds a `period` that starts at this time. |
| `until` | The end of the period, exclusive. The default is now. |
| `bucket` | Divides the period into `buckets` of `1m`, `15m`, `1h`, `1d` or `1w`, at most 1,000. |
| `time_zone` | The time zone of the buckets, such as `Asia/Seoul`. The default is UTC. |

With `since=2026-11-30T15:00:00Z`, `bucket=1d` and `time_zone=Asia/Seoul`:

```json
{
  "observed_at": "2026-12-01T18:00:00Z",
  "since": "2026-11-30T15:00:00Z",
  "until": "2026-12-01T18:00:00Z",
  "total": {
    "open": 8, "waiting": 3, "needs_response": 2,
    "running": 1, "queued": 1, "failed": 1, "background": 1, "idle": 1,
    "last_active_at": "2026-12-01T17:58:00Z",
    "period": {
      "ended_sessions": 2, "requests": 12, "distinct_sessions": 5,
      "failed_requests": 1, "waiting_requests": 3, "reported_requests": 8,
      "usage": {"total_tokens": 184200, "input_tokens": 182900, "output_tokens": 1300, "cached_read_tokens": 171000}
    }
  },
  "buckets": [
    {
      "start": "2026-12-01T00:00:00+09:00",
      "requests": 12, "distinct_sessions": 5, "failed_requests": 1,
      "usage": {"total_tokens": 184200, "input_tokens": 182900, "output_tokens": 1300, "cached_read_tokens": 171000}
    },
    {"start": "2026-12-02T00:00:00+09:00", "requests": 0, "distinct_sessions": 0, "failed_requests": 0}
  ]
}
```

The response also contains `agents`: the same fields as in `total` for each agent, and
its name as `agent`. Each open session counts for one [status](#status), and
`needs_response` counts the `waiting` sessions that the caller owns.

| Field of `period` | Counts |
| --- | --- |
| `ended_sessions` | Sessions that ended in the period. |
| `requests` | Turns with a message that arrived in the period. Answers to an agent's questions are not turns. |
| `distinct_sessions` | Sessions of these turns. |
| `failed_requests`, `waiting_requests` | How many of these turns failed, or are waiting for an answer. |
| `reported_requests` | How many of these turns ended and reported their usage. |
| `usage` | Tokens of these turns, and of the [follow-ups](./background-work.md#follow-ups) that started in the period. |

The first bucket starts at `since`, the others at full minutes, hours or days, and
weeks on Monday. Turns that a fork copied do not count again, and turns of deleted
records do not count.

## MCP servers

A session uses the MCP servers of its agent. To turn one of them off for this
session only, or another one of the space on, send this body to
`PUT /v1/sessions/{session}/mcp-servers/{server}`:

```json
{"enabled": false}
```

`DELETE /v1/sessions/{session}/mcp-servers` undoes these changes. Both requests return
the session, or `409 session_ended` after its end.

The next turn uses the change, but first waits until the session's
[background work](./background-work.md) has ended. A running turn keeps its servers,
but a server that you turn off no longer gets its credentials. Servers that the
session did not change follow the agent.

## Forks

`POST /v1/sessions/{session}/fork` returns a new session of the caller, which
continues from a [copy](../../use/conversations.md#fork-a-session) of this one. It has
the same agent, size and MCP servers. The body is optional:

```json
{"title": "Try another approach", "turn": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70"}
```

| Field | Meaning |
| --- | --- |
| `title` | The title of the fork, not blank and at most 200 characters. Omit it to keep the title. |
| `turn` | The ID of the last turn to copy. The turn after it must be [`replaceable`](./turns.md#related-turns). Omit it to copy all turns. |

With `turn`, the agent forgets what came later, but the fork still gets all current
files in `/home`. Copied turns have new IDs, and the `usage` of the fork starts at zero.

A fork can take [minutes](../limits.md#timeouts), and new messages to the session wait
for it. Let proxies wait as long: if the request is cut off, there is no fork.

| Status | Code | Means |
| --- | --- | --- |
| 409 | `session_busy` | A turn, [background work](./background-work.md) or a [command](./sandbox.md#commands) still runs. |
| 409 | `session_ended` | The session has ended. |
| 409 | `no_sandbox` | The session has no sandbox to copy. |
| 409 | `not_forked` | The sandbox cannot be copied, or the agent cannot go back to `turn`. The message says why. |
| 429 | `storage_rate`, `storage_full` | The copy exceeds what the caller can [store](../limits.md#storage-per-sender). |
| 503 | `sandbox_busy` | The sandbox cannot be used now, for example because another operation uses it. Retry later. |

## Calls

`GET /v1/sessions/{session}/calls` lists the messages that the session's agent
[sent to other agents](../../operate/egress.md#agents-that-call-agents), newest
first, as `{"calls": [{"turn": {…}, "session": {…}}]}`. For the next page, pass the
ID of the last `turn` as `before`.

`turn` is the turn that the message started, with the same fields as a `last_turn`.
Its `parent_turn` is the turn that called. `session` is the [session](#session-fields)
of the new turn. Calls to deleted agents, and to sessions that the caller cannot
read, are left out.

## End a session

`DELETE /v1/sessions/{session}` stops the session's background work and deletes its
sandbox, with all files in it. You cannot undo it. The turns and their attachments
stay until you delete them with `DELETE /v1/sessions/{session}/record`.

| Status | Code | Means |
| --- | --- | --- |
| 409 | `session_busy` | A turn has not ended. [Cancel](./a2a.md#cancel-a-task) it first, unless it is [quarantined](../../operate/troubleshooting.md#a-session-is-quarantined). |
| 409 | `session_not_ended` | Only the record of an ended session can be deleted. |
