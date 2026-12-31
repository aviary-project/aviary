---
title: Harness images
description: How Aviary uses a harness image, what the image must provide, and how to add a harness.
---

A harness is the agent program, such as Codex or OpenCode, that runs a
session's turns. A harness image packages one harness, and
[sandboxes](../use/agents.md#sandboxes) name the images that agents can use.
This page is for building an image for a harness that Aviary has no image of,
such as [OpenCode](#opencode) or [Claude Code](#claude-code).

## How a session runs the image

Each session runs the image that its agent's sandbox names, in a sandbox of
its own. That runs the runner, `aviary-runner`, which Substrate mounts at
`/opt/aviary` from `runner.image`; the image's own entrypoint is not used.
The runner starts the harness with the image's `AVIARY_HARNESS_COMMAND`,
drives it over the [Agent Client Protocol](https://agentclientprotocol.com)
(ACP) on its standard input and output, and reports what it does.

### The environment

| | |
| --- | --- |
| User | The image's user, which cannot become root: the sandbox runs in gVisor, without capabilities. |
| Home | `/home`, also in `HOME`, which the snapshot keeps while the session sleeps. npm and pip install under `/home/.local`, whose `bin` comes first on the `PATH`. |
| Working directory | `/home/workspace`, the directory of the ACP session. |
| Files | The harness runs under bubblewrap, in user, PID, IPC and UTS namespaces of its own, with the stdio MCP servers and the tools that it starts. It changes what the image's user may, but not `/home/.aviary`, `/home/.attachments` or `/opt/aviary`, and it does not see the runner or people's commands. |
| Model | `AVIARY_LLM_BASE_URL`, `AVIARY_LLM_MODEL`, `AVIARY_LLM_API_KEY`, and `AVIARY_LLM_HEADERS`, the provider's headers as a JSON object. The key and header values are the placeholder `aviary`, which the egress gateway replaces. |
| Agents | `AVIARY_A2A_URL`, the address of the agents over A2A, each at `/spaces/<space>/agents/<name>` below it, and `AVIARY_A2A_TOKEN`, the bearer token to send there: see [Agents that call agents](./egress.md#agents-that-call-agents). |
| Network | The allowed hosts, through the egress gateway, without a proxy setting. The gateway's authority is in `/etc/aviary/trust/ca.pem` with the public ones, and `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO` and `PIP_CERT` name that file. A harness with a list of authorities of its own must be told to trust it. |

### The ACP session

- **Start.** The runner sends `initialize` for ACP v2 and goes on in the
  version that the harness chooses, v1 or v2. A harness that chooses v1 gets
  `initialize` again, for v1. Then the runner sends `session/new` in
  `/home/workspace`. When it restarts the harness, it sends `session/resume`
  with the ID kept in `/home/.aviary/conversation`. If the harness
  cannot resume, the turn fails with `resume_failed`. Give the harness's
  name and version in `agentInfo`: where another harness held the
  conversation before, the failure names both.
- **MCP servers.** The runner passes the agent's servers at session
  creation and resume. It omits unsupported transports and reports them
  on each turn. With ACP v2, the image needs `/usr/bin/env` to run stdio
  servers by name. A harness that draws surfaces also gets the runner's
  `aviary` server and its `show` tool over stdio.
- **Turns.** Each turn sends the [message](../reference/api/a2a.md#send-a-message)
  in `session/prompt` with links to its files in `/home/.attachments`.
  In ACP v1 the response ends the turn. In ACP v2 the response confirms
  insertion. Report foreground work as `running` or `requires_action`,
  then `idle` when it finishes. The runner reuses the harness across
  turns. A change to the model, instructions, MCP servers or surface
  support waits for active work to finish before restarting the harness.
  After a failed turn the runner restarts the harness and resumes the
  session, unless background work is active and the harness still runs.
- **Going back.** To let people
  [edit](../reference/extensions/edit/v1.md) more than the first message, and
  [fork](../reference/api/sessions.md#forks) a session at more than its last
  answer, a v2 harness announces a
  [cursor](https://agentclientprotocol.com/rfds/session-cursors)
  with the `rewind` capability `before` each `user_message` that it echoes, and
  takes [`session/rewind`](https://agentclientprotocol.com/rfds/session-rewind)
  at it, also after a restart. After a completed `compaction_update`, Aviary
  uses no cursor from before that.
- **Events.** Send messages and thoughts as chunks, tool calls and their
  updates, plans, titles and context usage through `session/update`. Clients
  are [told of a title](../reference/api/sessions.md#events) in a turn or
  after it, and may give it to the session. Tell of a tool call as it begins
  and as soon as it ends, by which the turn has its times.
  Tell the token usage of each model call with
  [`token_usage`](https://agentclientprotocol.com/rfds/token-usage) before
  the turn ends. A v1 harness can give that of the turn in the prompt
  response instead.
  Send what a command prints while it runs, with tool call updates in v1 and
  terminal updates in v2. Aviary stops a turn whose harness reports
  [nothing for too long](../reference/api/sessions.md#turns-without-progress).
- **Background work.** With ACP v2 the runner follows child sessions, and the
  terminals that the harness lists in
  [`background`](https://agentclientprotocol.com/protocol/v2/prompt-lifecycle#background-work)
  with every `state_update`. With v1 it follows nothing beyond the turn.
  Send a subagent's `title` and a terminal's `command`, by which people
  tell them apart. Announce a subagent as the agent makes it, and report it as
  `running` each time that the agent gives it work. The turn shows it there.
  Report a terminal with `terminal_update` before a tool
  call refers to it, and keep reporting it until its
  `terminal_update` includes `exitStatus`, even after the tool returns or
  another turn starts. Send the last output before reporting the exit.
  Missing exits can keep the sandbox awake. While background work is
  active, `show` cannot identify its caller and refuses new calls.
- **Parent replies.** With v1, what the parent says between turns is not
  shown. In v2, echo each accepted prompt as a `user_message`
  with the same `messageId` as the insertion response. Report `running` when
  the parent starts a follow-up on its own and `idle` when it finishes.
  Send `running` before waiting for the model. If the gateway looks up a
  provider credential during the two seconds after a terminal exits,
  Aviary keeps listening for up to one minute for the parent to start.
  Until then the harness can send a failed model request again.
  Report each child's output under its own `sessionId`.
  Keep the same `messageId` across chunks so a parent message that starts
  between prompts stays in the session even if a new prompt arrives.
  A parent message need not identify the prompt that triggered it.
  If the parent starts reporting a child's result during a later prompt,
  the message appears in that turn's stream, history and A2A `response` artifact.
- **Cancellation.** The runner sends `session/cancel` to the selected
  session and cancels its open permission requests. A child must advertise
  `capabilities.cancel` to accept a separate cancellation. A v2 terminal
  with that capability receives `terminal/cancel` for its own ID.
- **Approval.** The runner passes a prompt's `session/request_permission`
  on to a person with the harness's options and answers with the option
  that the person picks. Use subagents only for work that can run without
  interactive approval. Child requests stay separate from the prompt.
- **Waiting.** A call of `show` may wait for a person's answer on a
  surface. The sandbox can sleep while the call or a permission request
  waits if no background work needs it. Its clocks stop while it sleeps.

## What the image must provide

1. **`AVIARY_HARNESS_COMMAND`**: the command that starts the harness as an
   agent of ACP v1 or v2 on its standard input and output.
2. **A user that is not root**, for whom the harness needs to write nowhere
   but the home and the instructions file. `images/harness-base` has the
   user `agent`, with UID 10000. Keep the UID in later versions of the image,
   since the homes of sessions belong to it.
3. **The conversation in the home.** The harness keeps its record of the
   session under `/home`, including what it reported in turns that were
   cancelled or failed, so that `session/resume` continues it, also with a
   later version of the image.
4. **The model from the environment, and no other.** The harness reads
   `AVIARY_LLM_BASE_URL`, `AVIARY_LLM_MODEL` and `AVIARY_LLM_API_KEY`, sends
   the key as `Authorization: Bearer …`, and sends the headers of
   `AVIARY_LLM_HEADERS` with every model request. Work of its own, such as
   titling a session, uses the same model or is not done.
5. **`AVIARY_INSTRUCTIONS_FILE`**: the file from which the harness reads
   instructions for every session, such as `AGENTS.md`. The runner writes
   the agent's instructions there before it starts the harness and before
   every turn. Without it, the image runs only agents without instructions.
6. **Acting without asking.** The harness does not ask before it reads or
   changes files, runs commands or calls tools, since each request waits for
   a person. Turn off the harness's own sandbox: the session's sandbox does
   not allow the namespaces that it would create.
7. **`AVIARY_MCP_TOOL_TITLE`**, optionally: how the harness titles a call of
   an MCP server's tool, with `{server}` and `{tool}`, such as
   `{server}: {tool}`. The runner then reports the server and tool of each
   such call.
8. **`AVIARY_SKILLS_DIR`**, optionally: the directory in which the harness
   reads skills, such as `/home/.claude/skills`. For a harness that draws
   surfaces, the runner writes the skill `aviary-a2ui` there, and removes it
   for one that does not. Without it, the harness learns of the skill from
   the description of `show`.
9. **A shell and `tar`**, for people's commands in the sandbox:
   `aviary shell` opens a login shell, bash if the image has it, and
   `aviary cp` runs `tar`.

Environment variables that start with `AVIARY_` are reserved for Aviary.

## Add a harness

1. **Build the image** from `aviary-harness-base`, which has Node.js,
   Python, Git, `npx`, `uvx`, `jq`, `rg` and the user `agent`. Install the
   harness and its ACP adapter, and a script that starts it with the model of
   the environment. `images/harness-codex`, `examples/opencode` and
   `examples/claude-code` are examples.

   ```dockerfile
   FROM ghcr.io/aviary-project/aviary-harness-base:v<version>
   USER root
   RUN npm install --global my-harness-acp
   COPY --chmod=755 my-harness-aviary /usr/local/bin/my-harness-aviary
   ENV AVIARY_HARNESS_COMMAND=my-harness-aviary \
       AVIARY_INSTRUCTIONS_FILE=/home/.my-harness/AGENTS.md
   USER 10000:10000
   ```

2. **Test it without a cluster.** In a checkout of Aviary,
   `make test-harness HARNESSES=<name>` builds `examples/<name>` and runs the
   harness tests on it against the mock model server.
3. **Use it.** Push the image, and define a
   [sandbox](../use/agents.md#sandboxes) with its address, or add it to
   `sandbox.builtins` in the chart's values for every space, by digest.

## OpenCode

OpenCode works with a model provider that serves Chat Completions. Build its
image from `examples/opencode` on the base image of your version of Aviary, and
push it to a registry of yours:

```bash
docker buildx build --push --tag registry.example.com/opencode:1 \
  --build-context aviary-harness-base:dev=docker-image://ghcr.io/aviary-project/aviary-harness-base:v<version> \
  https://github.com/aviary-project/aviary.git#v<version>:examples/opencode
```

Then define its sandbox by the digest that this prints:

```bash
aviary sandboxes create opencode --cpu 2 --memory 2Gi \
  --image registry.example.com/opencode@sha256:…
```

In a checkout, this builds it and installs it beside Codex in the
[local cluster](../contribute/development.md#the-local-cluster):

```bash
make images deploy HARNESSES="codex opencode"
```

## Claude Code

Claude Code is not open source, so Aviary publishes no image with it. Build
one for your organization from `examples/claude-code`, as you would
[OpenCode's](#opencode).

[Anthropic's terms](https://code.claude.com/docs/en/legal-and-compliance)
apply to the image and its use. Keep it in a registry of your organization,
and read their conditions before you offer Claude Code to anyone outside it.
Its agents need a model provider that serves Anthropic's Messages API.
