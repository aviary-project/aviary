---
title: Network and egress
description: Control which hosts sandboxes can connect to.
---

Connections leave a sandbox only through the egress gateway. By default, it allows
every host at ports 80 and 443. This includes your private network, the Services in
the cluster and the Kubernetes API. Pictures in replies and DNS lookups
[can carry data out](./security.md#egress) without passing the gateway.

![What the egress gateway does with each kind of traffic from a sandbox](../../../assets/diagrams/egress.svg)

## Allowed hosts

To restrict sandboxes, list the hosts that your agents need in the
[chart's values](../reference/configuration.md#change-a-value):

```yaml
egress:
  allowedHosts:
    - https://api.openai.com
    - https://mcp.example.com
    - https://registry.npmjs.org
    - https://pypi.org
    - https://files.pythonhosted.org
```

- Include your model providers and MCP servers. Aviary refuses to register one at
  another host, and agents can no longer use those that are already registered.
- Include the package registries that agents and MCP servers install from, such as
  npm for `npx` and PyPI for `uvx`.
- Name the port if it is not the default one, as in
  `https://models.example.com:8443`.
- Use names, not IP addresses. Give a Service in the cluster its full name, such
  as `http://models.llm.svc.cluster.local`.
- `https://*.example.com` allows `api.example.com`, but not `example.com` or
  `a.api.example.com`.

Loopback and link-local addresses are always blocked, including `169.254.169.254`,
where most clouds serve the credentials of the machine.

To let agents call services at any port, set `egress.allowAnyHttpPort` to `true`.
Sandboxes then reach every host over plain HTTP, whatever `allowedHosts` says. HTTPS
still needs an entry for each other port, such as `https://*:8443`.

The host in
[`egress.localhost`](../use/model-providers.md#use-a-model-on-your-computer) needs
no entry: agents can use models and MCP servers at any of its ports.

## Keys and headers

Sandboxes never hold the keys and headers of
[model providers and MCP servers](./secrets.md) at a URL. The gateway adds them to
requests on the way out:

- A value goes only to the host of its provider or server, and only while an agent
  that uses it is working. Commands that still run after the turn get no values
  until the agent works again.
- To add a value, the gateway decrypts the HTTPS requests to that host, with a
  certificate authority that sandboxes trust. It passes other HTTPS through unread,
  and checks the host only when a connection opens. If you remove a host, such
  connections stay open, and each session can open new ones until its next turn.
- The gateway connects to these hosts only if a public authority signed their
  certificate. It refuses WebSockets to them. Over plain HTTP, it refuses all
  WebSockets.

:::caution
Code in a sandbox cannot read a key. While the agent works, it can still use the key
for any request to the host. Use credentials that have only the rights that your
agents need.
:::

## Agents that call agents

Agents can call other agents over [A2A](../reference/api/a2a.md). An agent acts as
the owner of its session: it can use every agent that this person or key can use,
also in other spaces. These calls cannot do anything else, such as change an agent.

`limits.maxAgentDepth` limits how many agents can call each other in a chain. `0`
turns these calls off.

Sandboxes can also reach the public address of the API. A key or token that an agent
finds, such as in a file, works there as for any other client. If a gateway in front
of the API adds a key, make it authenticate its callers. Otherwise, sandboxes get
the rights of that key.
