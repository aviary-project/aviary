---
title: Configuration
description: The values of the Helm chart, with their defaults and meanings.
---

These tables list every value of the chart. The comments in its `values.yaml`
explain them in more detail. This command prints the file:

```bash
helm show values oci://ghcr.io/aviary-project/charts/aviary --version <version>
```

A Secret that a value names has to be in the release namespace, unless the table
says otherwise.

## Change a value

Edit your values file, and upgrade to the version that you already run:

```bash
helm upgrade aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --values my-values.yaml --wait
```

Without a values file, keep the values that are set, and add the new one:

```bash
helm upgrade aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --reuse-values --wait --set <value>=<new>
```

`helm list --namespace aviary-system` shows your version. For a list, use `--set-json`
instead, as in `--set-json 'egress.allowedHosts=["https://api.openai.com"]'`.

The pods read connection strings and access keys only when they start. After you
change one in your own Secret, restart them:

```bash
kubectl --namespace aviary-system rollout restart deployment/aviary-supervisor deployment/aviary-state-metrics
kubectl --namespace ate-system rollout restart deployment/ate-api-server daemonset/atelet
```

## Images

An empty `image` value means the image of the release. Images that you name
yourself are pulled as given, without the mirrors.

| Value | Default | Meaning |
| --- | --- | --- |
| `mirrors.docker.io` | `""` | [Mirror](../operate/mirrors.md#images) of Docker Hub for the chart's images, such as `mirror.example.com/docker-hub`. |
| `mirrors.ghcr.io` | `""` | Mirror of `ghcr.io` for the chart's images. |

## Supervisor

| Value | Default | Meaning |
| --- | --- | --- |
| `supervisor.image` | `""` | Image of the Supervisor. |
| `supervisor.replicas` | `1` | Number of [Supervisors](../operate/capacity.md#supervisors). |
| `supervisor.podAnnotations` | `{}` | Annotations of their pods. |
| `supervisor.resources` | `requests: {cpu: 100m, memory: 128Mi}`, `limits: {memory: 1Gi}` | Resources of a Supervisor, and of the database migration before it starts. |
| `supervisor.url` | `""` | Address of the API that Agent Cards name, such as `https://aviary.example.com`. Needed behind a proxy that ends TLS or changes the host. |
| `supervisor.serviceAccountAnnotations` | `{}` | Annotations of the Supervisors' service account, such as a cloud role with access to [uploaded files](../operate/storage.md#object-storage). |
| `stateMetrics.enabled` | `true` | Whether a pod serves the [state metrics](./metrics.md#state). |
| `stateMetrics.podAnnotations` | `{}` | Annotations of that pod. |
| `stateMetrics.resources` | `requests: {cpu: 10m, memory: 64Mi}`, `limits: {memory: 128Mi}` | Resources of that pod. |

## Sign-in

| Value | Default | Meaning |
| --- | --- | --- |
| `auth.masterKey.secret` | `""` | Secret with [master keys](../operate/sign-in.md#master-key), one per entry: at least 32 letters, digits or `-_~+/`. Empty: `aviary-master-key`, which the chart creates. |
| `auth.issuers` | `[]` | [Identity providers](../operate/sign-in.md#connect-an-identity-provider) that sign people in, with these [fields](#identity-providers). Empty: the API accepts only keys. |
| `auth.admins.users` | `[]` | User names of [administrators](../operate/spaces.md#roles), with the `prefix` of their provider. |
| `auth.admins.groups` | `[]` | Groups of administrators, with the `prefix` of their provider. |
| `auth.signInDays` | `30` | Days after a person's last sign-in until their personal tokens, their open terminals and calls between their agents stop working. |
| `auth.personalTokens` | `true` | Whether people can create and use [personal tokens](../operate/spaces.md#personal-tokens). Their provider also needs `audiences`. |
| `auth.userTokenHosts` | `[]` | Hosts that can receive [users' tokens](../operate/secrets.md#user-tokens), as URLs in the form of `egress.allowedHosts`. |
| `auth.cli.issuer` | `""` | The `url` of the provider where the app and the CLI sign people in. Empty: the app uses the first by `url`, and `aviary login` needs `--key`. |
| `auth.cli.clientId` | `""` | ID of the [client](../operate/sign-in.md#register-a-client) that the app and the CLI share at that provider. The app can also have its own. |
| `auth.cli.scopes` | `[openid, offline_access]` | Scopes that the CLI requests. `offline_access` gives it a refresh token, and the app leaves it out. |

### Identity providers

Each entry of `auth.issuers` has these fields. Only `url` is required.

| Field | Meaning |
| --- | --- |
| `name` | What the app calls the provider. The default is the host of its `url`. |
| `url` | The issuer, exactly as in the `iss` claim of its tokens. |
| `audiences` | The audiences that the API accepts in `aud`. Without them, it accepts tokens for every application of the provider. |
| `claims` | The claims with a person's `username`, `name` and `groups`, or dotted paths to them. The defaults are `preferred_username`, `name` and `groups`. |
| `prefix` | Added before the user names and groups of the provider. Only one provider can have none, and no prefix can start with another. |
| `replaces` | The `url` of the provider that this one [replaces](../operate/sign-in.md#replace-a-provider). |
| `caBundle` | PEM certificates of the authorities that signed the provider's certificate. They replace the public authorities. |

## Spaces

| Value | Default | Meaning |
| --- | --- | --- |
| `spaces.editable` | `true` | Whether administrators can create and delete spaces by hand. `false`: only [Space resources](../operate/gitops.md) can, and nobody can change what undeclared spaces hold. |

## Audit log

| Value | Default | Meaning |
| --- | --- | --- |
| `audit.retentionDays` | `365` | Days until an entry of the [audit log](../operate/observability.md#audit-log) is deleted. `0`: never. |

## Encryption

| Value | Default | Meaning |
| --- | --- | --- |
| `encryption.secret` | `""` | Secret with [encryption keys](../operate/secrets.md#encryption-keys), one per entry: 32 random bytes in base64. Empty: `aviary-encryption`, which the chart creates. |
| `encryption.key` | `k1` | Entry that encrypts new secrets. Keep the earlier entries. |

## Sandboxes

| Value | Default | Meaning |
| --- | --- | --- |
| `sandbox.builtins` | `{codex: {}}` | Sandboxes of every space, by name, each with an [`image`](../operate/harness-images.md#use-the-image) by digest and optional `resources`. `codex` has the release's image. `codex: null` removes it. |
| `sandbox.resources` | `limits: {cpu: "2", memory: 2Gi}` | Size of the built-in sandboxes that set no other. Both limits are required. |
| `sandbox.registries` | `[]` | Where spaces can take images from, such as `ghcr.io/our-org`, besides the repositories of the built-in images. Empty: anywhere. Open sessions keep their images. |
| `sandbox.idleSeconds` | `300` | Seconds until an [idle session](../operate/capacity.md#idle-sessions) or a turn that waits for a person sleeps, and a silent terminal closes. `0`: never. |
| `sandbox.retentionSeconds` | `0` | Seconds after its last message until a session ends, even with background work, and its sandbox and files are deleted. `0`: never. |
| `runner.image` | `""` | Image of the program that runs the harness in every sandbox, by digest. |
| `runner.batchMilliseconds` | `50` | Milliseconds of an agent's text that one event collects. `0`: every piece is an event. |

Even if `sandbox.idleSeconds` is `0`, idle sessions sleep when another session needs
their capacity, and all sessions when their worker stops. A turn that waits for an
answer on a [surface](./api/surfaces.md) always sleeps after a few seconds.

## Egress

| Value | Default | Meaning |
| --- | --- | --- |
| `egress.allowedHosts` | `["https://*", "http://*"]` | The only [hosts](../operate/egress.md#allowed-hosts) that sandboxes reach, including model providers and MCP servers. Entries cannot be IP addresses or `localhost`. Default: every host at ports 80 and 443. |
| `egress.allowAnyHttpPort` | `false` | Allows every host over plain HTTP at any port, including Services in the cluster. |
| `egress.localhost` | `""` | Host name or IPv4 address that sandboxes use for `localhost` in URLs of providers and MCP servers. Needs no entry in `egress.allowedHosts`. Empty: such URLs are refused. |

## Workers

| Value | Default | Meaning |
| --- | --- | --- |
| `workers.image` | `""` | Image of the workers. Empty: the release's. |
| `workers.replicas` | `2` | Number of [workers](../operate/capacity.md#workers), which hold the awake sandboxes. |
| `workers.resources` | `requests: {cpu: 500m, memory: 1Gi}`, `limits: {cpu: "8", memory: 16Gi}` | Resources of a worker. The limits of its sandboxes have to fit into its own. |

## Limits

`0` turns a limit off, unless the table says otherwise. A
[sender](./limits.md#senders) is a person or a key of a space.

| Value | Default | Meaning |
| --- | --- | --- |
| `limits.maxActiveSessions` | `0` | [Active sessions](./limits.md#senders) of all senders together. With `0`, as many as fit on the workers. |
| `limits.maxActiveSessionsPerSender` | `10` | Active sessions of one sender. A key can have [its own limit](./api/keys.md#keys-of-a-space). |
| `limits.maxQueuedTurns` | `500` | Queued turns of all senders. |
| `limits.maxQueuedTurnsPerSender` | `100` | Queued turns of one sender. |
| `limits.maxQueueWaitSeconds` | `3600` | Seconds in the queue until a turn expires. Waiting for earlier turns of its session does not count. |
| `limits.maxStartupSeconds` | `600` | Seconds after leaving the queue until a turn without a ready harness fails with `startup_timed_out`. Includes waking the sandbox and pulling its image. |
| `limits.maxTurnSeconds` | `0` | Seconds after leaving the queue until a turn is stopped and fails with `timed_out`. Time waiting for a person does not count. |
| `limits.maxStallSeconds` | `3600` | Seconds [without progress](./api/turns.md#turns-without-progress) until a turn is stopped and fails with `stalled`. |
| `limits.maxAgentDepth` | `3` | Agents in a chain of calls below the session that a client started. `0`: agents cannot start sessions with other agents. |
| `limits.maxMessageBytes` | `8388608` | Bytes of a request with a message, including the files and pictures in it. At least 1. |
| `limits.maxFileBytes` | `536870912` | Bytes of a file that a client uploads, for a message or into a workspace. At least 1. |
| `limits.unnamedFileSeconds` | `86400` | Seconds until an uploaded file that no message names is deleted. At least 1. |
| `limits.storageActionsPerMinute` | `1024` | New turns, uploads and forks of one sender. See [what counts](./limits.md#storage-per-sender). |
| `limits.storageBytesPerMinute` | `1073741824` | Bytes of one sender's new messages, uploads and forks. |
| `limits.maxRecordBytesPerSender` | `0` | Bytes that the database keeps of one sender's messages and the agents' output. |
| `limits.maxFileBytesPerSender` | `0` | Bytes that the object storage keeps of one sender's files. |

## Database

To use [your database](../operate/storage.md#database), set `database.external.secret`,
or all three connection strings.

| Value | Default | Meaning |
| --- | --- | --- |
| `database.external.secret` | `""` | Name of the Secrets with the connection strings: `substrateOwner` and `substrateReadWrite` in `ate-system`, `aviary` in the release namespace. |
| `database.external.substrateOwner` | `""` | Connection string of Substrate's owner user. |
| `database.external.substrateReadWrite` | `""` | Connection string of Substrate's read-write user. |
| `database.external.aviary` | `""` | Connection string of Aviary's user. |
| `database.postgres.image` | `""` | Image of the chart's PostgreSQL, which runs if `database.external` is empty. |
| `database.postgres.resources` | `requests: {cpu: 250m}` | Its resources. |
| `database.postgres.volume.size` | `10Gi` | Size of its volume. |
| `database.postgres.volume.storageClass` | `""` | Storage class of its volume. Empty: the cluster's default. |

## Event log

| Value | Default | Meaning |
| --- | --- | --- |
| `events.retentionSeconds` | `3600` | Seconds after its last entry until the stream of a turn or a session expires. At least 1. |
| `events.external.secret` | `""` | Secret with the URL of your Valkey or Redis under `uri`. |
| `events.external.uri` | `""` | That URL, if you name no Secret, such as `valkeys://user:password@host:6379`. |
| `events.valkey.image` | `""` | Image of the chart's Valkey, which runs if `events.external` is empty. |
| `events.valkey.resources` | `requests: {cpu: 100m, memory: 256Mi}` | Its resources. See [how to size it](../operate/storage.md#event-log). |

## Object storage

The values under `objectStorage.files` apply only if `objectStorage.files.location`
is set.

| Value | Default | Meaning |
| --- | --- | --- |
| `objectStorage.location` | `""` | S3 location of the [snapshots](../operate/storage.md#object-storage), such as `s3://bucket/prefix/`. Empty: the chart's store. |
| `objectStorage.region` | `us-east-1` | Region of the bucket. |
| `objectStorage.endpoint` | `""` | Endpoint of a store other than Amazon S3, such as `http://s3.example.com:9000`. |
| `objectStorage.pathStyle` | `false` | Whether requests name the bucket in their path. Many stores other than Amazon S3 need this. |
| `objectStorage.secret` | `""` | Secret with an `accessKeyId` and a `secretAccessKey`, in `ate-system`, and in the release namespace unless `objectStorage.files.location` is set. |
| `objectStorage.accessKeyId` | `""` | Access key, if you name no Secret. Without either, Substrate and the Supervisors use the identities of their service accounts. |
| `objectStorage.secretAccessKey` | `""` | Secret of that access key. |
| `objectStorage.files.location` | `""` | S3 location of uploaded files, such as `s3://bucket/files/`. Empty: `aviary/` below the snapshots. |
| `objectStorage.files.region` | `us-east-1` | Region of that bucket. |
| `objectStorage.files.endpoint` | `""` | Endpoint of that store, if it is not Amazon S3. |
| `objectStorage.files.pathStyle` | `false` | Whether requests to that store name the bucket in their path. |
| `objectStorage.files.secret` | `""` | Secret with an `accessKeyId` and a `secretAccessKey` for that store. |
| `objectStorage.files.accessKeyId` | `""` | Access key, if you name no Secret. Without either, the Supervisors use the identity of their service account. |
| `objectStorage.files.secretAccessKey` | `""` | Secret of that access key. |
| `objectStorage.store.image` | `""` | Image of the chart's store, which runs if `objectStorage.location` is empty. |
| `objectStorage.store.replicas` | `1` | Number of its pods. |
| `objectStorage.store.resources` | `requests: {cpu: 100m}` | Resources of each pod. |
| `objectStorage.store.volume.size` | `30Gi` | Size of its volume. |
| `objectStorage.store.volume.storageClass` | `""` | Storage class of its volume. Empty: the cluster's default. |
| `objectStorage.store.volume.accessMode` | `ReadWriteOnce` | `ReadWriteOnce`: its pods run on the node that mounts the volume. `ReadWriteMany`: they run on any node. |
| `objectStorage.store.volume.existingClaim` | `""` | Claim in the release namespace to use instead of a new one. Set `accessMode` to match it. |

## Agent Substrate

| Value | Default | Meaning |
| --- | --- | --- |
| `substrate.atespace` | `aviary` | Name of the Substrate atespace that holds the templates of the sandboxes. |
| `substrate.kubernetesIssuer` | `https://kubernetes.default.svc.cluster.local` | [Issuer](../operate/installation.md#requirements) of the cluster's service account tokens. |
| `substrate.snapshots.detachDelay` | `30m` | How long a node keeps a snapshot that it took. Until then, the session can wake from it on that node. |
| `substrate.gvisor.location` | `gs://gvisor` | Where the nodes download [gVisor](../operate/mirrors.md#gvisor-releases), such as `s3://bucket/gvisor`. |
| `substrate.serviceAccountAnnotations` | `{}` | Annotations of Substrate's service accounts, such as a cloud role with access to the snapshots. |
| `substrate.atelet.imageCredentialProvider.binDir` | `""` | Directory on the nodes with the plugins of the kubelet's [image credential provider](../operate/installation.md#private-registries). |
| `substrate.atelet.imageCredentialProvider.config` | `""` | Path of its configuration on the nodes. Unless both are set, sandbox images are pulled without credentials. |
| `substrate.atelet.localhostRegistry` | `""` | For a local cluster, the registry that serves sandbox images at `localhost`. |
| `substrate.telemetry` | `OTEL_TRACES_EXPORTER: none`, `OTEL_METRICS_EXPORTER: prometheus` | OpenTelemetry environment variables of Substrate's components. |
