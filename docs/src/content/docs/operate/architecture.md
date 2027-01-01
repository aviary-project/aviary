---
title: Architecture
description: The parts of an Aviary installation, and what stops working when one of them fails.
---

An installation runs in one Kubernetes cluster. Use this page to plan its network
rules and to prepare for failures.

![The parts of Aviary, and what each of them talks to](../../../assets/diagrams/architecture.svg)

## Components

Aviary runs in the namespace of the release, `aviary-system`, and its workers in
`aviary-runtime`. The chart also installs
[Agent Substrate](https://github.com/agent-substrate/substrate), which manages the
sandboxes, in `ate-system`.

| Part | Pods | Without it |
| --- | --- | --- |
| Supervisors: the API, the queue and the turns | `supervisor.replicas` | The API and the app do not answer. Sandboxes cannot open connections. |
| App: the web UI | 1 | The API answers only at its [own Service](./installation.md#expose-the-api-and-the-app). |
| PostgreSQL | 1, or your own | Everything stops. |
| Event log: Valkey | 1, or your own | Everything stops. |
| Object store | `objectStorage.store.replicas`, or your own | Uploads fail. Sessions that slept for a while cannot wake. |
| State metrics | 1 | Only their [metrics](../reference/metrics.md#state) are missing. |
| Workers: run the sandboxes | `workers.replicas` | No turn starts. |
| Substrate API: places sandboxes on workers | Several | Sandboxes cannot start, sleep, wake or open connections. |
| Router: connects Supervisors to sandboxes | 1 | No turn starts, and running turns show no progress. Open terminals close. |
| Egress gateway: connects sandboxes to the outside | 1 | Connections of sandboxes break, and they cannot open new ones. |
| atelet: moves images and [snapshots](./storage.md#snapshots) | 1 per node | Sandboxes on that node cannot start, sleep or wake. |
| Controller: manages the workers | 1 | New workers are not used. Sandboxes do not leave workers that shut down. |
| Identity server: keys for the tokens of sandboxes | Several | New Supervisors refuse calls between agents. |
| Certificate controller, in `podcertificate-controller-system` | 1 | New pods do not start. Within a day, connections between the parts fail. |

## Connections

The chart's network policies allow the connections between these parts. If your
cluster also denies outgoing traffic, allow it within and between the
[namespaces](#components) of the installation, to DNS and to the Kubernetes API.

These connections can leave the cluster:

| From | To |
| --- | --- |
| Egress gateway | The [allowed hosts](./egress.md#allowed-hosts) |
| Supervisors | Identity providers, [secret stores](./secrets.md#secret-stores), and model providers and MCP servers when someone checks them |
| Pods in `aviary-system` and `ate-system` | Your own [database, event log and object storage](./storage.md) |
| Nodes, atelet | `ghcr.io`, `docker.io`, `storage.googleapis.com` and the registries of your sandbox images, or [mirrors](./mirrors.md) |
| Substrate API | The [issuer of service account tokens](./installation.md#requirements), if it is outside the cluster |

## Availability

Run at least two Supervisors. If one stops, another continues its turns within a
minute. Open streams and terminals close, and clients connect again.

For failover of the database, the event log and the object storage,
[connect your own](./storage.md). The router and the egress gateway always run once,
so agents wait while one of them restarts.

If a worker shuts down, for example because you drain its node, its sandboxes
continue on other workers. If a node fails, running turns fail, and all changes since
the sandboxes last slept are lost. [Node maintenance](./upgrades.md#node-maintenance)
covers both.
