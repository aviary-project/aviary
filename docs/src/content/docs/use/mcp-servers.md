---
title: MCP servers
description: Give agents tools from MCP servers, at a URL or as a command in the sandbox.
---

[MCP servers](https://modelcontextprotocol.io) give agents tools, such as a search or
access to an issue tracker. A server runs at a URL, or as a command in the agent's
sandbox. Add servers in the app, under **Connections**, or with the
[`aviary` command](./command-line.md).

## Add a server at a URL

```bash
aviary mcp create search --url https://mcp.example.com/mcp --header-file authorization=./token
```

`--header-file` names a file with the whole value of a header. For `authorization`,
this is usually `Bearer` and the token. Sandboxes never hold it.

The server has to support Streamable HTTP, not only SSE. For a server on your own
computer, such as `http://localhost:8000/mcp`, first give Aviary
[the address of the computer](./model-providers.md#use-a-model-on-your-computer).

## Add a command

```bash
aviary mcp create time --command uvx --arg mcp-server-time --env TZ=Europe/Berlin
```

The command runs in the sandbox next to the agent. Sandboxes have `npx` and `uvx`,
which download the server's package. Set every variable that the server needs with
`--env`.

:::caution
The agent can read the arguments and variables of a command. Do not put secrets in
them.
:::

## Give an agent a server

In the app, edit the agent and select its servers. From a terminal:

```bash
aviary agents update helper --mcp search --mcp time
```

`--mcp` replaces all servers of the agent, so name each one that it should use.

In the app, you can also turn servers on or off for a single session, next to the
message field.

## Delete a server

```bash
aviary mcp delete search
```

Agents continue without the server.
