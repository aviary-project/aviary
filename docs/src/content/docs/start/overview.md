---
title: What is Aviary
description: Aviary runs AI agents in sandboxes, and lets you talk to them in a browser or from your own software.
---

Aviary runs AI agents in sandboxes on Kubernetes. You describe an agent once: its
model, instructions and tools, and the harness that runs it, such as Codex. Each
conversation with the agent then gets its own sandbox, which keeps its files and
sleeps while it is idle.

Talk to your agents in the app, a web UI, or from a terminal. Your own software can
call them over the [Agent2Agent (A2A) protocol](https://a2a-protocol.org).

To try it, follow the [quick start](./quick-start.md).

## Terms

| Term | Means |
| --- | --- |
| Space | Holds agents and what they use, with its own members. |
| Agent | A model with instructions, MCP servers and a sandbox definition. |
| Harness | The program that runs an agent in its sandbox, such as Codex. |
| Session | One conversation with an agent. |
| Turn | One message and the agent's work on it. |
| Background work | Commands and subagents that still run after their turn. |
| Sandbox | The isolated environment that one session runs in. |
| Sandbox definition | The image and the size of an agent's sandboxes. |
| Snapshot | A sandbox that was stored when its session went to sleep. |
| Model provider | An endpoint that serves models. |
| MCP server | A source of tools for agents, over the [Model Context Protocol](https://modelcontextprotocol.io). |
| Worker | A pod that runs sandboxes. |

## Limitations

- **One installation per cluster**, on a
  [recent version of Kubernetes](../operate/installation.md#requirements).
- **No failover for two parts.** Agents wait while the egress gateway or the router
  [restarts](../operate/architecture.md#availability).
- **One list of allowed hosts** for [all spaces](../operate/egress.md#allowed-hosts).
- **Public certificates only** for
  [model providers and MCP servers](../operate/installation.md#requirements).
- **Token usage is neither measured nor limited.** Aviary shows the numbers that the
  harness reports.
- **Conversations stay** until someone
  [deletes them](../operate/storage.md#retention).
