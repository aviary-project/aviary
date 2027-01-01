---
title: Installation
description: What a cluster needs to run Aviary, and how to install its Helm chart with Agent Substrate.
---

Aviary is installed with one Helm chart, which also installs
[Agent Substrate](https://github.com/agent-substrate/substrate) release v1.1.0.
The [quick start](../start/quick-start.md) installs it without any value in a
cluster on your machine; this page describes what the chart needs in a cluster
of your own. Aviary has been tested only on a local cluster: see
[Limitations](../start/overview.md#limitations).

## What the cluster needs

- **Kubernetes 1.37 or later**, for its pod certificates and cluster trust
  bundles. Substrate issues certificates to its components and the Supervisors
  as the former, and publishes its authorities as the latter.
- **Room.** Without values, the pods request about 3 CPUs and 3 GiB of memory,
  and their volumes 40 GiB of the default storage class.
- **Trusted nodes.** `atelet` runs as root on every node, and the workers run
  the sandboxes in gVisor as root with added capabilities.
- **Memory pressure (PSI)** in the kernel of the workers' nodes, so that a
  sandbox that runs out of memory
  [ends without its neighbors](./troubleshooting.md#turns-fail-with-out_of_memory).
- **Network policies** that the cluster's network plugin enforces: the
  chart and Substrate restrict what reaches their parts with them, and let the
  workers reach nothing but the egress gateway and DNS on port 53.
- **The service account token issuer**, in `substrate.kubernetesIssuer`.
  Substrate's API checks the Supervisors' tokens against it. On EKS, it is
  the cluster's OpenID Connect issuer.
- **The gVisor releases.** `atelet` downloads them from the public bucket
  `gs://gvisor`, or from the object storage: see
  [Mirrors](./mirrors.md#the-releases-of-gvisor).

## The chart

With Helm 4, install a [version](https://github.com/aviary-project/aviary/releases)
with your values:

```bash
helm upgrade --install aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --create-namespace --values my-values.yaml --wait --timeout 10m
```

To check first that GitHub made the version from Aviary's repository, use the
[GitHub CLI](https://cli.github.com). The chart names its images by digest, so
this holds for them too:

```bash
gh attestation verify oci://ghcr.io/aviary-project/charts/aviary:<version> --repo aviary-project/aviary
```

The chart installs Substrate's control plane in `ate-system`, the workers in
`aviary-runtime`, and Aviary in the release namespace. It reads nothing from
the cluster, so a GitOps tool such as Argo CD can apply it as Helm does. It
also installs Substrate's CRDs, so a tool that validates every resource
before applying any must skip that check for the resources that use them.

The chart refuses unknown values, so a misspelled key does not go
unnoticed. [Configuration](../reference/configuration.md) lists them all.

An installation begins without a [space](./spaces.md) for agents. Declare one, or
create it with the [`aviary` command](../reference/cli.md):

```bash
aviary spaces create default
```

## What it runs

| Part | What it is |
| --- | --- |
| The Supervisors | The API, and what runs the turns. `supervisor.replicas` of them. |
| The state metrics | One pod that serves the installation's state metrics from the database. |
| PostgreSQL | One database for Substrate and Aviary, unless `database.external` names yours. |
| Valkey | The event log, unless `events.external` names yours. |
| The store | An S3 gateway that keeps the snapshots of sleeping sandboxes on a volume, unless `objectStorage.location` names a bucket. |
| Agent Substrate | Its API server, controller, router, egress gateway, identity server, and `atelet` on every node. |
| The workers | `workers.replicas` pods that hold the awake sandboxes. |

The chart's PostgreSQL and Valkey are for evaluation: they use fixed
passwords, guarded only by network policies. Use your own for anything else.

## Values to start from

A values file for an installation that uses its own database, event log and
bucket, and signs callers in:

```yaml
supervisor:
  replicas: 2
  url: https://aviary.example.com
database:
  external:
    secret: aviary-database
events:
  external:
    secret: aviary-events
objectStorage:
  location: s3://example-bucket/aviary/
  region: eu-west-1
substrate:
  kubernetesIssuer: https://oidc.eks.eu-west-1.amazonaws.com/id/EXAMPLE
  serviceAccountAnnotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::123456789012:role/aviary-snapshots
auth:
  issuers:
    - url: https://idp.example.com/realms/company
      audiences: [aviary]
  admins:
    groups: [aviary-admins]
egress:
  allowedHosts:
    - https://registry.npmjs.org
    - https://pypi.org
    - https://files.pythonhosted.org
workers:
  replicas: 4
  resources:
    requests: {cpu: "8", memory: 16Gi}
```

The sections below describe the database, the event log and the bucket, with
the Secrets that it names. [Sign-in](./sign-in.md) and
[Network and egress](./egress.md) describe `auth` and `egress`, and
[Capacity](./capacity.md#workers-and-sandboxes) the workers.

## Your own database

`database.external` connects Aviary and Substrate to a PostgreSQL of yours,
14 or later. Each has its own users and schema in the same database. Prepare
the database once with the two scripts in the chart package's `files/`, as
a user that may create roles:

```bash
psql --set=ON_ERROR_STOP=1 \
  --set=substrate_schema=substrate \
  --set=substrate_owner_role=substrate_owner --set=substrate_owner_user=substrate_owner_user \
  --set=substrate_owner_password=… \
  --set=substrate_readwrite_role=substrate_readwrite --set=substrate_readwrite_user=substrate_readwrite_user \
  --set=substrate_readwrite_password=… \
  --file=files/substrate-setup.sql
```

```bash
psql --set=ON_ERROR_STOP=1 --set=aviary_user=aviary --set=aviary_password=… --file=files/aviary-setup.sql
```

Then give the chart the three connection strings, as values or in a Secret
of yours in both `ate-system` and the release namespace, under the keys
`substrateOwner`, `substrateReadWrite` and `aviary`:

```yaml
database:
  external:
    secret: aviary-database
```

The Supervisors keep their tables in the schema named after their user, which
PostgreSQL's default search path selects. They use `LISTEN` to hear each
other's changes, which a pooler in transaction mode, such as PgBouncer's,
does not support: connect them directly, or through a pooler in session
mode.

## Your own event log and object storage

Give all Supervisors the same writable Valkey or Redis endpoint. Put its
URL under the key `uri` in the Secret named by `events.external.secret`.
Use `valkeys` or `rediss` for TLS.
See [Storage](./storage.md#the-event-log) for sizing.

`objectStorage.location` names an S3 bucket, such as `s3://bucket/aviary/`,
for the snapshots. Substrate reaches it with the access key of
`objectStorage.secret`, or with the identity of its service accounts, to
which `substrate.serviceAccountAnnotations` can give a role. See
[Storage](./storage.md#snapshots).

## Encryption keys

The [secrets](../reference/api/registry.md#values) that the API takes, such as
provider keys, are stored encrypted. The chart creates the Secret
`aviary-encryption` in the release's namespace with a random key in the entry
`k1`, unless it exists. **[Back it up](./backup.md) with the database: without it,
the stored secrets cannot be read.** Before you install the chart with a database
that has been in use, put the Secret back: the Supervisors do not start with another
key of the same name. If the key is lost, delete the Secret, name a new entry in
`encryption.key`, such as `k2`, and give the secrets again.

To use a Secret of yours, name it in `encryption.secret`. Each of its entries is a
key, 32 random bytes in base64, as `openssl rand -base64 32` makes one.

`encryption.key` names the entry that encrypts new secrets. To rotate, add an
entry, wait about a minute for the Supervisors to see it, and name it in
`encryption.key`. Keep the old entries: secrets encrypted with them open only
with them.

## Images

The images are for amd64 and arm64, and come from `ghcr.io` and `docker.io`. If
your cluster does not reach these, see [Mirrors](./mirrors.md#the-images-of-the-chart).

Substrate pulls sandbox images itself over HTTPS, from a registry that it
reaches without credentials, or with the kubelet image credential provider that
`substrate.atelet.imageCredentialProvider` names. With that provider, whoever
defines a sandbox in a space can run every image that the provider can pull:
name the registries for spaces to use in
[`sandbox.registries`](../reference/configuration.md#sandboxes). To run another
harness, see [Harness images](./harness-images.md).

## The app

The app is a web UI for agents and conversations. Install that of the chart's
version:

```bash
kubectl apply --filename https://github.com/aviary-project/aviary/releases/download/v<version>/aviary-app.yaml
```

The Service `aviary-app` in `aviary-system` serves it, and passes requests under
`/v1` and `/a2a` on to the API, so exposing it is enough for people and for
clients of the API. People [sign in](./sign-in.md#the-app) to it, or give it a
key.

## Reaching the API

The chart exposes the API as the Service `aviary-supervisor` on port 80, and
adds no Ingress. The `aviary` command reaches it through
`kubectl port-forward`.

Every request needs a credential. The chart creates a
[master key](./sign-in.md#master-keys), with which you may do everything. Before
you open the API to others, have them [sign in](./sign-in.md) with your identity
provider, or put something in front of it that authenticates them, such as an
API gateway that adds the key. Set `supervisor.url` to the address at which
clients reach the API, which the agents' cards name.

## Remove Aviary

```bash
helm uninstall aviary --namespace aviary-system --cascade foreground --wait
```

This first has the Supervisors store what the sandboxes have, and removes nothing else
until that is done. If it takes longer than `--timeout`, 5 minutes by default, run it
again. `kubectl delete` with its manifest removes the [app](#the-app).

If another tool than Helm applied the chart, or the cluster cannot pull Aviary's
images, do the first part yourself: delete the WorkerPool `aviary` in
`aviary-runtime`, wait until no pods are left there and a minute more for the last
snapshots, and delete the SandboxConfig `gvisor-default`. Then remove the rest. In
Helm, do so with `--no-hooks`, which also ends a `helm uninstall` that was interrupted.
With `kubectl delete --cascade foreground`, leave out what has the annotation
`helm.sh/resource-policy: keep`, such as the volume with the snapshots.

The volumes, the Secrets with the keys and the definitions of the resources stay, and
on the nodes `/var/lib/ate` and `/var/lib/atelet` with images and snapshots. With
them, another installation in the namespace goes on where this one stopped. To delete
these too, with all conversations, begin with the
[declared spaces](./spaces.md#deleting-a-space), [clear the nodes](./backup.md#restore),
and end with:

```bash
kubectl delete namespace aviary-system ate-system
kubectl get crds,clustertrustbundles --output name |
  grep -E '\.(aviary-project|ate)\.dev(:|$)' | xargs kubectl delete
```
