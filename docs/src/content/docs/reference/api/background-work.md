---
title: Background work
description: The requests for commands and subagents that still run after their turn.
---

Background work is a command or a subagent that still runs after the turn that
started it. When it ends, the agent can react by itself, in a
[follow-up](#follow-ups). The sandbox stays awake until all of this is finished.

If the agent, its MCP servers or the client's support for
[surfaces](./surfaces.md#ask-for-surfaces) changed, the next turn waits until the
background work has ended, and can fail with `startup_timed_out`.

| Request | Does |
| --- | --- |
| `GET /v1/sessions/{session}/work` | [Lists](#list-background-work) the background work of a session and its open approval requests. |
| `GET /v1/sessions/{session}/work/{work}/events` | Returns the [events](#events) of one piece of work, such as the output of a command. |
| `GET /v1/sessions/{session}/work/{work}/bodies/{body}` | Returns a [long value](./turns.md#long-values) of an event. |
| `POST /v1/sessions/{session}/work/{work}/cancel` | [Stops](#stop) one piece of work and returns it. |
| `POST /v1/sessions/{session}/approvals/{approval}` | Answers an [approval request](#approvals) and returns it. |
| `GET /v1/sessions/{session}/approvals/{approval}/bodies/{body}` | Returns a [long value](./turns.md#long-values) of an approval request. |
| `GET /v1/sessions/{session}/turns/{turn}/follow-ups` | Lists earlier [follow-ups](#follow-ups) of a turn. |

The [event stream](./events.md#events-of-a-session) of the session reports changes.

## List background work

`GET /v1/sessions/{session}/work` lists the commands and subagents that have not
ended, oldest first:

```json
{
  "work": [
    {
      "id": "0193a8b0-6a10-7d3e-8b52-4c7f9e1a2d30",
      "kind": "terminal",
      "title": "npm run dev",
      "state": "running",
      "turn_id": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
      "turn_seq": 1,
      "terminal_id": "term-1",
      "started_at": "2026-12-01T09:00:05Z",
      "cancellable": true
    }
  ],
  "approvals": [],
  "tracked": true
}
```

With `ended=true`, `work` lists those that have ended instead, in
[pages](./overview.md#pagination) with the last one first, and `total` is their number.

`approvals` lists the open [approval requests](#approvals). `tracked` is `false` if the
harness does not report its background work, and absent before the first turn starts.

| Field of `work` | Meaning |
| --- | --- |
| `kind` | `terminal` for a command, `subagent`, or `response` for a [follow-up](#follow-ups), which this list does not contain. |
| `title`, `description` | The command, or how the harness describes the subagent. Long ones are cut. |
| `state` | `running`, `waiting` for an answer, `ended` or `unknown`. With `unknown` and an `ended_at`, the work was lost with its harness or sandbox. |
| `stop_reason` | Why a subagent or a follow-up ended, such as `end_turn` or `cancelled`. For lost work: `out_of_memory`, `restarted`, [`output_limit`](../limits.md#turn-output), or absent for other causes. |
| `turn_id`, `turn_seq` | The turn that started the work, if the harness reports it. For a follow-up, the turn before it. |
| `subagent_id`, `terminal_id` | The harness's ID of the subagent or the command. Events and tool calls refer to it. |
| `started_at`, `ended_at` | When the work started and ended. |
| `cancellable` | `true` if the work can be [stopped](#stop) alone. |
| `cancel` | The last request to [stop](#stop) the work. |
| `continues` | `true` if a follow-up reacts to work that its own turn started. Show it as part of the answer. |
| `usage` | The [usage](./turns.md#usage) of a follow-up that has ended, if the harness reported it. |

## Events

`GET /v1/sessions/{session}/work/{work}/events` returns the last events of the work,
in order.

| Parameter | Meaning |
| --- | --- |
| `limit` | The most events to return, 1 to 1,000. The default is 500. Long events can make a page shorter. |
| `after` | Returns the events after this `seq`. Pass `last` to read on. |
| `before` | Returns the events before this `seq`. Pass `first` to read back. Not together with `after`. |

```json
{
  "events": [
    {"seq": 41, "type": "terminal.update", "at": "2026-12-01T09:00:05Z", "data": {"terminalId": "term-1", "command": "npm run dev"}},
    {"seq": 44, "type": "terminal.output", "at": "2026-12-01T09:00:06Z", "data": {"terminalId": "term-1", "data": "VklURSByZWFkeQo="}}
  ],
  "first": 41,
  "last": 44,
  "more": true
}
```

`more` is `true` if there are more events in the direction that you read.

| Event | Data |
| --- | --- |
| `terminal.update` | What changed, such as `command` or `cwd`. `output` replaces all earlier output with its `data`, in base64, or clears it if `null`. |
| `terminal.output` | `data`: the next output of the command, in base64. |
| `subagent.update` | What changed of a subagent, such as its `state`. |
| `session.message` | A message to or from a subagent: `messageId`, `senderSessionId`, `recipientSessionId` and `content`. A later event with the same `messageId` changes its fields. |
| `session.message_chunk` | `content`: the next piece of the message with this `messageId`. |

When a command ends, a `terminal.update` contains its `exitStatus`, with an `exitCode`
or a `signal`.

Subagents and follow-ups also have the
[events of a turn](../extensions/activity/v1.md#the-events-of-a-stream), such as
`message.delta` and `tool.call`, with these differences:

- A tool call starts with the first event that has its `id`, which can be a
  `tool.update`. The `at` of its events replaces `started_at` and `ended_at`.
- Pieces of text with the same `message_id` belong to one message.

`bodies` of an event lists the [long values](./turns.md#long-values) that are cut in
its `data`, where `at` is the place in `data`. Read them like the long values of a turn,
at `GET /v1/sessions/{session}/work/{work}/bodies/{body}`.

## Stop

`POST /v1/sessions/{session}/work/{work}/cancel` asks the harness to stop the work.
Turns and other work continue. `cancel` in the response contains the request: when it
came (`at`), from whom (`by`), and until when the harness has to end the work
(`confirm_by`).

The work has stopped when it has an `ended_at`. If it still runs after `confirm_by`,
send the request again. While a turn runs, you can stop a follow-up only together with
the turn.

`409 cancel_unsupported` means that the harness cannot stop this work alone.

## Approvals

A subagent can ask for permission outside of a turn:

```json
{
  "id": "0193a8b0-7b21-7c4f-9a63-5d8e0f2b3c41",
  "work_id": "0193a8b0-6c32-7e5a-8d74-6e9f1a3c4d52",
  "asked_at": "2026-12-01T09:03:10Z",
  "tool_call": {"id": "t1", "title": "rm -r build", "kind": "execute"},
  "options": [
    {"id": "once", "name": "Allow once", "kind": "allow_once"},
    {"id": "no", "name": "Reject", "kind": "reject_once"}
  ]
}
```

To answer, send the `id` of an option, such as `{"option_id": "once"}`, to
`POST /v1/sessions/{session}/approvals/{approval}`.

| Field | Meaning |
| --- | --- |
| `work_id` | The work that asks, if the harness reports it. |
| `tool_call`, `options` | The [tool call](../extensions/activity/v1.md#tool-calls) that the subagent wants to make, and the possible answers. |
| `bodies` | The [long values](./turns.md#long-values) that are cut in the request, where `at` is the place in it. Read them before a person answers. |
| `option_id`, `answered_at`, `answered_by` | The answer, when it came, and from whom. |
| `confirm_by` | Until when the harness has to take the answer. After that, you can send the same answer again. |
| `outcome` | `selected`: the harness took the answer. `cancelled`: it withdrew the request, or the work was stopped. `unknown`: the work was lost. Absent while open. |

`412 changed` means that the request is closed or has another answer, or that its
work is being stopped. `409 session_ended` means that the session has ended.

## Follow-ups

What the agent says and does by itself after a turn belongs to no turn and no A2A
task. The [turn](./turns.md#related-turns) before it lists it in `follow_ups`, as work of
the kind `response`. Its `events` is a page of its last events. If that is missing,
[request the events](#events).

A turn lists only its last follow-ups. If `earlier_follow_ups` is `true`, pass the ID of
the first one as `before` to `GET /v1/sessions/{session}/turns/{turn}/follow-ups`. The
response contains the `follow_ups` before it, and `"earlier": true` if there are more.
`limit` is 1 to 100, and 10 by default.
