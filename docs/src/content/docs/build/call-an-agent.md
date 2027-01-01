---
title: Call an agent
description: Send messages to an agent from your own software, and handle what comes back.
---

Every agent speaks the [Agent2Agent (A2A) protocol](https://a2a-protocol.org),
version 1.0. Any A2A client can call it, such as the official SDKs for
[Python](https://github.com/a2aproject/a2a-python) and
[JavaScript](https://github.com/a2aproject/a2a-js).

In Aviary, a conversation is a *session*, and a message with the agent's work
on it is a *turn*. A2A calls them *context* and *task*.

## Get the address and a key

The address of an agent ends in `/a2a/spaces/<space>/agents/<agent>`. After
the [quick start](../start/quick-start.md), it is
`http://localhost:8082/a2a/spaces/default/agents/helper`.

Create a [key](../operate/spaces.md#keys) for your program in Aviary's app,
under **Space settings**, or with the [CLI](../use/command-line.md#install):

```bash
export TOKEN=$(aviary keys create slack-bot --role user --agent helper)
```

This key can only talk to `helper`. It expires after 90 days, unless you set
`--expires`.

## Send a message

```bash
pip install a2a-sdk httpx
```

```python
import asyncio
import os

import httpx
from a2a.client import ClientConfig, create_client
from a2a.helpers import get_stream_response_text, new_text_message
from a2a.types import Role, SendMessageRequest

AGENT = "http://localhost:8082/a2a/spaces/default/agents/helper"
HEADERS = {"Authorization": f"Bearer {os.environ['TOKEN']}"}


async def main():
    config = ClientConfig(httpx_client=httpx.AsyncClient(headers=HEADERS, timeout=None))
    reply = ""
    async with await create_client(AGENT, config) as agent:
        message = new_text_message("What can you help me with?", role=Role.ROLE_USER)
        async for event in agent.send_message(SendMessageRequest(message=message)):
            text = get_stream_response_text(event)
            if event.HasField("artifact_update"):
                reply = reply + text if event.artifact_update.append else text
            elif text:
                print(text)
    print(reply)


asyncio.run(main())
```

The reply arrives in pieces while the agent writes it. A piece without
`append` replaces everything before it, and can come at any time. To show the
reply live, draw it again after each piece. Any other text comes with a status,
such as the reason why a turn failed.

Turns can run for minutes, so give the client no timeout.

### Read long texts

A longer turn ends with the whole reply in one piece, which has `last_chunk`.
In it, and in a task that you read later, a text over 4 KB is only a preview
with a [link to the whole text](../reference/api/a2a.md#long-replies). This
function puts the whole texts in their place:

```python
async def whole(http, parts):
    texts = []
    for part in parts:
        if part.url.startswith("http://localhost:8082/") and part.media_type == "text/plain":
            response = await http.get(part.url)
            response.raise_for_status()
            texts[-2:] = ["\n\n" + response.text]
        else:
            texts.append(part.text)
    return "".join(texts)
```

Call it in the program, right after the line that collects the reply:

```python
                if event.artifact_update.last_chunk:
                    reply = await whole(config.httpx_client, event.artifact_update.artifact.parts)
```

:::caution
The client in the program adds your key to every request. Use it only for the
address of the API, as the function does: other links come from the agent.
:::

### Without an SDK

```bash
MESSAGE_ID=$(python3 -c 'import uuid; print(uuid.uuid4())')
```

```bash
curl http://localhost:8082/a2a/spaces/default/agents/helper/message:send \
  --header "Authorization: Bearer $TOKEN" \
  --header 'Content-Type: application/json' \
  --header 'A2A-Version: 1.0' \
  --data '{"message": {"messageId": "'"$MESSAGE_ID"'", "role": "ROLE_USER", "parts": [{"text": "What can you help me with?"}]}}'
```

The response comes when the turn ends, with the reply in
[`task.artifacts`](../reference/api/a2a.md#tasks). Every request needs the
header `A2A-Version: 1.0`, which the SDKs send for you.

## Continue the conversation

The first event of a stream is the task. Its `context_id` is the ID of the
session. Send it with the next message:

```python
message = new_text_message("Tell me more.", context_id=context_id, role=Role.ROLE_USER)
```

Only the key that started a session can continue it. When a key expires or
leaks, [rotate](../operate/spaces.md#keys) it instead of creating another one.

## Follow long turns

A turn continues when your program disconnects. If the stream breaks, call
`get_task` with the ID of the task, and `subscribe` if the task has not ended.

A turn succeeded only if its task ends in the state `TASK_STATE_COMPLETED`.
Otherwise the status message says why.

## Answer requests

A harness can ask a person in some cases, for example before it carries out a
plan. The stream then ends in the state `TASK_STATE_INPUT_REQUIRED`, with the
options in the [status message](../reference/api/a2a.md#approvals). Send the
chosen one to the same task:

```python
message = new_text_message("Allow once", task_id=task_id, role=Role.ROLE_USER)
```

The response continues the stream. Until someone answers, the turn and all
later messages of the session wait. If nobody can answer, cancel the task.

Approvals are no [safeguard](../operate/security.md#sandbox). Agents run
commands and change files in their sandbox without asking.

## Retry safely

If you lose a response, send the same message again, with the same ID. Aviary
returns the task that it has already started. With a new ID, the agent does
the work twice. `new_text_message` creates a new ID each time, so keep the
message that you sent. Do not add a context that it did not have.

When Aviary is busy, it refuses the message, and no task starts. Wait, then
send the message again. Do not rely on the status `429`: a full queue is a
server error, with the status `500` or the JSON-RPC code `-32000`.
[Errors](../reference/api/a2a.md#errors) lists the codes.

To serve many users, continue with [Build an application](./applications.md).
