---
title: Harness contract
description: What a harness image has to provide, and what the harness gets in its sandbox.
---

A harness image contains one agent program that speaks the
[Agent Client Protocol](https://agentclientprotocol.com) (ACP). To build and test
such an image, see [Harness images](../operate/harness-images.md#build-an-image).

Each session runs the image in its own sandbox. Instead of the image's entrypoint,
Aviary starts its own program there, the runner. The runner starts the harness, and
talks to it over ACP on standard input and output.

## Requirements

Set these environment variables in the image. Aviary reserves all other names that
start with `AVIARY_`.

| Variable | Value | Without it |
| --- | --- | --- |
| `AVIARY_HARNESS_COMMAND` | The command that starts the harness. It does not run in a shell. | Turns fail with `sandbox_failed`. |
| `AVIARY_INSTRUCTIONS_FILE` | The file with instructions that the harness reads for every session, such as `/home/.codex/AGENTS.md`. Aviary writes the agent's instructions there before every turn. | Agents that have instructions fail with `runner_error`. |
| `AVIARY_MCP_TOOL_TITLE` | How the harness titles a call of an MCP tool, such as `{server}: {tool}`. | Tool calls do not show their MCP server and tool. |
| `AVIARY_SKILLS_DIR` | The directory with skills that the harness reads, such as `/home/.codex/skills`. Aviary adds its skill for drawing [surfaces](./api/surfaces.md). | The agent finds the skill only through the description of the tool `show`. |

The image and its harness also have to meet these requirements:

1. **User.** The image runs as a user that is not root, and that can write the
   instructions file. Later versions keep its UID, because the files of existing
   sessions belong to it.
2. **State.** The harness keeps the conversation below `/home`, including turns that
   failed or were cancelled. A later version of the image can resume it.
3. **Model.** The harness uses only the model in its [environment](#environment), also
   for side tasks such as a title for the session. Every request has the key as
   `Authorization: Bearer <key>`, and all headers of `AVIARY_LLM_HEADERS`.
4. **Sign-in.** The harness starts without a sign-in. Aviary does not use the
   authentication methods of ACP.
5. **Retries.** The harness repeats a model request that fails with `503`.
6. **No questions.** The harness changes files, runs commands and calls tools without
   asking. Each question would wait for a person.
7. **No inner sandbox.** If the harness has its own sandbox for commands, turn it off.
   The sandbox of the session already isolates them.
8. **Certificates.** The harness trusts the authorities in `/etc/aviary/trust/ca.pem`.
   If it has its own list and ignores the [variables](#environment), configure it.
9. **No downloads.** The harness fetches nothing by itself, such as updates or a list
   of models. The host can be blocked.
10. **Programs.** The image has bash or `sh`, `tar` and `/usr/bin/env`. `aviary shell`,
    `aviary cp` and MCP servers need them.

## Environment

The harness, its tools and its stdio MCP servers run as the image's user and cannot
become root. Install system packages in the image.

| Path | Content |
| --- | --- |
| `/home` | The home directory (`HOME`), which hides what the image has there. Only its files are sure to survive when the sandbox sleeps, restarts or gets a new image. |
| `/home/workspace` | The working directory. In the desktop app, a link to it. |
| `/home/.local` | Where npm and pip install packages. Its `bin` comes first on the `PATH`. |
| `/home/.attachments` | Files that people sent, read-only. |
| `/home/.aviary`, `/opt/aviary` | Files of the runner, read-only. |

| Variable | Value |
| --- | --- |
| `AVIARY_LLM_BASE_URL` | URL of the model provider, such as `https://api.openai.com/v1`. |
| `AVIARY_LLM_MODEL` | Name of the model. |
| `AVIARY_LLM_API_KEY` | Key of the provider, as a placeholder. |
| `AVIARY_LLM_HEADERS` | Headers of the provider, as a JSON object with placeholders. |
| `AVIARY_A2A_URL` | Where the harness can [call other agents](../operate/egress.md#agents-that-call-agents). Each is at `/spaces/<space>/agents/<name>` below this URL. |
| `AVIARY_A2A_TOKEN` | Bearer token for these calls, as a placeholder. |
| `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO`, `PIP_CERT` | `/etc/aviary/trust/ca.pem`, with the public authorities and the egress gateway's. |

The placeholder is `aviary`. Send it unchanged: the
[egress gateway](../operate/egress.md#keys-and-headers) replaces it. The harness
reaches the allowed hosts directly, without a proxy setting.

## ACP session

The harness can speak v1 or v2 of ACP. With v1, Aviary ignores what the harness reports
between turns, and people cannot edit or fork at earlier messages. These rules add to the
ACP specification.

### Start and resume

- Answer `initialize` with the version that the harness speaks. The runner asks for v2,
  and sends a second `initialize` if the answer is v1.
- Accept `session/resume` after a restart of the harness, with the ID from
  `session/new`. If it fails, the turn fails with `resume_failed`.
- Announce support for MCP servers over HTTP, and with v2 also over stdio. Aviary
  leaves out the servers of other transports, and every turn reports them.

### Turns

- Accept a `session/prompt` for each turn. It can contain `text`, `image`, `audio`,
  `resource` and `resource_link` blocks, whatever the harness announces. Uploaded files
  are links to `/home/.attachments`.
- Refuse a prompt that the harness cannot read with an error. The turn fails, and the
  session continues.
- End the turn with the response to the prompt in v1. In v2, send a `state_update` with
  `running` at its start, and with `idle` at its end.
- Keep the harness running between turns, and after a turn that failed. Aviary restarts
  it when its setup changes, such as the model or the MCP servers, and after a failed
  turn if no background work runs.
- End the turn soon after `session/cancel`. Otherwise Aviary
  [ends the harness](./api/turns.md#how-a-turn-ends), with its background work.

### Updates

Aviary shows messages, thoughts, tool calls, plans, titles and context usage.

- Report a tool call when it starts, and again as soon as it ends. Aviary takes its
  times from these updates.
- Report what a command prints while it runs: with tool call updates in v1, and with
  terminal updates in v2.
- Report the tokens of each model call with
  [`token_usage`](https://agentclientprotocol.com/rfds/token-usage) before the turn
  ends. With v1, the response to the prompt can have the usage of the turn instead.
- Report warnings of the harness as `notice` updates, not in the agent's messages. They
  go to the [log of the worker](../operate/troubleshooting.md#harness_error), like the
  harness's standard error.
- Do not stay silent while the agent works. Aviary stops a turn
  [without progress](./api/turns.md#turns-without-progress).
- Keep each ACP message below the [limit](./limits.md#turn-output).

### Edits and forks

People can always edit the first message of a session, and fork a session at its last
answer. For earlier messages and answers, the harness has to go back in the
conversation:

- After each `user_message`, send a
  [cursor](https://agentclientprotocol.com/rfds/session-cursors) with the `rewind`
  capability, anchored `before` that message.
- Accept [`session/rewind`](https://agentclientprotocol.com/rfds/session-rewind) to
  each cursor, also after `session/resume`. Aviary does not use cursors from before a
  completed `compaction_update`.

### Background work

With v2, commands and subagents can continue after their turn:

- List each command that continues in
  [`background`](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle#background-work),
  with every `state_update`. Aviary stops following the others when the turn ends.
- Send the `terminal_update` of a command, with the `command`, before a tool call refers
  to the terminal. Send all output before the `exitStatus`.
- Report the `exitStatus` even if the tool has returned or another turn has started.
  Without it, the sandbox stays awake.
- Announce a subagent, with a `title`, when the agent creates it. Report it as `running`
  each time it gets work, and as `idle` when it is done.
- Announce `capabilities.cancel` for each command and subagent that people can stop by
  itself. Aviary then sends `terminal/cancel` for the command, or `session/cancel` with
  the ID of the subagent.
- If the agent continues by itself after such work, report `running` before its first
  model request. The egress gateway refuses model requests while nothing is active.

### Waiting for a person

- Aviary passes `session/request_permission` to a person, with the harness's options.
  With v2, it cancels requests that are not about a tool call or a command.
- If the agent can draw surfaces, the harness gets the MCP server `aviary` with the tool
  `show`. A call can wait for a person's answer. While background work runs, `show`
  fails.
- Both can wait for days while the sandbox sleeps. Its monotonic clock stops then, so the
  harness's time limits count only the time awake.
