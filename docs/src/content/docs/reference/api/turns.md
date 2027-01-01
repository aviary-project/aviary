---
title: Turns
description: The requests that return what was said and done in a session.
---

A turn is one message and the agent's work on it. It has the same ID as its
[A2A task](./a2a.md#tasks). These requests return the saved record of a turn, also
while it runs. To follow its output live, [subscribe to the task](./a2a.md#streams).

| Request | Does |
| --- | --- |
| `GET /v1/sessions/{session}/turns` | [Lists](#list-turns) the turns of a session. |
| `GET /v1/sessions/{session}/turns/{turn}/items` | Returns [more items](#read-more-items) of a turn. |
| `GET /v1/sessions/{session}/turns/{turn}/bodies/{body}` | Returns a [long value](#long-values) of a turn. |
| `GET /v1/sessions/{session}/turns/{turn}/queue` | Returns what a [queued turn](#queued-turns) waits for. |

## List turns

`GET /v1/sessions/{session}/turns` returns `{"turns": […]}`, newest first.
[Replaced](../extensions/edit/v1.md#replaced-tasks) turns are left out.

| Parameter | Meaning |
| --- | --- |
| `limit` | The number of turns, 1 to 100. The default is 20. |
| `before` | Lists the turns before this `seq`. For the next page, pass the `seq` of the last turn. |
| `turn` | Returns only the turn with this ID, such as the `waiting_turn_id` of a session. Not together with `before`. |

## Turn fields

```json
{
  "id": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
  "seq": 1,
  "state": "completed",
  "created_at": "2026-12-01T09:00:01Z",
  "started_at": "2026-12-01T09:00:03Z",
  "ended_at": "2026-12-01T09:00:12Z",
  "stop_reason": "end_turn",
  "usage": {"total_tokens": 18, "input_tokens": 11, "output_tokens": 7},
  "sender": {"id": "0193a8a2-7c4e-7d05-b1f3-6a90c2e8d714", "kind": "person", "name": "Ada Kim"},
  "message": {
    "messageId": "0193a8b0-5c11-7a20-b4d3-6e2f8a9c0d15",
    "role": "ROLE_USER",
    "parts": [{"text": "Clean the build."}]
  },
  "items": [
    {"type": "thought", "text": "The build first."},
    {"type": "tool_call", "id": "t1", "title": "rm -r build", "kind": "execute", "status": "completed", "started_at": "2026-12-01T09:00:07.310Z", "ended_at": "2026-12-01T09:00:09.842Z"},
    {"type": "message", "text": "Done."}
  ],
  "revision": 6
}
```

### State

| Field | Meaning |
| --- | --- |
| `seq` | The turn's number in its session, from 1. Turns run in this order. Replaced turns, and those that a fork left out, leave gaps. |
| `state` | `queued`, `running`, or an [end state](#how-a-turn-ends). |
| `execution` | [How far the agent got](#execution). Only for a turn that is stopping or did not complete. |
| `waiting` | `true` while the turn waits for an answer. |
| `created_at`, `started_at`, `ended_at` | When the message arrived, when the harness was ready for it, and when the turn ended. |
| `stop_reason` | Why the harness ended a completed turn, such as `end_turn`. |
| `failure` | Why the turn failed or was stopped: a [`reason`](#failure-reasons), a `message`, and the `data` of the harness's error, if any. |
| `sender`, `cancelled_by` | Who sent the message, and who cancelled the turn, as [callers](./overview.md#identify-the-caller). |
| `forgotten_at`, `forgotten_after` | The agent [no longer remembers](#forgotten-turns) the turn. |

### Content

| Field | Meaning |
| --- | --- |
| `message` | The A2A message that started the turn. |
| `items` | What the agent said and did, in order. The activity extension lists the [types of items](../extensions/activity/v1.md#items). |
| `excerpts` | The [long values](#long-values) that are cut in this response. |
| `next_item` | The turn has [more items](#read-more-items) after this number. |
| `waiting_item` | The number of the first item that waits for an answer. |
| `last_message_item` | The number of the agent's last message, if an ended turn has more than one page of items. |
| `surface_requests` | The [surfaces](./surfaces.md#answer-a-surface) that wait for an answer: the `id` of each, and the `request` to answer. |
| `revision` | Increases each time the turn changes. |
| `incomplete` | `true` if a part of the record is missing. |

### Related turns

| Field | Meaning |
| --- | --- |
| `parent_turn`, `parent_session` | If an agent sent the message: the turn and the session that [called](./sessions.md#calls). |
| `follow_ups` | The last [follow-ups](./background-work.md#follow-ups) after the turn. `earlier_follow_ups` is `true` if there are more. |
| `replaceable` | `true` if an [edit](../extensions/edit/v1.md#what-can-be-edited) can replace this turn and all later ones. Wait until none of them runs. |
| `replaces` | This turn replaced all earlier turns from this `seq` on. In a fork, the first message names the turns that were not copied. |

### Usage

`usage` contains the tokens that the harness reported: `total_tokens`, `input_tokens`
and `output_tokens`, and from some harnesses `thought_tokens`, `cached_read_tokens` and
`cached_write_tokens`. `total_tokens` counts each token once. Some harnesses include
cached tokens in `input_tokens`, others do not.

## How a turn ends

| `state` | Why the turn ended |
| --- | --- |
| `completed` | The harness finished its work on the message. |
| `failed` | It could not finish. `failure` contains the [reason](#failure-reasons). |
| `cancelled` | Someone [cancelled](./a2a.md#cancel-a-task) it. Or its agent or space was deleted, its key was revoked, or its sender lost access. |
| `expired` | It was in the queue for longer than [`limits.maxQueueWaitSeconds`](../configuration.md#limits). |

To stop a running turn, Aviary asks the harness first. If the harness does not stop
[in time](../limits.md#timeouts), Aviary ends it, and with it the session's
[background work](./background-work.md). The sandbox keeps its files, and the next
message continues the conversation.

### Execution

| `execution` | Means |
| --- | --- |
| `not_granted` | The agent never started on the message. |
| `granted` | Aviary let the agent start, so its actions can have had effects outside the sandbox. |
| `unknown` | Aviary could not confirm how far the agent got. [Check its effects](../../operate/troubleshooting.md#turns-fail) before you send the message again. |
| `stopping` | The turn is being stopped. |
| `quarantined` | Aviary could not confirm that the harness stopped. The session is [blocked](../../operate/troubleshooting.md#a-session-is-quarantined). |

## Failure reasons

| `reason` | Means |
| --- | --- |
| `harness_error` | The harness did not start or returned an error, for example because the model provider refused a request. |
| `resume_failed` | The harness could not load the saved conversation, or another harness saved it. The next turn tries again. [Replacing](../extensions/edit/v1.md) the first message starts over. |
| `rewind_failed` | The harness could not go back, so the [replaced](../extensions/edit/v1.md) messages stay. If this is the first message of a [fork](./sessions.md#forks), fork at a later turn. |
| `startup_timed_out` | The harness was not ready within [`limits.maxStartupSeconds`](../configuration.md#limits). The message says why, such as no room on a worker, or background work that has not ended. |
| `timed_out` | The turn ran for longer than [`limits.maxTurnSeconds`](../configuration.md#limits). |
| `stalled` | The turn made [no progress](#turns-without-progress) for too long. |
| `out_of_memory` | The sandbox [ran out of memory](../../operate/troubleshooting.md#out_of_memory) and went back to its last snapshot. |
| `sandbox_lost` | The sandbox crashed and went back to its last snapshot, or was lost with all its files. The next turn gets a sandbox again. |
| `sandbox_failed` | The sandbox [did not start](../../operate/troubleshooting.md#sandbox_failed) in several attempts, or its image cannot run a harness. Its files are kept, and the next turn tries again. |
| `folder_unavailable` | The folder in which the session works, as in the desktop app, could not be opened. The message says why. The next turn tries again. |
| `session_expired` | The session received no message for `sandbox.retentionSeconds`, and its sandbox was deleted. The session has ended. |
| `message_lost` | The message or one of its files is no longer stored. Send it again. |
| `output_limit` | The harness sent [too much at once](../limits.md#turn-output). Check what the turn did before you ask for a smaller result. |
| `runner_error` | The sandbox could not be reached for [too long](../limits.md#timeouts), or failed in another way. |
| `host_not_allowed` | The agent's model provider is at a host that [sandboxes cannot reach](../../operate/egress.md#allowed-hosts). |
| `no_model_provider` | The space has no model provider with the name that the agent uses. |
| `sandbox_undefined` | The space has no sandbox definition with the name that the agent uses. |
| `image_not_allowed` | The image of the agent's sandbox is not from an [allowed registry](../configuration.md#sandboxes), and the session does not have this sandbox already. |

## Read more items

A list contains only the first items of a long turn. If `next_item` is present,
`GET /v1/sessions/{session}/turns/{turn}/items` returns more, with the same
[content fields](#content). Its `surface_requests` are all that wait in the turn.

| Parameter | Meaning |
| --- | --- |
| `after` | Returns the items after this number: `next_item`, or one less than `waiting_item` or `last_message_item`. Omit it instead of 0. |
| `since` | Returns only the items that changed after this revision, and their numbers as `positions`. |
| `revision` | Refuses with `412 changed` if the turn has another revision now. Use it to read all pages of one revision. |

## Long values

A response contains at most the start of a long value, such as the output of a tool
or the bytes of a picture. `excerpts` lists these values:

```json
{
  "turn_id": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
  "item": 2,
  "at": "/content/0/data",
  "body": "42",
  "end": 481516,
  "sha256": "95f2d0534170542be6b698607fb913e9d5287591f6919b2687ff32f128bb588b"
}
```

| Field | Meaning |
| --- | --- |
| `turn_id`, `item` | The turn and the number of the item, from 1. Item 0 is the turn itself, with its `message` and `failure`. |
| `at` | The place of the value in the item, as a [JSON Pointer](https://www.rfc-editor.org/rfc/rfc6901). |
| `body`, `end` | The value is the first `end` bytes of this body. |
| `sha256` | The checksum of these bytes, if known. |
| `appends` | `true` if the text continues the one in the item. Otherwise it replaces that one. |
| `json` | `true` if the text is JSON. Parse it to replace the `null` in the item. |
| `media` | `true` if a long `message` has files that its start does not show. |

Put the values in their places in the order of the list. A later one can be inside an
earlier one.

`GET /v1/sessions/{session}/turns/{turn}/bodies/{body}` returns the value as UTF-8
text:

| Parameter | Meaning |
| --- | --- |
| `end` | Required. The `end` from `excerpts`. |
| `decode` | `base64` returns the bytes of a picture, a sound or a file instead of their base64. |

To resume a download, send one range in the `Range` header. These bytes do not change
while the turn continues.

:::caution
Read all long values of a request before you show it to the person who approves it.
Otherwise they approve something that they have not seen.
:::

Read all of a long `message` before you send it again. If it has `referenceTaskIds`,
read it before you draw the [surfaces](./surfaces.md) of that task, too.

| Status | Code | Means |
| --- | --- | --- |
| 410 | `body_gone` | The item has another value now. Read the turn again. |
| 416 | `invalid_range` | The value has nothing in the range. |
| 422 | `not_base64` | The value is not base64. Read it without `decode`. |

## Queued turns

`GET /v1/sessions/{session}/turns/{turn}/queue` returns what a queued turn waits for.
No event reports a change of this, so ask again while you show it.

```json
{
  "waits_for": "sender",
  "limit": 10,
  "sessions": [
    {
      "id": "0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4",
      "space": "default",
      "agent": "helper",
      "title": "Clean the build.",
      "at": ["background", "workspace"]
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `waits_for` | `turn`: an earlier turn of the session. `sender`: an active session of the sender. `anyone`: an active session of any sender. `worker`: room on a worker. Absent outside the queue. |
| `limit` | How many sessions the sender, or all senders together, can have [active](../limits.md#senders) at once. Only with `sender` and `anyone`. |
| `sessions` | The sender's active sessions, only for the sender. Absent if the turn waits for a `turn`, or if neither limit applies to the sender. |
| `at` | Why the session is active: a `turn`, `background` work, or `workspace` for a terminal, a command or a file transfer. |

## Turns without progress

A turn fails with `stalled` if its harness reports nothing for
[`limits.maxStallSeconds`](../configuration.md#limits). Messages, thoughts, tool calls,
subagents, background work and the output of commands are progress. The time does not
count while:

- a person is asked, by the turn or by a subagent
- the sandbox sleeps
- an agent that the turn [called](./sessions.md#calls) is active, unless that agent
  waits for a person or for an earlier turn of its session

A command that prints nothing for that long is
[stopped too](../../operate/troubleshooting.md#stalled).

## Forgotten turns

An agent keeps its memory of the conversation in the sandbox. If the sandbox is lost,
or goes back to its last [snapshot](../../operate/storage.md#snapshots) after a crash,
the agent forgets the turns since then. These requests still return them, with
`forgotten_at` as soon as the next turn starts. If the agent remembers a part of such a
turn, `forgotten_after` is the `id` of the last approval request that it remembers.
