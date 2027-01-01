---
title: Observability
description: Connect Aviary to your own Prometheus, Grafana and log storage, and set up alerts.
---

Aviary and Agent Substrate serve Prometheus metrics, and write their logs to
standard output.

## Metrics

Scrape `/metrics` on every pod port named `metrics` or `prometheus`, in
`aviary-system` and in `ate-system`. If your Prometheus finds pods by
annotations, set them for port 9092 in `supervisor.podAnnotations` and
`stateMetrics.podAnnotations`.

Two
[Grafana dashboards](https://github.com/aviary-project/aviary/tree/main/deploy/grafana)
show the [metrics of Aviary](../reference/metrics.md) and of Substrate. They
need these labels:

| Dashboard | Labels |
| --- | --- |
| Both | `namespace` and `pod`, from the scraped pod |
| `substrate.json` | Also `component`, from the pod's label `app`, and `job="substrate"` |
| `aviary.json`, for its egress tables | In Loki: `app`, from the pod's label, and `container` |

The development cluster sets them in its configurations of
[Prometheus](https://github.com/aviary-project/aviary/blob/main/hack/kind/prometheus.yaml)
and
[Alloy](https://github.com/aviary-project/aviary/blob/main/hack/kind/alloy.yaml).

## Alerts

Start with these, and adjust the thresholds to your installation.

### A session is quarantined

Aviary could not confirm that a turn stopped, and blocks its session.
[Troubleshooting](./troubleshooting.md#a-session-is-quarantined) shows how to
release it:

```promql
sum(aviary_turns{state="quarantined"}) > 0
```

### Turns wait too long

Most turns leave the queue at once. If they do not,
[find out why](./troubleshooting.md#turns-stay-queued):

```promql
histogram_quantile(0.95, sum by (le) (rate(aviary_turn_queue_duration_seconds_bucket[10m]))) > 60
```

This alert stays silent if no turn leaves the queue at all. Also alert if turns
expire there, and if no worker takes sandboxes:

```promql
sum(increase(aviary_turns_ended_total{state="expired"}[10m])) > 0
```

```promql
absent(aviary_worker_cpu_cores)
```

### A Supervisor waits for the database

On average, more than one of its requests waits for a
[database connection](./capacity.md#supervisors):

```promql
rate(aviary_database_wait_seconds_total[5m]) > 1
```

## Logs

Collect the logs of `aviary-system`, `ate-system` and `aviary-runtime`. To
follow what happened in a session, search all of them for its ID. Two of them
show who did what, as [JSON lines](../reference/logs.md):

- **The Supervisors** log requests to the API, refused credentials, and the
  commands that people run in sandboxes.
- **The egress gateway** logs every connection and request that leaves a sandbox
  through it.

Restrict who can read these logs. They name people, and the addresses that their
agents open.

## Audit log

The audit log records who changed a space or what it holds, with the old and the
new values, and what people did in the sessions of others:

```bash
aviary --space team-a audit --search helper
```

The database keeps an entry for
[`audit.retentionDays`](../reference/configuration.md#audit-log). To keep
entries longer, collect the lines of the Supervisors that contain
`"msg":"audit"`.
