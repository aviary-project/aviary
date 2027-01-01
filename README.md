<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/src/assets/wordmark-dark.svg">
    <img src="docs/src/assets/wordmark.svg" alt="Aviary" height="88">
  </picture>
</h1>
<p align="center">
  AI agents in their own sandboxes, on your computer or your Kubernetes cluster.
</p>

Aviary runs AI agents in sandboxes on Kubernetes. A small cluster on your own
computer is enough. You describe an agent once: its model, instructions and tools,
and the harness that runs it, such as Codex. Then you talk to it in a web app or a
terminal, or call it from your own software over the
[Agent2Agent (A2A) protocol](https://a2a-protocol.org).

<p align="center">
  <img src="docs/src/assets/diagrams/overview.svg" width="900" alt="Aviary's web app and CLI, your apps and other agents call an agent over the A2A protocol, directly or through an AI gateway. Aviary serves a card for every agent and runs every conversation in its own sandbox, which sleeps while the conversation is idle and never holds your keys.">
</p>

- **A sandbox for every conversation.** It runs in gVisor, with its own files.
- **Asleep when idle.** An idle sandbox uses no CPU or memory.
- **No keys in sandboxes.** Aviary adds them to requests that leave the sandbox.
- **Network control.** You can limit the hosts that sandboxes reach.
- **Spaces for teams.** People sign in with your identity provider.
- **An open protocol.** Any A2A client can call your agents.

## Quick start

You need
[Docker, kind, `kubectl` and Helm](https://aviary-project.dev/start/quick-start/#before-you-start)
on your computer, and an API key for a model or a local model server.

```sh
kind create cluster
helm install aviary oci://ghcr.io/aviary-project/charts/aviary --namespace aviary-system --create-namespace --wait --timeout 10m
kubectl apply --filename https://github.com/aviary-project/aviary/releases/latest/download/aviary-app.yaml
```

Then [open the app](https://aviary-project.dev/start/quick-start/#open-the-app)
and create your first agent.

## Documentation

- **Use it**: [conversations](https://aviary-project.dev/use/conversations/),
  [agents](https://aviary-project.dev/use/agents/) and the
  [command line](https://aviary-project.dev/use/command-line/)
- **Build on it**:
  [call an agent](https://aviary-project.dev/build/call-an-agent/) from your own
  software, or
  [build an application](https://aviary-project.dev/build/applications/) for many
  users
- **Run it for an organization**:
  [architecture](https://aviary-project.dev/operate/architecture/),
  [security](https://aviary-project.dev/operate/security/) and
  [installation](https://aviary-project.dev/operate/installation/)
- **Contribute**: [how to contribute](CONTRIBUTING.md) and the
  [codebase](https://aviary-project.dev/contribute/codebase/)

The site describes the latest version. The pages of the `main` branch are in
[`docs/`](docs).

## License

[Apache License 2.0](LICENSE). Each image has the licenses of its contents in
`/licenses`, and each archive of the CLI in `licenses/`. The image
`aviary-sources` of the same version has the source code of the Debian and
Alpine packages in the images.
