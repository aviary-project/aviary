---
title: Codebase
description: Where things are in the repository, how a turn runs through the code, and what a change must keep true.
---

Read [How it works](../start/how-it-works.md) first. It introduces the parts of
Aviary, and this page maps them to the code.

## Repository

| Path | Contents |
| --- | --- |
| `supervisor/` | The Supervisor, in Go. |
| `cli/` | The CLI, in Go. |
| `api/v1/` | Go types of the requests and responses under `/v1`. The Supervisor, the CLI and the tests share them. |
| `runner/` | The runner, in Rust. It drives the harness inside a sandbox. |
| `app/` | The app, in TypeScript with React. It uses only the public API. Its screens are in `src/surfaces`. |
| `deploy/` | The Helm chart, the patches to the Agent Substrate release that it installs, and the Grafana dashboards. |
| `images/`, `docker-bake.hcl` | How the images are built, and the [licenses](https://github.com/aviary-project/aviary/blob/main/images/licenses/README.md) of their contents. |
| `examples/` | Harness images that people [build themselves](../operate/harness-images.md). |
| `hack/kind/` | The [local cluster](./development.md#the-local-cluster). |
| `test/` | [Tests](./testing.md) that need more than one part, and the mock model server. |
| `docs/` | This site, and [how to write for it](https://github.com/aviary-project/aviary/blob/main/docs/README.md). |

The Supervisor, the CLI and the Go tests are one Go module at the root of the
repository. Each Go package and each module of the runner starts with a comment
on what it is for.

## Where to look

| Symptom | Start in `supervisor/internal/` |
| --- | --- |
| A request is refused or allowed by mistake | `api` and `auth`, or `spaces` for what a space can hold |
| A turn waits, hangs or is lost | `driver`, `store` |
| A turn is recorded wrong or incomplete | `turnrecord`, then `driver`. If the runner did not report it, `runner/src` at the root. |
| A sandbox does not wake | `driver`, `sandbox` |
| A request leaves the sandbox without its key | `gateway`, `credentials` |
| A declared resource is not applied | `spaces` |

## The path of a turn

These packages are in `supervisor/internal/` too.

1. **Accept.** `api` identifies the caller with `auth` and checks the message.
   `driver` saves it through `store` as a queued turn.
2. **Dispatch.** The `driver` of any Supervisor takes the turn from the queue
   when its session is free and a worker has room.
3. **Wake.** `driver` creates or wakes the session's sandbox with `sandbox`, the
   client of Agent Substrate and of the runner.
4. **Start.** The runner gives this run of the turn an ID, the *execution*. After
   `driver` has saved the ID through `store`, the runner passes the message to the
   harness.
5. **Record.** The runner reports what the agent does as numbered events.
   `driver` assembles them with `turnrecord`, saves them through `store` and
   publishes them through `events`. `api` streams them to clients.
6. **End.** `driver` saves the outcome. It puts the sandbox to sleep once the
   session has been idle for a while.

While the agent works, Substrate's egress gateway asks the package `gateway` for
the credentials of its requests.

## Invariants

A change must keep all of these true. Tests in `driver` check the ones about
turns by killing Supervisors at each step of a turn.

- **Any Supervisor can do any work.** Supervisors share their state through
  PostgreSQL and the event log. If one stops, another takes over its turns.
- **PostgreSQL has the record, and the event log can be lost.** Save questions,
  answers and outcomes before clients see them. Text and progress can reach
  clients a moment earlier.
- **One turn of a session runs at a time, and one Supervisor writes it.** A lease
  in the event log picks that Supervisor. Because a lease can be lost, the
  database also checks the writer of each change. A Supervisor that is no longer
  the writer stops.
- **A message reaches the harness at most once**, since an agent can do things
  that must not happen twice. After a failure, a Supervisor continues the same
  execution or ends the turn with an unknown outcome. It never sends the message
  again. If it cannot confirm that the turn has stopped, the session is
  [quarantined](../operate/troubleshooting.md#a-session-is-quarantined).
- **Signals can be missed.** Supervisors announce cancellations and answers to
  each other through the event log. Code that waits for a signal must also look
  for the change in the database from time to time.
- **The runner keeps its events until they are saved.** A Supervisor that takes
  over a turn reads the rest from there. The
  [contract between the Supervisor and the runner](https://github.com/aviary-project/aviary/blob/main/test/turn-control/README.md)
  has the details. Tests in Go and in Rust read its examples.
- **A sandbox can go back in time.** After a crash, it wakes from its last
  snapshot, which can contain a turn that has ended since. So the runner has to
  learn which turns have ended before anything uses the sandbox.
- **Sandboxes hold no credentials, and what comes from them is not trusted.** The
  agent controls its sandbox. Credentials are added outside of it, and a runner's
  responses need the same checks as any other input.
- **Shared code knows no harness.** What differs between harnesses belongs in
  their images, behind the [Agent Client Protocol](https://agentclientprotocol.com).
- **One package decides what a space can hold.** `spaces` has the rules, for API
  requests and for Kubernetes resources.
