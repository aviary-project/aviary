---
title: Agents
description: Create an agent from a model, instructions and tools, and choose the sandbox that it runs in.
---

An agent is a model with instructions, tools and a sandbox to work in. Create and
change agents in the app, under **Agents**, or with the
[`aviary` command](./command-line.md).

## Create an agent

```bash
aviary agents create helper --sandbox codex --provider openai --model gpt-5.2 \
  --description "Answers questions about our code" --instructions-file ./helper.md
```

`helper.md` has the instructions that the agent gets before every turn. To give the
agent tools, add [MCP servers](./mcp-servers.md).

## Choose a sandbox

A sandbox definition sets the size of an agent's sandboxes, and the image with its
harness. Every space has the built-in ones, which `aviary sandboxes list` shows with
their images. For a larger sandbox, define one with the same image:

```bash
aviary sandboxes create codex-large --cpu 4 --memory 4Gi \
  --image ghcr.io/aviary-project/aviary-harness-codex@sha256:…
```

```bash
aviary agents update helper --sandbox codex-large
```

To run another harness, [build an image](../operate/harness-images.md) for it.

Sessions cannot move to another harness. If you change an agent's harness, turns in
its existing sessions fail with `resume_failed` until you change it back.

## Change an agent

```bash
aviary agents update helper --model gpt-5.2-mini
```

Sessions use the change from their next turn. A different sandbox takes effect the
next time a session's sandbox wakes.

## Delete an agent

```bash
aviary agents delete helper
```

:::caution
This stops the agent's turns, ends its sessions and deletes their sandboxes, with all
files in them. Afterwards, no list shows its conversations. You cannot undo it.
:::
