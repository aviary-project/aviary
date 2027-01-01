---
title: A2A
description: What clients can send to agents over the A2A protocol, and what they get back.
---

Every agent is served over the
[Agent2Agent (A2A) protocol](https://a2a-protocol.org), version 1.0. A session
is a context of the protocol, and a turn is a task. This page covers only what
is specific to Aviary. For a first program, see
[Call an agent](../../build/call-an-agent.md).

## Address

An agent is at `/a2a/spaces/{space}/agents/{agent}` on the API. It serves
JSON-RPC at that address, and HTTP+JSON below it.

| Header | Value |
| --- | --- |
| `Authorization` | `Bearer` and a [credential](./overview.md#conventions). |
| `A2A-Version` | `1.0` |
| `Content-Type` | With a body: `application/json` or `application/a2a+json`. |
| `A2A-Extensions` | Optional. The URIs of the [extensions](#agent-card) to use in the response. |

A body has at most [`limits.maxMessageBytes`](../configuration.md#limits). A
larger one fails with `JSONParseError`: [upload a file](#files) instead.

## Agent card

```http
GET /a2a/spaces/{space}/agents/{agent}/.well-known/agent-card.json
```

Reading the card needs a credential too.

| Field | Value |
| --- | --- |
| `supportedInterfaces` | The agent's address at `supervisor.url`, or at the host of the request if that is not set. |
| `capabilities.extensions` | Structured Input for [approvals](#approvals), [activity](../extensions/activity/v1.md), [edit](../extensions/edit/v1.md), and A2UI if the agent draws [surfaces](./surfaces.md). |
| `securitySchemes` | `key` for bearer tokens that Aviary issues, and an OpenID Connect scheme for each identity provider. |

## Operations

| Operation | JSON-RPC method | HTTP+JSON, below the address |
| --- | --- | --- |
| [Send a message](#send-a-message) | `SendMessage` | `POST /message:send` |
| [Send a message and stream](#streams) | `SendStreamingMessage` | `POST /message:stream` |
| [Read a task](#tasks) | `GetTask` | `GET /tasks/{task}` |
| [Follow a task](#streams) | `SubscribeToTask` | `GET /tasks/{task}:subscribe` |
| [List tasks](#list-tasks) | `ListTasks` | `GET /tasks` |
| [Cancel a task](#cancel-a-task) | `CancelTask` | `POST /tasks/{task}:cancel` |

[Permissions](./overview.md#permissions) lists who can do what.

### Send a message

Queues the message as a turn and returns its [task](#tasks). An answer returns
the task that asked.

| Field | Meaning |
| --- | --- |
| `message.messageId` | Required. A new UUID for each new message, or another unique string of at most 256 bytes. |
| `message.contextId` | The ID of a session of this agent, to continue it. Any other ID fails with `InvalidParamsError`. Omit it to start a session. |
| `message.taskId` | Only for an answer: the task that [asks for approval](#approvals) or [waits on a surface](./surfaces.md#answer-a-surface). |
| `message.parts` | Required. The harness gets the parts in this order. |
| `configuration.returnImmediately` | `true` to get the task at once. Otherwise the call waits until the turn ends or asks for input. |
| `configuration.historyLength` | The number of entries in `history`, from the last. By default all, and `0` for none. |

| Part | What the harness gets |
| --- | --- |
| `text` | The text. |
| `raw` | An image or audio, by its `mediaType`, or else an embedded file. |
| `url` | The link. For an [uploaded file](#files), a link to the file in the sandbox. |
| `data` | The JSON as text. |

If the harness or its model does not accept a part, the turn can fail. If a
turn of the session has not ended, the new one waits in the state
`TASK_STATE_SUBMITTED`.

While the call waits, Aviary sends the status `200` and blank lines, which
JSON parsers skip. If the connection closes without a task, the turn
continues: [repeat the message](#repeat-a-message).

The returned task can still be active, if the turn is
[quarantined](../../operate/troubleshooting.md#a-session-is-quarantined) or a
Supervisor shuts down.

### Repeat a message

The same message with the same `messageId` returns the task that it started,
as long as the task exists. Repeat the `contextId` too: leave it out again if
the first attempt had none. Clients with the same key must not use an ID
twice. All master keys count as one.

### List tasks

Returns the agent's tasks that the caller can read, across sessions. The
latest status change comes first. `contextId`, `status`, `includeArtifacts`
and `pageToken` work as in the protocol.

| Parameter | Meaning |
| --- | --- |
| `statusTimestampAfter` | Includes tasks with exactly this timestamp. |
| `historyLength` | The same as for [a message](#send-a-message). |
| `pageSize` | From 1 to 100, by default 50. A page can have fewer tasks. |

A status change moves a task to an earlier page, so start again from the first
page to see updates.

### Cancel a task

A queued turn ends at once. For a running turn, the call returns when the
harness has stopped. If Aviary cannot confirm the stop, the task stays in the
state `TASK_STATE_WORKING`, in quarantine.

[Background work](./background-work.md) of the turn continues. It ends only if
the harness does not [stop in time](./turns.md#how-a-turn-ends).

## Tasks

`GetTask` returns a task. `SendMessage` returns it in a field `task`, here
shortened:

```json
{
  "task": {
    "id": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
    "contextId": "0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4",
    "status": {"state": "TASK_STATE_COMPLETED", "timestamp": "2026-12-01T09:00:12.480Z"},
    "artifacts": [{"artifactId": "response", "parts": [{"text": "Done."}]}],
    "history": [{"messageId": "0193a8b0-5c11-7a20-b4d3-6e2f8a9c0d15", "role": "ROLE_USER", "parts": [{"text": "Clean the build."}]}]
  }
}
```

| Field | Content |
| --- | --- |
| `status` | The state. Its `message` says why a task failed or expired, or that the turn is stopping or quarantined. |
| `artifacts` | `response`: the agent's reply, with a blank line between its messages. `surfaces`: what it [drew](./surfaces.md#read-surfaces). |
| `history` | The messages of the turn in order, with questions and answers. A long turn can leave some out. |

| Turn | Task |
| --- | --- |
| `queued` | `TASK_STATE_SUBMITTED` |
| `running` | `TASK_STATE_WORKING`, or `TASK_STATE_INPUT_REQUIRED` while it waits for a person |
| `completed` | `TASK_STATE_COMPLETED` |
| `failed` | `TASK_STATE_FAILED` |
| `cancelled` | `TASK_STATE_CANCELED` |
| `expired` | `TASK_STATE_REJECTED` |

What an agent says [by itself after a turn](./background-work.md#follow-ups)
is in no task.

### Long replies

A text over 4 KB is only a preview. A notice and a part with a `url` to the
whole text follow it:

```json
[
  {"text": "The build fails because"},
  {"text": "\nPreview only. Read the linked files for the complete content."},
  {
    "url": "https://aviary.example.com/a2a/spaces/default/agents/helper/sessions/0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4/turns/0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70/bodies/2.said?end=18230",
    "mediaType": "text/plain",
    "filename": "1-text"
  }
]
```

- Large pictures and files, and the JSON of a user's long message, are `url`
  parts too.
- A part with the `filename` `messages.json` links to the messages that a long
  turn leaves out. The file lists the parts of each:
  `[[{"text": "…"}], [{"text": "…"}]]`.

Read these files with the credential that you use for the task. Never send it
to other origins: a `url` can also be a link from the agent. On
`410 body_gone`, read the task again.

## Streams

`SendStreamingMessage` and `SubscribeToTask` return server-sent events, here
without the IDs in the updates. Over JSON-RPC, each event is the `result` of a
response.

```http
data: {"task": {"id": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70", "contextId": "0193a8b0-4f1c-7b22-8e6d-91a3c5f7e2b4", "status": {"state": "TASK_STATE_SUBMITTED"}}}

data: {"statusUpdate": {"status": {"state": "TASK_STATE_WORKING"}}}

data: {"artifactUpdate": {"artifact": {"artifactId": "response", "parts": [{"text": "I can"}]}}}

data: {"artifactUpdate": {"artifact": {"artifactId": "response", "parts": [{"text": " help."}]}, "append": true}}

data: {"statusUpdate": {"status": {"state": "TASK_STATE_COMPLETED"}}}
```

- The stream ends when the turn ends or asks for input.
- An update with `append` continues the artifact. One without it replaces the
  whole artifact, which can happen at any time.
- Only updates at the end of a longer turn have `lastChunk`. Do not wait for
  it.
- An error comes as an event with an `error`. If the `Accept` header of the
  request names `application/json`, an error before the first event is an
  ordinary response instead.

If a stream breaks, read the task with `GetTask`, replace what you received,
and subscribe again if the task has not ended. If you have no task yet,
[repeat the message](#repeat-a-message).

## Approvals

While a turn waits for approval, the message of the task's status contains a
text, the tool call, and a request of the
[Structured Input extension](https://github.com/a2aproject/experimental-ext-structured-input).
Shortened:

```json
{
  "role": "ROLE_AGENT",
  "parts": [
    {"text": "Permission required: rm -r build.\nReply with one of: Allow once, Reject."},
    {"data": {"toolCall": {"id": "t1", "title": "rm -r build", "kind": "execute"}}},
    {
      "data": {
        "properties": {
          "option": {"oneOf": [{"const": "once", "title": "Allow once"}, {"const": "no", "title": "Reject"}]}
        }
      },
      "mediaType": "application/schema+json",
      "metadata": {
        "https://github.com/a2aproject/experimental-ext-structured-input/tree/main/v1": {"type": "input_schema", "id": "1"}
      }
    }
  ]
}
```

Answer with a message to the task. It names the `id` of the request and the
`const` of an option:

```json
{
  "message": {
    "messageId": "0193a8b1-2c4d-7e91-b6a3-8f5d1c7e9a02",
    "taskId": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
    "role": "ROLE_USER",
    "parts": [
      {
        "data": {"option": "once"},
        "metadata": {
          "https://github.com/a2aproject/experimental-ext-structured-input/tree/main/v1": {"type": "structured_input", "id": "1"}
        }
      }
    ],
    "extensions": ["https://github.com/a2aproject/experimental-ext-structured-input/tree/main/v1"]
  }
}
```

Text with the ID or the name of an option also works, ignoring case. It
answers the request in the status, which is the oldest open one.

- A long tool call is only a preview, with a `url` part for the whole. Show
  all of it before a person approves it.
- The first valid answer counts. An answer to a closed request fails with
  `UnsupportedOperationError`.
- After an invalid answer, the task asks again. Repeat a lost one with the
  same `messageId`.
- If a message has
  [`a2uiRendererCapabilities`](./surfaces.md#ask-for-surfaces), text cannot
  approve a tool. Send the `data` part.

## Files

A message can carry a small file in a `raw` part. Upload a larger one first,
and name it in a `url` part.

| Request | Does |
| --- | --- |
| `POST /v1/spaces/{space}/agents/{agent}/files` | Uploads the body as a file for a message to the agent. `201 Created` with the file. |
| `GET /v1/files/{file}` | Returns the file, or the part that a `Range` header names. |

An upload needs the query parameter `name` and a `Content-Length`. Its
`Content-Type` is the media type of the file.

```json
{
  "id": "0193a8b0-6a7c-7d11-8e2f-3b4c5d6e7f80",
  "url": "https://aviary.example.com/v1/files/0193a8b0-6a7c-7d11-8e2f-3b4c5d6e7f80",
  "name": "sales.xlsx",
  "media_type": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "size": 182044,
  "created_at": "2026-12-01T09:00:01Z"
}
```

Name the `url` in a message. Only the uploader can, and only in one session.

A file that no message names is deleted after
[`limits.unnamedFileSeconds`](../configuration.md#limits). Others stay as long
as the [record of the session](./sessions.md#end-a-session).

| Status | Code | Means |
| --- | --- | --- |
| 400 | `invalid_request` | `name` is missing. |
| 411 | `length_required` | `Content-Length` is missing. |
| 413 | `file_too_large` | It is larger than `limits.maxFileBytes`. |
| 416 | `invalid_range` | Nothing is in the range. |
| 429 | `storage_rate`, `storage_full` | A [storage limit](../limits.md#storage-per-sender) is reached. |

## Errors

A request that Aviary refuses before it reaches the agent gets an
[error of the API](./overview.md#errors), such as `401 unauthenticated`,
`404 not_found` or `429 request_busy`. The protocol's errors are:

| Error | HTTP+JSON | JSON-RPC |
| --- | --- | --- |
| `JSONParseError` | 400 | -32700 |
| `InvalidRequestError` | 400 | -32600 |
| `MethodNotFoundError` | | -32601 |
| `InvalidParamsError` | 400 | -32602 |
| `InternalError` | 500 | -32603 |
| `TaskNotFoundError` | 404 | -32001 |
| `TaskNotCancelableError` | 400 | -32002 |
| `PushNotificationNotSupportedError` | 400 | -32003 |
| `UnsupportedOperationError` | 400 | -32004 |
| `VersionNotSupportedError` | 400 | -32009 |
| Unauthenticated | 401 | -31401 |
| Permission denied | 403 | -31403 |
| Server error | 500 | -32000 |

JSON-RPC errors have the HTTP status 200. The details of an error can name a
`code`, in `error.details` over HTTP+JSON and in `error.data` over JSON-RPC.
Shortened:

```json
{
  "error": {
    "code": 500,
    "message": "too many tasks are queued; retry later",
    "details": [
      {
        "@type": "type.googleapis.com/google.rpc.ErrorInfo",
        "reason": "SERVER_ERROR",
        "metadata": {"code": "queue_full"}
      }
    ]
  }
}
```

After a server error with one of these codes, Aviary has created no task:

| Code | Means |
| --- | --- |
| `request_busy` | Too many [requests](../limits.md#api-requests) are open. Retry later. |
| `queue_full` | The queue is full. Retry later. |
| `sender_queue_full` | The sender has too many [queued turns](../limits.md#senders). Retry later. |
| `storage_rate` | The sender stores [too much at once](../limits.md#storage-per-sender). Retry later. |
| `storage_full` | The sender's storage is full. [Delete records](./sessions.md#end-a-session) first. |
| `delegation_limit` | The calling agent reached a [limit](../limits.md#calls-between-agents), or its session has background work. |
| `delegation_deadlock` | The task might never start while the calling agent waits for it. |

With `task_response_busy`, the operation can have taken effect. Read the task
with the ID in `metadata.taskId`.

| Code | Error | Means |
| --- | --- | --- |
| `message_id_conflict` | `InvalidParamsError` | Another message already has this ID. |
| `file_not_found` | `InvalidParamsError` | The message cannot use a [file](#files) that it names. |
| `session_ended`, `agent_deleted` | `UnsupportedOperationError` | The session has ended, or the agent is deleted. |
| `chain_too_deep` | `UnsupportedOperationError` | The chain of calling agents is as long as `limits.maxAgentDepth` allows. |
| `turn_ended` | `UnsupportedOperationError`, `TaskNotCancelableError` | The task has ended. |
| `forbidden` | Permission denied | The caller can read the session, but not do this in it. |
| `unauthenticated` | Unauthenticated | The key was revoked. |

A message with the
[edit extension](../extensions/edit/v1.md#what-can-be-edited) has more codes.
