---
title: Capacity
description: How many sessions an installation can run at once, and what to change when turns wait.
---

All spaces share the workers, which hold the sandboxes that are awake. Their
number and size decide how many sessions can be active at once. Sleeping
sandboxes do not count.

## Workers

Each awake sandbox takes its CPU and memory limits from one worker, used or not.
With the default sizes, a worker of 8 CPUs and 16 GiB holds four sandboxes of 2
CPUs and 2 GiB.

To size your workers, divide their resources by what a sandbox takes. For 30
active sessions of 2 CPUs and 4 GiB each, four workers of 16 CPUs and 36 GiB
hold 32:

```yaml
sandbox:
  resources: # of the built-in sandboxes
    limits: {cpu: "2", memory: 4Gi}
workers:
  replicas: 4
  resources:
    requests: {cpu: "16", memory: 36Gi}
    limits: {cpu: "16", memory: 36Gi}
```

- **Give workers some spare memory**, because they keep a little for themselves.
  With 32 GiB, each would hold only seven of these sandboxes.
- **Request the limits.** By default, a worker requests much less, so that it
  starts on a small machine. A node can then get more sandboxes than it has
  memory for, and they crash.
- **Decide who defines sandboxes.** Editors of a space can define one almost as
  large as a worker, unless you
  [restrict changes by hand](./gitops.md#restrict-changes-by-hand).

Workers can be full without a problem: idle sandboxes sleep when another session
needs the capacity. Add workers when
[turns wait too long](./observability.md#alerts).

## Queue

Turns that cannot start wait in one queue. Senders are served in rotation, so a
backlog of one does not delay the others. Turns with a large sandbox can wait
longer, because smaller sandboxes that fit go first.

Even if workers have capacity, a turn waits while its session is busy with an
earlier one. It also waits while its sender, or all senders together, have as
many [active sessions](../reference/limits.md#senders) as allowed.

Keep `limits.maxActiveSessionsPerSender` below what the workers hold, or one
sender can fill them. [Other limits](../reference/configuration.md#limits)
decide how many turns can wait, and how long they can wait and run.

## Idle sessions

An idle sandbox sleeps after `sandbox.idleSeconds`, or sooner if another session
needs the capacity. A shorter time frees capacity earlier. A longer time avoids
waking the sandbox between messages.

A session with [background work](../use/conversations.md#background-work), such
as a development server, is not idle. It keeps its place even while other turns
wait. To stop such work automatically, set
[`sandbox.retentionSeconds`](../reference/configuration.md#sandboxes).

:::caution
`sandbox.retentionSeconds` ends every session that gets no message for that
long, and deletes its sandbox with all files.
:::

## Supervisors

Run [at least two](./architecture.md#availability), with
`supervisor.replicas: 2`. Each one has its own limits:

- **Requests.** If requests are refused with `request_busy`, add another
  Supervisor.
- **Database connections.** If a Supervisor
  [waits for them](./observability.md#alerts), set `pool_max_conns` in the
  connection string of
  [`database.external`](../reference/configuration.md#database), as in
  `…/aviary?pool_max_conns=20`. If the string is in your own Secret,
  [restart the Supervisors](../reference/configuration.md#change-a-value). The
  database must allow as many connections for each of them. If that does not help,
  the database is slow.
- **Event log connections.** Every open stream takes one. Your Valkey or Redis
  must allow enough for all Supervisors.

## Shared keys

An application that sends the messages of many people with one
[key](./spaces.md#keys) is a single sender for Aviary. Its users share the
limits of one person, and one place in the rotation of the queue. Limit each
user in the application, and give the key more sessions:

```bash
aviary --space team-a keys update slack-bot --max-active-sessions 50
```

Also raise these values for the number of users. They apply to every sender of
the installation:

- `limits.maxQueuedTurnsPerSender`
- `limits.storageActionsPerMinute` and `limits.storageBytesPerMinute`, which
  limit how fast a sender adds messages and files

If people [sign in](../build/applications.md#authenticate-users) to Aviary
themselves, each of them is a separate sender.
