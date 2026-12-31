---
title: Configuration
description: The values of the Helm chart.
---

The chart's values are in `deploy/charts/aviary/values.yaml`, with comments.
The chart refuses a key that it does not know. Every value of a number of
seconds or bytes is a whole number.

## Images

The chart of a release has its images, by their digests. Another image that one of
the values below names is used as it is.

| Value | Default | |
| --- | --- | --- |
| `mirrors.docker.io`, `mirrors.ghcr.io` | `""` | A [mirror](../operate/mirrors.md#the-images-of-the-chart) of that registry, from which the cluster pulls the chart's images: a registry, with a path if the mirror has one, such as `mirror.example.com/docker-hub`. |

## Supervisor

| Value | Default | |
| --- | --- | --- |
| `supervisor.image` | `""` | The Supervisor's image. |
| `supervisor.replicas` | `1` | Number of Supervisors. See [Capacity](../operate/capacity.md#the-supervisors) for handoff. |
| `supervisor.podAnnotations` | `{}` | Annotations of the Supervisors' pods. |
| `supervisor.resources` | 100m CPU and 128Mi requested, 1Gi limit | The resources of a Supervisor's container, and of the container that migrates the database before it starts. |
| `supervisor.url` | `""` | The address at which clients reach the API, such as `https://aviary.example.com`, which the agents' cards name. Empty: a card names the address of the request for it. |
| `supervisor.serviceAccountAnnotations` | `{}` | Annotations of the Supervisors' service account, which reaches the object storage of files without a key: for example, an IRSA role. |
| `stateMetrics.enabled` | `true` | Whether a pod serves the installation's [state metrics](./metrics.md#state). |
| `stateMetrics.podAnnotations`, `stateMetrics.resources` | | Its annotations and resources. |

## Sign-in

| Value | Default | |
| --- | --- | --- |
| `auth.masterKey.secret` | `""` | A Secret in the release's namespace whose entries are the [master keys](../operate/sign-in.md#master-keys), each at least 32 letters, digits and characters of `-_~+/`. Empty: the Secret `aviary-master-key`, which the chart creates with a random key unless it exists. |
| `auth.issuers` | `[]` | The [identity providers](../operate/sign-in.md#identity-providers) whose tokens the API takes. Empty: the API takes only keys. |
| `auth.admins.users`, `auth.admins.groups` | `[]` | The user names and the groups of the [administrators](../operate/sign-in.md#roles), each with the `prefix` of its provider. |
| `auth.signInDays` | `30` | The days after someone last signed in for which their agents call other agents [as them](../operate/sign-in.md#clients), and their [personal tokens](../operate/sign-in.md#personal-tokens) and open terminals work. |
| `auth.userTokenHosts` | `[]` | The hosts of the model providers and MCP servers that may take the token of a turn's sender, as URLs whose paths are ignored, as `egress.allowedHosts` has them. See [Users' tokens](../operate/sign-in.md#users-tokens). |
| `auth.personalTokens` | `true` | Whether people make and use [personal tokens](../operate/sign-in.md#personal-tokens). |
| `auth.cli.issuer`, `auth.cli.clientId` | `""` | The public client with which `aviary login` signs people in: the `url` of one of `auth.issuers`, and the client's ID there. Empty: `aviary login` is refused. See [The aviary command](../operate/sign-in.md#the-aviary-command). |
| `auth.cli.scopes` | `[openid, offline_access]` | The scopes that `aviary login` asks for. |

## Spaces

| Value | Default | |
| --- | --- | --- |
| `spaces.editable` | `true` | Whether administrators create and delete [spaces](../operate/spaces.md) by hand. `false`: only Space resources do, and nobody changes by hand what an undeclared space holds. |

## Audit log

| Value | Default | |
| --- | --- | --- |
| `audit.retentionDays` | `365` | Days for which the database keeps an entry of the [audit log](../operate/observability.md#the-audit-log). `0` keeps them for good. |

## Encryption

| Value | Default | |
| --- | --- | --- |
| `encryption.secret` | `""` | A Secret in the release's namespace whose entries are the [encryption keys](../operate/installation.md#encryption-keys), each 32 random bytes in base64. Empty: the Secret `aviary-encryption`, which the chart creates with a random key unless it exists. |
| `encryption.key` | `k1` | The entry that encrypts new secrets. |

## Sandboxes

| Value | Default | |
| --- | --- | --- |
| `sandbox.builtins` | `codex: {}` | The [sandboxes](../use/agents.md#sandboxes) that every space has, by name, each with a [harness image](../operate/harness-images.md) by digest as its `image`, such as `registry.example.com/our-harness@sha256:…`, and optionally `resources`, whose limits replace those of `sandbox.resources`. `codex` has the release's image, and `codex: null` removes it. Changes reach a session the [next time it wakes](../operate/upgrades.md#sandboxes). |
| `runner.image` | `""` | The runner's image, by digest. Every sandbox runs the runner from it. |
| `runner.batchMilliseconds` | `50` | Milliseconds to group text or thought fragments into one event. `0` sends each fragment as it arrives. |
| `sandbox.resources` | `limits: {cpu: "2", memory: 2Gi}` | The size of the built-in sandboxes on their workers, by their CPU and memory limits, both required, unless their entries in `sandbox.builtins` give them another. |
| `sandbox.registries` | `[]` | Where the sandboxes that spaces define may have their images from: registries, or paths in them such as `ghcr.io/our-org`. The repositories of the built-in sandboxes' images are always among them. Empty: anywhere. Sessions go on with the sandboxes that they have. |
| `sandbox.idleSeconds` | `300` | Seconds before an idle sandbox can sleep, including time waiting for approval. `0` disables idle sleep. A sandbox can still sleep to free worker capacity or while waiting on a [surface](./api/a2a.md#surfaces). |
| `sandbox.retentionSeconds` | `0` | Seconds of inactivity before a session ends and its sandbox is deleted. The period starts when the session opens and resets with each new message. Background work does not extend it. `0` disables expiration. |

## Egress

| Value | Default | |
| --- | --- | --- |
| `egress.allowedHosts` | `["https://*", "http://*"]` | The hosts that every sandbox may reach besides its agent's model provider and the MCP servers of the agent's space, as URLs whose paths are ignored. See [Allowed hosts](../operate/egress.md#allowed-hosts). |
| `egress.allowAnyHttpPort` | `false` | Lets every sandbox reach any host over plain HTTP at any port, besides `egress.allowedHosts`. See [Allowed hosts](../operate/egress.md#allowed-hosts). |
| `egress.localhost` | `""` | A host, by its name or its IPv4 address, that sandboxes reach in place of `localhost` or a loopback address in the URL of a model provider or an MCP server. Empty: such URLs are refused. |

## Workers

| Value | Default | |
| --- | --- | --- |
| `workers.replicas` | `2` | The number of workers that hold the awake sandboxes, in `aviary-runtime`. |
| `workers.resources` | `requests: {cpu: 500m, memory: 1Gi}`, `limits: {cpu: "8", memory: 16Gi}` | A worker's resources. Its sandboxes fit in its limits by their own. See [Capacity](../operate/capacity.md#workers-and-sandboxes) for what to request. |

The room on the workers limits how many sessions are at work at once.
[Another limit](#per-sender-limits) bounds how many of them are one sender's.

## Limits

| Value | Default | |
| --- | --- | --- |
| `limits.maxActiveSessionsPerSender` | `10` | Sessions of [one sender](#per-sender-limits) that can be at work at once, unless it is a key that [says how many](./api/registry.md#keys). `0`: no limit. |
| `limits.maxQueuedTurns` | `500` | Queued turns across all Supervisors. `0`: no limit. |
| `limits.maxQueuedTurnsPerSender` | `100` | Queued turns of [one sender](#per-sender-limits). `0`: no limit. |
| `limits.maxQueueWaitSeconds` | `3600` | Seconds a turn may wait in the queue before it expires, from its message or from when the turns before it in its session ended. `0`: no limit. |
| `limits.maxStartupSeconds` | `600` | Seconds a turn may take, after it leaves the queue, to reach its harness, including waking its sandbox and pulling the harness image. Waking the sandbox later, such as for an approval, may take as long, and at least 30 seconds. `0`: no limit. |
| `limits.maxTurnSeconds` | `0` | Seconds from dispatch, including startup and excluding time waiting for a person. Overlapping waits count once. The turn is then [stopped](./api/sessions.md#how-a-turn-stops) and fails with `timed_out`. `0`: no limit. |
| `limits.maxStallSeconds` | `3600` | Seconds a turn may go [without progress](./api/sessions.md#turns-without-progress). The turn is then stopped and fails with `stalled`. `0`: no limit. |
| `limits.maxMessageBytes` | `8388608` | Bytes of a request that sends an agent a message, with the files and pictures in it. |
| `limits.maxFileBytes` | `536870912` | Bytes of a file that a client uploads for a message to name. |
| `limits.unnamedFileSeconds` | `86400` | Seconds that a file that no message names is kept. |
| `limits.maxAgentDepth` | `3` | Agents that a chain of agents calling each other over A2A may hold below the session that a client opened. `0`: no agent opens a session. |

### Output

A turn can report any amount of output. One that goes on reporting more
than 2 MiB a second is slowed down to that, after a burst of 32 MiB. The
[background work](./api/sessions.md#background-work) of a session has a pace
of its own, which is the same.

One message of the harness can have up to 64 MiB. A larger one ends the
harness: the turn fails with `output_limit`, and the session loses its
background work. Have the agent write such results to files.

### Calls between agents

Agents can begin any number of tasks for one request, but only 64 at a
time can be unfinished. A task that begins another can go on like that for
64 tasks in a row. Aviary rejects a call beyond either limit with
[`delegation_limit`](./api/a2a.md#errors).

An agent can wait for a task unless every place on the workers that the
task could use would then be held by something that does not end by itself,
such as other waiting turns. Aviary rejects such a call with
[`delegation_deadlock`](./api/a2a.md#errors).

### Per-sender limits

These limits are for callers who [sign in](../operate/sign-in.md) and for the
[keys of spaces](../operate/sign-in.md#keys-of-a-space), and not for master keys.
Aviary tells senders apart by token issuer and subject, or by key, and counts
across Supervisors, agents and spaces. [Calls between agents](../operate/sign-in.md#clients) count toward
the original sender. Turns that find the sender's places taken wait in the
queue.

A session is at work while a turn runs, while [background
work](./api/sessions.md#background-work) goes on, and while its sender has
a terminal, a command or a file transfer open. It counts once. A session
that waits for an approval stops counting when its sandbox sleeps.

A sender with a limit on queued turns also leaves some of the shared queue
to others: one place per 64, rounded up.

### Storage per sender

These limits count like the [other per-sender limits](#per-sender-limits),
except that all callers with a master key share one allowance. `0` disables a
limit.

| Value | Default | What counts |
| --- | --- | --- |
| `limits.storageActionsPerMinute` | `1024` | One action per new turn, file upload or [fork](./api/sessions.md#forks). |
| `limits.storageBytesPerMinute` | `1073741824` | Bytes of new messages and uploaded files, and of the turns and files that a fork copies. What agents write does not count. |
| `limits.maxRecordBytesPerSender` | `0` | Retained messages, output, requests, failures and file metadata. Includes 4 KiB per turn and 1 KiB per file for overhead. |
| `limits.maxFileBytesPerSender` | `0` | Retained file bytes, including pending uploads. |

Both rate limits allow a burst of one minute's worth of work. The
allowances refill continuously. Deleting data does not replenish them.
When the byte allowance is full, a single operation can exceed it.
Aviary deducts the excess from subsequent refills, except that of a fork.

Ending a session keeps its record and attachments. To free space,
[delete the record](./api/sessions.md) after the session ends. Files
count until [storage cleanup](../operate/storage.md#when-sessions-end)
removes them, including unused uploads.

The limits on retained bytes measure logical sizes. An accepted task can still finish,
receive answers and recover if its output takes the sender over a limit.

## Database

| Value | Default | |
| --- | --- | --- |
| `database.external.secret` | `""` | A Secret with the connection strings of Substrate's owner and read-write users and of Aviary's user, under the keys `substrateOwner`, `substrateReadWrite` and `aviary`, in both `ate-system` and the release namespace. |
| `database.external.substrateOwner`, `substrateReadWrite`, `aviary` | `""` | The connection strings, of which the chart makes its Secrets when `secret` is empty. All three, or none. |
| `database.postgres.image` | `""` | The image of the chart's PostgreSQL, when `database.external` names none. |
| `database.postgres.resources` | 250m CPU requested | Its resources. |
| `database.postgres.volume.size`, `storageClass` | `10Gi`, the default class | Its volume. |

See [Your own database](../operate/installation.md#your-own-database).

## Event log

| Value | Default | |
| --- | --- | --- |
| `events.retentionSeconds` | `3600` | Seconds after the last new entry before a turn or session stream expires. Minimum `1`. Reads do not extend the period. |
| `events.external.secret` | `""` | A Secret in the release namespace with the URL of a Valkey or Redis under the key `uri`. |
| `events.external.uri` | `""` | The URL, such as `valkeys://user:password@host:6379`, of which the chart makes its Secret when `secret` is empty. |
| `events.valkey.image` | `""` | The image of the chart's Valkey, when `events.external` names none. |
| `events.valkey.resources` | 100m CPU and 256Mi memory requested, no limit | Size the pod for the [event log](../operate/storage.md#the-event-log). |

## Object storage

| Value | Default | |
| --- | --- | --- |
| `objectStorage.location` | `""` | The S3 location of the snapshots, such as `s3://bucket/` or `s3://bucket/prefix/`. Empty: the chart's store. |
| `objectStorage.region` | `us-east-1` | Its region. |
| `objectStorage.endpoint` | `""` | The endpoint of a store other than Amazon S3, such as `http://s3.example.com:9000`. |
| `objectStorage.pathStyle` | `false` | Whether to address buckets in the path, as many stores other than Amazon S3 need. |
| `objectStorage.secret` | `""` | A Secret in `ate-system` with an access key under `accessKeyId` and `secretAccessKey`, and in the release namespace too unless `objectStorage.files.location` is set. |
| `objectStorage.accessKeyId`, `secretAccessKey` | `""` | The access key, of which the chart makes its Secrets when `secret` is empty. Without either, Substrate and the Supervisors use their service accounts' identity. |
| `objectStorage.files.location` | `""` | The S3 location of the files that clients upload for messages, such as another bucket or another prefix of the same bucket. Empty: the snapshots' storage, under `aviary/`. |
| `objectStorage.files.region`, `endpoint`, `pathStyle` | `us-east-1`, `""`, `false` | As those of the snapshots' storage. |
| `objectStorage.files.secret` | `""` | A Secret in the release namespace with the access key of the files' storage under `accessKeyId` and `secretAccessKey`. |
| `objectStorage.files.accessKeyId`, `secretAccessKey` | `""` | The access key, of which the chart makes its Secret when `secret` is empty. Without either, the Supervisors use their service account's identity. |
| `objectStorage.store.image`, `replicas`, `resources` | `""`, `1`, 100m CPU requested | The chart's store: an S3 gateway, versitygw, that keeps each object as a file on its volume. |
| `objectStorage.store.volume.size`, `storageClass` | `30Gi`, the default class | The store's volume. |
| `objectStorage.store.volume.accessMode` | `ReadWriteOnce` | `ReadWriteOnce`: the store's replicas run on the node that mounts the volume. `ReadWriteMany`: on any node. |
| `objectStorage.store.volume.existingClaim` | `""` | A claim in the release namespace to use instead of the one that the chart makes. |

## Agent Substrate

| Value | Default | |
| --- | --- | --- |
| `substrate.atespace` | `aviary` | The atespace that holds the templates of the sandboxes. Each space's sandboxes are in an atespace of its own. |
| `substrate.kubernetesIssuer` | `https://kubernetes.default.svc.cluster.local` | The issuer of the cluster's service account tokens, against which Substrate's API checks the Supervisors'. On EKS, the cluster's OpenID Connect issuer. |
| `substrate.snapshots.detachDelay` | `30m` | How long after it is taken a snapshot leaves its node. |
| `substrate.gvisor.location` | `gs://gvisor` | Where atelet downloads the gVisor releases: see [Mirrors](../operate/mirrors.md#the-releases-of-gvisor). |
| `substrate.serviceAccountAnnotations` | `{}` | Annotations of the service accounts of Substrate's API server and atelet, which move the snapshots: for example, an IRSA role. |
| `substrate.atelet.imageCredentialProvider.binDir`, `config` | `""` | The nodes' kubelet image credential provider, with which atelet pulls sandbox images from a registry that needs credentials. |
| `substrate.atelet.localhostRegistry` | `""` | For a local cluster: the registry that serves the images that sandboxes name at `localhost`. |
| `substrate.telemetry` | Metrics to scrape, no traces | The OpenTelemetry environment of Substrate's components. |
