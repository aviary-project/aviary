---
title: Security
description: What isolates agents from your systems, and what does not.
---

Agents run commands that a model writes, and act on text that strangers can
influence. Assume that the code in a sandbox can be hostile.

## Trust boundaries

### Node

Each session runs in its own [gVisor](https://gvisor.dev) sandbox, which separates it
from the kernel of the node. Sandboxes of all spaces share the same workers and
nodes.

Not covered:

- **An escape from gVisor.** Workers run as root with added capabilities, so an
  escape can lead to root on the node.
- **A compromised node.** Every node holds the credentials for the object storage,
  which contains the [snapshots](./storage.md#snapshots) of all sessions.

Run Aviary in a separate cluster. In a shared one, this taint keeps other workloads
off the nodes of the workers:

```bash
kubectl taint node <node> ate.dev/sandboxClass=gvisor:NoSchedule
```

It does not keep workers off the other nodes.

### Sandbox

Sessions never share a sandbox, and only the Supervisors can connect to one. The keys
of model providers and MCP servers stay outside.

Not covered:

- **Use of these keys.** Code in a sandbox cannot read them, but it
  [can send requests with them](./egress.md#keys-and-headers) while the agent works.
- **Secrets that you put there.** Instructions, files, and the arguments and
  environment variables of
  [MCP servers that run as a command](../use/mcp-servers.md#add-a-command) are
  readable in the sandbox.
- **Actions of the agent.** Agents act without asking. Approval requests come from
  the harness. Do not rely on them as a safeguard.

### Egress

Connections leave a sandbox only through the egress gateway, which
[logs](../reference/logs.md#egress-gateway) them. By default, it allows every host at
ports 80 and 443, including your private network and the Services in the cluster. To
restrict this, [set the allowed hosts](./egress.md#allowed-hosts).

Not covered:

- **Data sent to an allowed host.** Agents can send it anything. Most HTTPS passes
  through the gateway unread.
- **Pictures in replies.** Agents can link to pictures at any HTTPS site, and the
  reader's browser loads them. An agent can send data to any host this way.
- **DNS lookups.** The DNS servers of the cluster answer them, and nothing logs them.
  While all hosts are allowed, an agent can send data to anyone in the names that it
  looks up.
- **Different rules for each space.** One list of hosts applies to the whole
  installation.

### Space

The API checks the caller's [role](./spaces.md#roles) for every request. Users read
only their own sessions, and only the
[session owner](./spaces.md#access-to-sessions) can continue a session.

Not covered:

- **Editors and owners of the space.** They can read all of its sessions, run any
  image that [`sandbox.registries`](../reference/configuration.md#sandboxes) allows,
  and send the values of its [secret stores](./secrets.md#secret-stores) to any
  allowed host.
- **Agents that call agents.** An agent can use
  [every agent that its session owner can use](./egress.md#agents-that-call-agents),
  in other spaces too.
- **Rights in Kubernetes.** Anyone who can create or change Space or Member
  resources [can take over a space](./gitops.md#who-can-declare).

### Installation

Every request to the API needs a credential from your identity provider or from
Aviary, except health checks and the one that shows how to sign in. Network policies
keep other pods away from the database, the event log, the object store and
Substrate's API.

Not covered:

- **Access to the namespaces.** Anyone who can read Secrets or create pods in the
  [namespaces of the installation](./architecture.md#components) controls it.
- **Access to the stored data.** Aviary
  [does not encrypt](./storage.md) conversations, files and snapshots.
- **Clusters that ignore network policies.** Every pod can then read the chart's own
  [database, event log and object store](./storage.md).
- **Traffic inside the cluster.** Connections to sandboxes and to Substrate are
  encrypted. Requests to the app, the API and the chart's own stores are not. Every
  pod can read the metrics without a credential.
- **Hosts that receive user tokens.** Anyone who runs one
  [can act as these users](./secrets.md#user-tokens).

## Before you open it to others

1. Run Aviary in a separate cluster, or [taint the nodes](#node) of the workers.
2. Set `egress.allowedHosts` to the hosts that your agents need. Leave
   `egress.allowAnyHttpPort` off, since it opens all HTTP services in your network.
3. [Connect your identity provider](./sign-in.md#connect-an-identity-provider), with
   `audiences` and with claims that people cannot change themselves.
4. Serve the app and the API
   [over HTTPS](./installation.md#expose-the-api-and-the-app).
5. Use your [own database, event log and object storage](./storage.md), with
   encryption and restricted access.
6. Limit the images that spaces can run with
   [`sandbox.registries`](../reference/configuration.md#sandboxes), especially if you
   use [private registries](./installation.md#private-registries).

Report a vulnerability in Aviary
[privately on GitHub](https://github.com/aviary-project/aviary/security/advisories/new).
