---
title: Metrics
description: The Prometheus metrics of Aviary, with their labels and values.
---

These are Aviary's metrics for Prometheus.
[Observability](../operate/observability.md#metrics) shows how to scrape them.

## Where to scrape

- **Supervisors** serve metrics of [turns](#turns), [workers](#workers) and
  [requests](#requests). Each pod counts only its own work: add up the pods, except
  for workers.
- **State metrics**, a single pod, serves the [state](#state) of the installation. It
  reads the database at each scrape.
  [`stateMetrics.enabled`](./configuration.md#supervisor) turns it off.

## Turns

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `aviary_turn_queue_length` | Histogram | | Queued turns when a turn is accepted, including that turn. |
| `aviary_messages_refused_total` | Counter | `reason` | Messages refused with [`queue_full`, `sender_queue_full`, `delegation_limit`, `delegation_deadlock`, `storage_rate` or `storage_full`](./api/a2a.md#errors). |
| `aviary_turns_followed` | Gauge | | Running turns that this Supervisor handles. |
| `aviary_turns_ended_total` | Counter | `state`, `reason` | Turns that ended as `completed`, `cancelled`, `expired` or `failed`. Failed turns have a [`reason`](./api/turns.md#failure-reasons). |
| `aviary_turn_queue_duration_seconds` | Histogram | | Time in the queue. Waiting for earlier turns of the session does not count. |
| `aviary_turn_startup_duration_seconds` | Histogram | `space`, `sandbox` | Time from leaving the queue until the harness was ready, including waking the sandbox. |
| `aviary_turn_startup_failures_total` | Counter | `space`, `sandbox` | Turns that failed before their harness was ready. |
| `aviary_turn_run_duration_seconds` | Histogram | `state` | Time from the harness being ready until the turn `completed`, `failed` or was `cancelled`. |
| `aviary_turn_recorded_events` | Histogram | `state` | Events that an ended turn recorded. |
| `aviary_turn_generated_bytes` | Histogram | `state` | Size of those events. |
| `aviary_output_held_seconds_total` | Counter | | Time that turns and background work were [slowed down](./limits.md#turn-output) because of too much output. |
| `aviary_turn_tokens_total` | Counter | `kind` | Tokens that the harnesses reported: `input`, `output`, `thought`, `cached_read` or `cached_write`. Some harnesses also count cached tokens as `input`. |
| `aviary_approval_wait_seconds` | Histogram | `outcome` | Time that turns waited for a person. The outcome is `allow_once`, `allow_always`, `reject_once`, `reject_always`, `cancelled`, or `other`, such as an answer on a [surface](./api/surfaces.md). |
| `aviary_sandboxes_crashed_total` | Counter | `space`, `sandbox`, `reason` | Crashed sandboxes that returned to their last snapshot: [`out_of_memory`](../operate/troubleshooting.md#out_of_memory) or `other`. |

The `sandbox` label is the name of the sandbox definition that the session last
started or woke with.

## Workers

Every Supervisor reports all workers that take sandboxes. Use the maximum of the
pods, not the sum.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `aviary_worker_cpu_cores` | Gauge | `worker` | CPU of the worker. The label is the name of its pod. |
| `aviary_worker_memory_bytes` | Gauge | `worker` | Memory of the worker. |

## Requests

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `aviary_open_connections` | Gauge | | Requests that this Supervisor [holds open](./limits.md#api-requests), such as event streams, terminals and file transfers. |
| `aviary_requests_refused_total` | Counter | | Requests refused with [`request_busy`](./api/overview.md#errors). |
| `aviary_auth_refused_total` | Counter | `reason` | Requests refused with [`unauthenticated`](./api/overview.md#errors), by the [reason](#refused-credentials). |
| `aviary_database_wait_seconds_total` | Counter | | Time that this Supervisor has waited for a [database connection](../operate/capacity.md#supervisors). |

### Refused credentials

| `reason` | The request had |
| --- | --- |
| `missing` | No credential. |
| `token` | A token of an identity provider that the API does not accept. |
| `key` | A key or a personal token that is unknown, expired, revoked or paused. |
| `app_key` | A master key that the app added from its variable `AVIARY_KEY`, although people sign in. |
| `sandbox_token` | No valid token of its sandbox, in a call from an agent. |

## State

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `aviary_sandboxes` | Gauge | `state` | Sandboxes of sessions that have not ended: `awake`, `asleep` or `lost`. |
| `aviary_awake_sandboxes` | Gauge | `space`, `agent`, `sandbox`, `worker` | Awake sandboxes. |
| `aviary_awake_sandbox_cpu_cores` | Gauge | `space`, `agent`, `sandbox`, `worker` | Sum of their CPU limits, which is the CPU that they reserve on the worker. |
| `aviary_awake_sandbox_memory_bytes` | Gauge | `space`, `agent`, `sandbox`, `worker` | Sum of their memory limits. |
| `aviary_turns` | Gauge | `state` | Unfinished turns by their [state](#turn-states). |
| `aviary_turns_oldest_age_seconds` | Gauge | `state` | Age of the oldest of those turns, or `0`. Queued turns count from their message, others from when they left the queue. |

### Turn states

| `state` | Meaning |
| --- | --- |
| `queued` | The turn waits in the queue. |
| `starting` | It has left the queue, and its harness is not ready. |
| `running` | The harness works on it. |
| `awaiting_approval` | It waits for an approval or an answer on a surface. |
| `quarantined` | Aviary cannot confirm that it stopped, and [blocks the session](../operate/troubleshooting.md#a-session-is-quarantined). |
