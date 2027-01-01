---
title: Limits
description: The fixed limits on requests, time, storage and output, and what happens beyond them.
---

These limits are fixed. Those that you can change are
[chart values](./configuration.md#limits). The limit of a single field or
parameter is in its row of the API reference.

## API requests

| Limit | Value | Beyond it |
| --- | --- | --- |
| Requests at once | 32 per [sender](#senders) | They wait up to 2 seconds, then fail with `429 request_busy`. |
| Open event streams, commands, file transfers and waiting calls | 512 per sender | They fail with `429 request_busy`. |
| Downloads at once | At least 2 per sender, more for small files | They fail with `429 request_busy`. |
| JSON body of a request under `/v1` | 1 MiB | It fails with `413 too_large`. |
| Message on the WebSocket of a [command](./api/sandbox.md#commands) | 1 MiB | The WebSocket closes. |
| Answer on a [surface](./api/surfaces.md#answer-a-surface) | 1 MiB | The task asks again. |

Each Supervisor has its own limits on requests, also for all senders together,
so another [Supervisor](../operate/capacity.md#supervisors) adds room.

## Timeouts

| Limit | Time | Beyond it |
| --- | --- | --- |
| [Event stream](./api/events.md) under `/v1` | About 5 minutes | It ends. |
| [Fork](./api/sessions.md#forks) of a session | 5 minutes | It fails with `409 not_forked`. |
| [Download](./api/sandbox.md#workspace-files) from a workspace | 5 minutes | It is cut off. |
| [Check](./api/registry.md#checks) of a provider, an MCP server or a secret store | 10 seconds | `reached` is `false`. |
| Harness that has to [stop a turn](./api/turns.md#how-a-turn-ends) | 15 seconds | Aviary ends the harness. |
| Stop that is not confirmed | 30 seconds | The session is [quarantined](../operate/troubleshooting.md#a-session-is-quarantined). |
| Sandbox that is out of reach | 30 minutes | The turn fails with [`runner_error`](./api/turns.md#failure-reasons), and [background work](./api/background-work.md) ends as `unknown`. |

## Senders

A sender is a person or a [key](../operate/spaces.md#keys). What agents do for
a sender counts for that sender. A
[master key](../operate/sign-in.md#master-key) has no limit per sender, except
for [storage](#storage-per-sender).

`limits.maxActiveSessionsPerSender` limits the active sessions of a sender, in
all spaces together. A key can have
[its own number](./api/keys.md#keys-of-a-space). Beyond it, turns wait in the
[queue](../operate/capacity.md#queue), and commands and workspace requests fail
with `503 sender_sessions_full`. A session is active while:

- a turn runs in it
- it has [background work](./api/background-work.md)
- the sender has a command or a file transfer open in its sandbox

Each session counts once. One that waits for a person does not count while its
sandbox sleeps.

`limits.maxActiveSessions` limits the active sessions of all senders together,
including those of a master key. Beyond it, turns wait too, and commands and
workspace requests fail with `503 sessions_full`.

## Storage per sender

These [chart values](./configuration.md#limits) limit what a sender stores. All
callers with a master key count as one sender here.

| Value | Counts |
| --- | --- |
| `limits.storageActionsPerMinute` | New turns, uploads and forks. |
| `limits.storageBytesPerMinute` | New messages and uploads, and the turns and files that a fork copies. What agents write does not count. |
| `limits.maxRecordBytesPerSender` | Stored messages, output, requests, failures and file metadata, plus 4 KiB per turn and 1 KiB per file. |
| `limits.maxFileBytesPerSender` | Stored files, including uploads that no message names. |

- The limits per minute refill continuously, and allow one minute's worth at
  once. Beyond them, requests fail with `storage_rate`. A single message or
  upload can be larger, but uses up the following minutes.
- Beyond the limits for stored data, new messages, uploads and forks fail with
  `storage_full`. Accepted turns can still finish.
- To free space, end sessions and then
  [delete their records](./api/sessions.md#end-a-session). Files count until
  the [cleanup](../operate/storage.md#retention) has removed them.

## Turn output

A turn can have any amount of output. If it sends more than 2 MiB a second,
after a burst of 32 MiB, Aviary slows its harness down. The background work of
a session has the same limit.

One message of the harness can have up to 64 MiB. If it is larger, Aviary ends
the harness: the turn fails with `output_limit`, and background work is lost.
Tell agents to write large results to files.

## Calls between agents

One message can lead to 64 unfinished tasks at a time, and to 64 tasks in a row
where each starts the next. Aviary refuses calls beyond that with
`delegation_limit`. `limits.maxAgentDepth` limits how many agents a chain of
sessions can have.
