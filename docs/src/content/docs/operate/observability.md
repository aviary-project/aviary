---
title: Observability
description: Where to find an installation's metrics, logs and the egress log.
---

Use [Prometheus metrics](../reference/metrics.md) to monitor the
installation and the Supervisor logs to investigate individual turns.

## Metrics

For Agent Substrate, scrape `/metrics` on the `prometheus` or `metrics`
port of each component in `ate-system`.

The Grafana dashboard in `deploy/grafana/aviary.json` charts Aviary's
metrics: what the sandboxes of each agent take of the workers, the queue,
turns by state and reason, latencies, approvals, tokens, and the
Supervisors' runtime. The dashboard in
`deploy/grafana/substrate.json` charts Substrate's: its workers and their
placement, actors and their snapshots, the store, the router and the egress
gateway. Both can be imported into any Grafana with a Prometheus data
source.

In the local cluster, `make grafana` installs
[Prometheus](https://prometheus.io), which scrapes Aviary and Substrate,
[Loki](https://grafana.com/oss/loki/) with
[Alloy](https://grafana.com/oss/alloy/), which collect the logs of their
pods, and [Grafana](https://grafana.com) with both dashboards, at
http://localhost:3000.

## Quarantine alert

Alert when a session is [blocked by an unconfirmed stop](./troubleshooting.md#a-session-is-quarantined).
With [state metrics](../reference/metrics.md#state) enabled, use this
expression for a single installation.

```promql
sum(aviary_turns{state="quarantined"}) > 0
```

If you monitor several installations, filter by namespace.

## Heavy use

Aviary slows down a session that reports more than its
[pace](../reference/configuration.md#output) lets through, and refuses a
sender's messages beyond a
[rate](../reference/configuration.md#storage-per-sender). Both are normal for
a while, as with many large images or files. Alert when they go on:

```promql
min_over_time(sum(rate(aviary_output_held_seconds_total[5m]))[30m:1m]) > 0
```

```promql
min_over_time(sum(rate(aviary_messages_refused_total{reason="storage_rate"}[5m]))[30m:1m]) > 0
```

The metrics do not tell whose use it is. For slow sessions, the Supervisors
log `session output held back` once a minute with the session, its sender,
and the turn or `background`. To end it, cancel the turn or stop the
background work.

A new session starts with a burst of its own, and the end of a turn is not
held back. One new session or short turn after the other is therefore not
slowed down. What all turns report is
`sum(rate(aviary_turn_generated_bytes_sum[5m]))`.

## The egress log

Substrate's egress gateway logs every connection and request that leaves a
sandbox, and the Supervisors log the requests of people's commands: see
[The log](./egress.md#the-log). The Aviary dashboard shows both in tables,
from a Loki data source whose lines carry the pod's `app` label and the
`container` name, as Alloy labels them in the local cluster.

## The audit log

The database keeps who changed a space or what it holds, such as its members
and agents, from what to what, and who stopped, ended or deleted someone
else's session or answered in it. The space's owners read it, and
administrators that of every space, in the app, over the
[API](../reference/api/registry.md#audit-log) or with the command:

```bash
aviary --space team-a audit --search reviewer
```

An entry is deleted after 365 days: set
[`audit.retentionDays`](../reference/configuration.md#audit-log) to change
that. To keep the entries elsewhere, collect the Supervisors' log lines whose
`msg` is `audit`. Each has an entry, with who did it as in the lines of
[requests](./sign-in.md#logs), and `…` in place of a field of more than 4 KiB.

## Logs

The Supervisors log JSON lines on their standard output: failed turns and
why, sandboxes that sleep, are lost or are deleted, the values that they
give the egress gateway, and the commands that people run in sandboxes, with
their requests.

## The cluster

In the local cluster, `make headlamp` installs
[Headlamp](https://headlamp.dev), a web UI for the cluster's resources, logs
and events, at http://localhost:4466.
