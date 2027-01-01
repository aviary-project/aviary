---
title: Session sandbox
description: The requests that resize and restart a session's sandbox, and use its files and commands.
---

A session has its own sandbox, which starts with the first message. Requests for
files and commands wake a sleeping sandbox, and keep it awake while they run.

## Size and restart

| Request | Does |
| --- | --- |
| `GET /v1/sessions/{session}/sandbox` | Returns the sandbox. |
| `PUT /v1/sessions/{session}/sandbox` | Gives the session its own size: the `resources` in the body. It applies when the sandbox restarts or next wakes. |
| `POST /v1/sessions/{session}/sandbox/restart` | Restarts the sandbox. |

All three return the sandbox:

```json
{
  "resources": {"limits": {"memory": "8Gi"}},
  "current": {"name": "codex", "resources": {"limits": {"cpu": "2", "memory": "4Gi"}}},
  "booted_at": "2026-12-01T09:00:02Z",
  "next": {"name": "codex", "resources": {"limits": {"cpu": "2", "memory": "8Gi"}}}
}
```

| Field | Meaning |
| --- | --- |
| `resources` | The session's own size. A missing limit comes from the agent's [sandbox definition](./registry.md#sandboxes). Send `{"resources": {}}` to return to that size. |
| `current` | The sandbox definition and the size that the sandbox has now. |
| `booted_at` | When the sandbox last started. Waking up does not change it. |
| `next` | What the sandbox gets when it restarts, or wakes without unfinished work. Absent if the agent's definition is missing or not allowed. |

The CPU has to be above zero and the memory at least `1Mi`, and both have to fit on a
worker.

A restart keeps the conversation and `/home`. It ends background work, shells and
commands. If no worker has room, the sandbox starts when it next wakes, and
`booted_at` is absent until then.

## Workspace files

The workspace is where the agent works in the sandbox: `/home/workspace`, or
`/mnt/workspace` if the session has a `folder`.

| Request | Does |
| --- | --- |
| `GET /v1/sessions/{session}/workspace` | Lists a directory as `{"entries": […]}`, subdirectories first. |
| `GET /v1/sessions/{session}/workspace/search` | Lists the files and directories with the text `query` in their names, in the same form. |
| `GET /v1/sessions/{session}/workspace/content` | Downloads a file, or the part that a `Range` header names. |
| `PUT /v1/sessions/{session}/workspace/content` | Writes the body to a file, and makes missing directories. `201 Created` for a new file. |
| `PUT /v1/sessions/{session}/workspace/directory` | Makes a directory, and those above it. `201 Created`, or `200 OK` if it exists. |
| `POST /v1/sessions/{session}/workspace/move` | Moves a file or a directory: `{"from": "notes.md", "to": "docs/notes.md"}`. |
| `DELETE /v1/sessions/{session}/workspace` | Deletes a file, or a directory with everything in it. `204 No Content`. |
| `GET /v1/sessions/{session}/workspace/archive` | Downloads a directory as a ZIP file. Its paths start with the name of the directory, or with `workspace`. |

| Parameter | For | Meaning |
| --- | --- | --- |
| `path` | All but search and move | The file or directory, relative to the workspace, such as `src/main.go`. To list or archive the whole workspace, omit it. |
| `query` | Search | The part of a name to find. Ignores case. |
| `limit` | List, search | The most entries to return, up to 1,000. The default is 200, or 100 for a search. |
| `after` | List | For the next page: the `next` of the page before. |

A list contains `next` if the directory has more entries. A search contains
`"truncated": true` if there can be more. Requests that write or move return the new
entry:

```json
{
  "name": "main.go",
  "type": "file",
  "size": 1482,
  "modified_at": "2026-12-01T09:00:01.25Z",
  "version": "1796115601250-1482"
}
```

| Field | Meaning |
| --- | --- |
| `type` | `file`, `directory` or `other`. A link has the type of its target, or `symlink` if the target is missing or outside the workspace. |
| `version` | Changes when the file changes. A download has it as `ETag`. |
| `target` | Where a link points. |
| `path` | The path in the workspace. Only in search results. |

To not overwrite what the agent wrote in the meantime, send the `version` that you read
in `If-Match`. With `If-None-Match: *`, only a new file is written.

Links are followed only inside the workspace. Deleting a link keeps its target.

A download can be cut off after [a few minutes](../limits.md#timeouts). Read large
files in ranges, and discard an archive that breaks off.

## Commands

`GET /v1/sessions/{session}/exec` opens a WebSocket that runs a command in the
workspace, as the agent's user. The command uses the agent's files, except in `/tmp`,
but does not see its processes, and cannot reach servers that run in the sandbox. It
reaches the same hosts as the agent, through the HTTP proxy that its environment names.
While the agent works, the command's requests can also use the keys of the model
provider and the MCP servers.

| Parameter | Meaning |
| --- | --- |
| `command` | The program. Repeat it for each argument. The default is a login shell. |
| `tty` | `true` runs the command in a terminal. |
| `stdin` | `true` lets you send input. A terminal always takes it. |

`Sec-WebSocket-Protocol` has to offer `v5.channel.k8s.io`, the exec protocol of
Kubernetes. A browser cannot send an `Authorization` header with a WebSocket. It
offers the token as a second protocol instead:
`base64url.bearer.authorization.k8s.io.`, followed by the token in base64url without
padding.

Messages are binary. The first byte is the channel:

| Channel | Content |
| --- | --- |
| 0 | Input for the command. |
| 1 | Output. In a terminal, also the error output. |
| 2 | Error output. |
| 3 | How the command ended, as a Kubernetes `Status`. The last message. |
| 4 | A new size of the terminal: `{"Width": 120, "Height": 40}`. |
| 255 | A channel to close. The bytes `255 0` end the input. |

The `Status` of a command that fails contains its exit code:

```json
{"metadata": {}, "status": "Failure", "reason": "NonZeroExitCode", "message": "command terminated with non-zero exit code: 2", "details": {"causes": [{"reason": "ExitCode", "message": "2"}]}}
```

| Close code | Means |
| --- | --- |
| 1000 | The command ended. Without a `Status` before it: nothing was sent or received for [`sandbox.idleSeconds`](../configuration.md#sandboxes). |
| 1001 | The connection to the sandbox was lost, or the Supervisor stopped. |
| 1008 | The caller can no longer run commands in the session. |
| 1009 | A message was larger than its [limit](../limits.md#api-requests). |

If you close the WebSocket, the command ends, with all processes that it started.

## Errors

| Status | Code | Means |
| --- | --- | --- |
| 400 | `is_a_directory` | The path is a directory, not a file. |
| 400 | `not_a_directory` | The path, or a part of it, is not a directory. |
| 403 | `not_permitted` | The sandbox cannot read or write the file. |
| 404 | `not_found` | Nothing is at the path. |
| 409 | `declared` | Only resources [change sandboxes](../../operate/gitops.md#restrict-changes-by-hand) in this space, so no session can be resized. |
| 409 | `exists` | Something is already at the path. |
| 409 | `no_sandbox` | The session has no sandbox. The next message starts one. |
| 409 | `not_restarted` | The sandbox continues unchanged. The message says why. |
| 409 | `session_busy` | For a restart, a turn has not ended. For files and commands, a turn is stopping or [quarantined](../../operate/troubleshooting.md#a-session-is-quarantined). |
| 409 | `session_ended` | The session has ended. |
| 411 | `length_required` | The upload has no `Content-Length`. |
| 412 | `file_changed` | The file has another version than `If-Match`. |
| 413 | `file_too_large` | The file is larger than [`limits.maxFileBytes`](../configuration.md#limits). |
| 416 | `invalid_range` | The file has nothing in the range. |
| 503 | `no_room` | No worker has room for the sandbox. Retry later. |
| 503 | `sender_sessions_full` | You have as many [active sessions](../limits.md#senders) as one sender can have. |
| 503 | `sessions_full` | As many sessions are active as the installation allows at once. Retry later. |
| 503 | `sandbox_busy` | The sandbox cannot be used now, for example because another operation uses it. Retry later. |
| 503 | `sandbox_failed` | The sandbox crashed or does not start. The message says why. |
| 503 | `folder_unavailable` | The folder in which the session works could not be opened. The message says why. |
| 507 | `storage_full` | The sandbox has no room for the file. |
