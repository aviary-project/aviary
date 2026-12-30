---
title: Metrics
description: The Prometheus metrics of the Supervisors and of the installation's state, and where to scrape them.
---

Aviary exposes metrics for individual Supervisors and for the installation.

## Where to scrape

Select pods by `app.kubernetes.io/component`. Scrape `/metrics` on port
9092 (`metrics`) on each selected pod.

Sum [turn metrics](#turns) across `supervisor` pods. The `state-metrics`
pod reads [installation state](#state) from the database at each scrape.
Enable or disable it with [`stateMetrics.enabled`](./configuration.md#supervisor).

Each Supervisor also serves Go runtime and process metrics.

## Turns

| Metric | Type | Labels | |
| --- | --- | --- | --- |
| `aviary_turn_queue_length` | Histogram | | Number of queued turns when a turn is accepted, including that turn. |
| `aviary_messages_refused_total` | Counter | `reason` | Messages refused with [`queue_full`, `sender_queue_full`, `delegation_limit`, `delegation_deadlock`, `storage_rate` or `storage_full`](./api/a2a.md#errors). |
| `aviary_turns_followed` | Gauge | | Turns that this Supervisor follows. |
| `aviary_turns_ended_total` | Counter | `state`, `reason` | Turns that have ended, by state and, for failed turns, [reason](./extensions/activity/v1.md#the-turn-of-a-task). |
| `aviary_turn_queue_duration_seconds` | Histogram | | Time from a turn's message, or from when the turns before it in its session ended, until it left the queue. |
| `aviary_turn_startup_duration_seconds` | Histogram | `space`, `sandbox` | Time from a turn leaving the queue until its harness was ready for the message, waking the sandbox included. |
| `aviary_turn_startup_failures_total` | Counter | `space`, `sandbox` | Turns that failed before their harness was ready. `aviary_turns_ended_total` has the reasons. |
| `aviary_turn_run_duration_seconds` | Histogram | `state` | Time from a turn's harness being ready until the turn ended. |
| `aviary_turn_recorded_events` | Histogram | `state` | Runner events per ended turn with at least one recorded event. Includes hidden reports and repeated updates. Replays count once. |
| `aviary_turn_generated_bytes` | Histogram | `state` | UTF-8 bytes in the names and JSON payloads of those events. Incomplete records cover only the saved portion. |
| `aviary_output_held_seconds_total` | Counter | | Time for which turns and background work had more output than their [pace](./configuration.md#output) lets through. See [Heavy use](../operate/observability.md#heavy-use). |
| `aviary_turn_tokens_total` | Counter | `kind` | Tokens that turns used, as their harnesses report them: `input`, `output`, `thought`, `cached_read`, `cached_write`. Harnesses differ in what they count. |
| `aviary_approval_wait_seconds` | Histogram | `outcome` | Seconds waiting for answers. Overlapping requests count once. The last request determines the option kind, `cancelled` or `other`. Surface answers count as `other`. |
| `aviary_sandboxes_crashed_total` | Counter | `space`, `sandbox`, `reason` | Crashed sandboxes that went back to their last snapshot, with or without a turn running: [`out_of_memory`](../operate/troubleshooting.md#turns-fail-with-out_of_memory) or `other`. |

The `sandbox` label is what the session's agent named for its sandbox when that
was made or woke last.

## Workers

Every Supervisor reports all workers: take the maximum across the pods, not
the sum.

| Metric | Type | Labels | |
| --- | --- | --- | --- |
| `aviary_worker_cpu_cores` | Gauge | `worker` | CPU of a worker, which `worker` names by its pod. |
| `aviary_worker_memory_bytes` | Gauge | `worker` | Memory of a worker. |

## Requests

| Metric | Type | Labels | |
| --- | --- | --- | --- |
| `aviary_open_connections` | Gauge | | Requests that this Supervisor [holds open](./api/overview.md#concurrent-requests): event streams, terminals, file transfers, calls that wait for their task and requests that wait for a sandbox. |
| `aviary_requests_refused_total` | Counter | | Requests refused with [`request_busy`](./api/overview.md#errors). |
| `aviary_auth_refused_total` | Counter | `reason` | Requests refused with [`unauthenticated`](./api/overview.md#errors): for a `missing` credential, a refused `token` of an identity provider, a `key` or a personal token that is unknown, expired, revoked or paused, an `app_key` that [the app](../operate/sign-in.md#the-app) added though people sign in, or a refused `sandbox_token` of an agent. |
| `aviary_database_wait_seconds_total` | Counter | | Time for which requests and the Supervisor's own work have waited for a [connection to the database](../operate/capacity.md#the-supervisors). |

## State

| Metric | Type | Labels | |
| --- | --- | --- | --- |
| `aviary_sandboxes` | Gauge | `state` | Sandboxes of sessions that have not ended: `awake`, `asleep` or `lost`. |
| `aviary_awake_sandboxes` | Gauge | `space`, `agent`, `sandbox`, `worker` | Awake sandboxes of each agent on each [worker](#workers). |
| `aviary_awake_sandbox_cpu_cores` | Gauge | `space`, `agent`, `sandbox`, `worker` | CPU that they take of the worker: the sum of their [limits](./configuration.md#sandboxes), used or not. |
| `aviary_awake_sandbox_memory_bytes` | Gauge | `space`, `agent`, `sandbox`, `worker` | Memory that they take of the worker, likewise. |
| `aviary_turns` | Gauge | `state` | Unfinished turns by state. See the [quarantine alert](../operate/observability.md#quarantine-alert). |
| `aviary_turns_oldest_age_seconds` | Gauge | `state` | Age of the oldest turn in the group, or zero if empty. Measured from submission for queued turns and from dispatch for all others. |

### Turn states

| `state` | Meaning |
| --- | --- |
| `queued` | Waiting for dispatch. |
| `starting` | Dispatched, waiting for the harness. |
| `running` | The harness has started the turn. |
| `awaiting_approval` | Waiting for an approval or an answer on a surface. |
| `quarantined` | The session is blocked because a stop is unconfirmed. |
