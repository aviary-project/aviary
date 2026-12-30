---
title: Agents
description: Describe an agent once, and call it over A2A.
---

An agent is a model with instructions and tools, and the sandbox that its
sessions run in. Registering one gives it an address, at which it speaks A2A,
and an Agent Card.

## Register an agent

```bash
aviary agents create reviewer --sandbox codex --provider models --model gpt-5.2 \
  --description "Reviews changes" --instructions-file ./reviewer.md --mcp search
```

- `--sandbox` names a [sandbox](#sandboxes), such as `opencode`, `codex` or
  `claude-code`.
- `--provider` and `--model` name a [model provider](./model-providers.md)
  and the provider's name for the model.
- `--instructions` or `--instructions-file` give the instructions that the
  agent gets before every turn.
- `--display-name` is what people read in place of the name, and
  `--description` says what the agent does. Both are on its Agent Card.
- `--example` gives a message with which a person may begin. Repeat it for
  each example.
- `--mcp` names an [MCP server](./mcp-servers.md) whose tools the agent
  uses. Repeat it for each server.
- `--a2ui` lets the agent draw
  [surfaces](../reference/api/a2a.md#surfaces), such as forms, tables and
  charts, for the clients that show them.

The same fields can come from a file:

```bash
aviary agents create reviewer -f reviewer.yaml
```

```yaml
sandbox: codex
provider: models
model: gpt-5.2
instructions: |
  Review the change that you are given, and say what you would change.
mcp_servers: [search]
examples:
  - Review the open pull request
```

Over the API, see [Agents](../reference/api/registry.md#agents) in the API
reference, which also lists every field. In a
[declared space](../operate/spaces.md#declaring-a-space), an
[`Agent`](../reference/resources.md#agent) resource declares one.

## Sandboxes

A sandbox is an image with the harness that runs the agent, and a size.
`aviary sandboxes list` shows the installation's built-in ones, which every
space has, and those that the space defines. For another size, define one with
the same image:

```bash
aviary sandboxes create codex-large --cpu 4 --memory 8Gi \
  --image registry.example.com/aviary-harness-codex@sha256:…
aviary agents update reviewer --sandbox codex-large
```

It keeps that version of the image when an upgrade gives the built-in one
another. For another harness, see [Harness images](../operate/harness-images.md).

A session goes on where it was in another sandbox, but not with another harness:
the turns of the agent's sessions then fail with `resume_failed` until the agent
has its former sandbox again.

## Call it

The agent's address is `/a2a/spaces/<space>/agents/<name>` on the API, and its
Agent Card is at `/.well-known/agent-card.json` below that. Any A2A client can
call it, such as the official SDKs for
[Python](https://github.com/a2aproject/a2a-python) and
[JavaScript](https://github.com/a2aproject/a2a-js). Its requests need a
[credential](../operate/sign-in.md), such as a key of the space, which the
examples have in `TOKEN`:

```bash
export TOKEN=$(aviary keys create my-app --role user --agent reviewer)
```

With the Python SDK:

```python
import asyncio
import os

import httpx
from a2a.client import ClientConfig, create_client
from a2a.helpers import get_stream_response_text, new_text_message
from a2a.types import Role, SendMessageRequest

AGENT = "http://localhost:8080/a2a/spaces/default/agents/reviewer"
HEADERS = {"Authorization": f"Bearer {os.environ['TOKEN']}"}


async def main():
    config = ClientConfig(httpx_client=httpx.AsyncClient(headers=HEADERS, timeout=None))
    async with await create_client(AGENT, config) as agent:
        message = new_text_message("Review the change in PR 42.", role=Role.ROLE_USER)
        async for event in agent.send_message(SendMessageRequest(message=message)):
            print(get_stream_response_text(event), end="", flush=True)


asyncio.run(main())
```

The first message begins a session: the task's `context_id` is its ID. Send
the next message with the same `context_id` to continue the session. Turns
can run for minutes, so give the client no timeout.

Without an SDK, generate a UUID once per new message.

```bash
MESSAGE_ID=$(python3 -c 'import uuid; print(uuid.uuid4())')
```

Send the message and read the answer in the task's artifacts. If you lose
the response, repeat only the curl command with the same identity, agent
and message ID. Keep the same `contextId` or leave it out again.

```bash
curl -X POST 'http://localhost:8080/a2a/spaces/default/agents/reviewer/message:send' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -H 'A2A-Version: 1.0' \
  -d '{"message": {"messageId": "'"${MESSAGE_ID:?Set MESSAGE_ID first}"'", "role": "ROLE_USER", "parts": [{"text": "Review the change in PR 42."}]}}'
```

[A2A](../reference/api/a2a.md) describes every operation, and
[Conversations](./conversations.md) how sessions work. The `aviary chat`
command talks to an agent from a terminal.

## Change it

```bash
aviary agents update reviewer --model gpt-5.2-mini
```

Flags change only what they name; `-f` replaces the whole agent. Sessions
use the change from their next turn, and another sandbox from the
[next time they wake](../operate/upgrades.md#sandboxes).

## Delete it

```bash
aviary agents delete reviewer
```

Deleting an agent stops its running turns, ends all its sessions and deletes
their sandboxes and files.
