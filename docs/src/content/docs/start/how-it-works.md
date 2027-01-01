---
title: How it works
description: The parts of Aviary, and the path of a message to an agent's sandbox and back.
---

Aviary runs in a Kubernetes cluster. A small one on your own computer is enough.

![The parts of Aviary, and what each of them talks to](../../../assets/diagrams/architecture.svg)

- The **Supervisor** serves the API, queues turns and records conversations.
- **[Agent Substrate](https://github.com/agent-substrate/substrate)** runs the
  sandboxes on workers, and puts idle ones to sleep.
- The **runner** in each sandbox drives the agent's **harness** over the
  [Agent Client Protocol](https://agentclientprotocol.com).
- The **egress gateway** connects sandboxes to the outside. It blocks hosts that are
  not [allowed](../operate/egress.md#allowed-hosts), and adds keys to requests.

## The path of a turn

![The six steps of a turn, from a client's message to the end of the turn](../../../assets/diagrams/turn.svg)

1. **Send.** A client sends a message. The first message starts a session.
2. **Queue.** The turn waits for earlier turns of its session, and for room on a
   worker.
3. **Wake.** Aviary creates the session's sandbox, or wakes it.
4. **Run.** The runner passes the message to the harness. The harness works in
   the sandbox, and calls the model and tools through the egress gateway.
5. **Stream.** Clients follow the work as it happens, and the Supervisor records
   it. If the harness asks a question, the turn waits for
   [an answer](../use/conversations.md#approvals).
6. **End.** The sandbox keeps the files for the next turn, and sleeps when it is
   idle.

[Architecture](../operate/architecture.md) has the details for platform
engineers, and [Codebase](../contribute/codebase.md) for contributors.
