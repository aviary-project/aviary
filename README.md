<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/src/assets/wordmark-dark.svg">
    <img src="docs/src/assets/wordmark.svg" alt="Aviary" height="88">
  </picture>
</h1>
<p align="center">
  AI agent harnesses on Kubernetes, as A2A agents with a sandbox for every
  conversation.
</p>

Aviary turns AI agent harnesses, such as Codex and OpenCode, into agents
that people and other software can call. You describe an agent once: a
sandbox with a harness in it, a model, and the instructions and tools that
it works with. Aviary serves it over the
[Agent2Agent (A2A) protocol](https://a2a-protocol.org), and runs each
conversation in a sandbox of its own on Kubernetes.
[Agent Substrate](https://github.com/agent-substrate/substrate) runs the
sandboxes: a sandbox sleeps while its conversation is idle, and wakes with
its files for the next message.

> **Status:** Aviary is at an early stage and has only run on a local
> cluster. See the
> [limitations](docs/src/content/docs/start/overview.md#limitations).

## How it works

<p align="center">
  <img src="docs/src/assets/diagrams/overview.svg" width="900" alt="The aviary command, your apps and other agents call an agent over A2A, directly or through an AI gateway. Aviary serves a card for every agent, and runs every conversation in a sandbox of its own, which sleeps while the conversation is idle.">
</p>

1. **Describe an agent.** Register your model providers and MCP servers,
   and describe the agent: a sandbox, a model, its instructions and its MCP
   servers. It gets an address and an
   [Agent Card](docs/src/content/docs/reference/api/a2a.md).
2. **Call it.** The `aviary` command talks to the agent over A2A, and so can
   anything else that speaks the protocol: your own clients, other agents
   and AI gateways.
3. **Aviary runs the conversation.** Each conversation is a session with a
   sandbox of its own, and each message in it is a turn. The sandbox runs
   the harness in gVisor and keeps the session's files. It sleeps when the
   session goes quiet, and the next message wakes it.

[How it works](docs/src/content/docs/start/how-it-works.md) shows the parts
behind this, and follows a message from a client to the sandbox and back.

## Why Aviary

- **Every agent speaks A2A.** Registering an agent gives it an address and
  an Agent Card, so any A2A 1.0 client can talk to it.
- **A sandbox for every conversation.** A conversation's harness runs in
  gVisor, in a sandbox that no other conversation shares. Its home directory
  keeps the conversation and its files from one message to the next.
- **Asleep when idle.** An idle sandbox sleeps as a snapshot that uses no
  CPU or memory, and the next message wakes it where it left off. A small
  pool of workers serves many conversations.
- **No keys in sandboxes.** Provider keys, MCP server headers and your
  users' tokens are added to requests on their way out, so no sandbox holds
  them.
- **Controlled egress.** An agent reaches only the hosts that the
  installation and its turn allow, and every connection is logged with the
  turn, session, agent, space and user that it is for.
- **A person in the loop.** When a harness asks a person for permission,
  the turn waits for the answer while its sandbox sleeps.
- **Spaces and sign-in.** Agents, sandboxes, providers and MCP servers live in
  [spaces](docs/src/content/docs/operate/spaces.md). Callers
  [sign in](docs/src/content/docs/operate/sign-in.md) with your identity
  provider's tokens, whose groups give them roles in spaces, and each turn
  runs as the person who sent it.
- **Declared or by hand.** Register agents over the API, or
  [declare](docs/src/content/docs/operate/spaces.md#declaring-a-space) a
  space with all that it holds as Kubernetes resources, which take effect
  without a restart.
- **A platform to build on.** Install it, and connect your own applications
  to its API: they call the agents over A2A, and give your users what they
  need around them. See
  [Building on the core](docs/src/content/docs/operate/building-on-the-core.md).

## Quick start

```sh
kind create cluster
helm install aviary oci://ghcr.io/aviary-project/charts/aviary \
  --namespace aviary-system --create-namespace --wait --timeout 10m
```

Then, with the `aviary` command of the
[latest release](https://github.com/aviary-project/aviary/releases/latest):

```sh
aviary spaces create default
aviary providers create models --url https://api.openai.com/v1 --api-key-file ~/openai.key
aviary agents create helper --sandbox codex --provider models --model gpt-5.2
aviary chat helper
```

The [quick start](docs/src/content/docs/start/quick-start.md) lists what your
machine needs, walks through each step and opens the web app. Your applications
call the agent over A2A, with any A2A SDK: see
[Call it](docs/src/content/docs/use/agents.md#call-it). To build Aviary from
source, see [Contributing](CONTRIBUTING.md).

## Documentation

- **Start here:**
  [What is Aviary](docs/src/content/docs/start/overview.md) ·
  [Quick start](docs/src/content/docs/start/quick-start.md) ·
  [How it works](docs/src/content/docs/start/how-it-works.md)
- **Use:**
  [Model providers](docs/src/content/docs/use/model-providers.md) ·
  [MCP servers](docs/src/content/docs/use/mcp-servers.md) ·
  [Agents](docs/src/content/docs/use/agents.md) ·
  [Conversations](docs/src/content/docs/use/conversations.md) ·
  [Approvals](docs/src/content/docs/use/approvals.md)
- **Operate:**
  [Installation](docs/src/content/docs/operate/installation.md) ·
  [Sign-in](docs/src/content/docs/operate/sign-in.md) ·
  [Spaces](docs/src/content/docs/operate/spaces.md) ·
  [Network and egress](docs/src/content/docs/operate/egress.md) ·
  [Storage](docs/src/content/docs/operate/storage.md) ·
  [Harness images](docs/src/content/docs/operate/harness-images.md) ·
  [Building on the core](docs/src/content/docs/operate/building-on-the-core.md)
- **Contribute:**
  [Contributing](CONTRIBUTING.md) ·
  [Development environment](docs/src/content/docs/contribute/development.md) ·
  [Testing](docs/src/content/docs/contribute/testing.md)
- **Reference:**
  [API](docs/src/content/docs/reference/api/overview.md) ·
  [A2A](docs/src/content/docs/reference/api/a2a.md) ·
  [CLI](docs/src/content/docs/reference/cli.md) ·
  [Configuration](docs/src/content/docs/reference/configuration.md) ·
  [Metrics](docs/src/content/docs/reference/metrics.md)

The pages are in [`docs/`](docs); `make docs-dev` serves them as a site at
http://localhost:4321.

## License

[Apache License 2.0](LICENSE). The images have the licenses of what is in them in
`/licenses`, and the archives of the CLI in `licenses/`. The source code of the
packages of Debian and Alpine in the images is in the image `aviary-sources` of
the same version.
