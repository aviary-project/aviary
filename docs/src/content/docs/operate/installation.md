---
title: Install on a cluster
description: What a cluster needs to run Aviary for your organization, and how to install it there.
---

A Helm chart installs Aviary, and a manifest installs its web app. First read
[Architecture](./architecture.md), [Security](./security.md) and the
[limitations](../start/overview.md#limitations). For your own computer, follow the
[quick start](../start/quick-start.md) instead.

## Requirements

- **Kubernetes 1.37 or later**, with the DNS domain `cluster.local`, and one
  installation per cluster. The chart brings its own
  [Agent Substrate](https://github.com/agent-substrate/substrate), and cannot use one
  that is already there.
- **A separate cluster**, if you can. On every node, Aviary runs a pod that can read
  the snapshots of all sessions. Workers can start on any node, too.
- **A network plugin that enforces network policies.** Without them, every pod can
  [read the chart's database](./security.md#installation).
- **Nodes with amd64 or arm64, and with pressure stall information (PSI).** The file
  `/proc/pressure/memory` exists on them. On other nodes, a sandbox that runs out of
  memory can stop the others on its worker.
- **A model provider with OpenAI's Responses API**, which the built-in Codex uses. For
  another API, use [another harness](./harness-images.md).
- **Public certificates** for model providers, MCP servers, secret stores, object
  storage and the registries of your sandbox images. Only an
  [identity provider](./sign-in.md#connect-an-identity-provider) can have a private
  authority. All but the registries can also use plain HTTP, which sends keys
  unencrypted.
- **Access to `ghcr.io`, `docker.io` and `storage.googleapis.com`** from the nodes and
  from the pods in `ate-system`, or [mirrors](./mirrors.md).
- **No forward proxy.** Aviary connects to all servers directly, and has no setting for
  a proxy.
- **Resources.** The default values need one node with 4 CPUs and 8 GiB of memory, and
  a default storage class. [Capacity](./capacity.md#workers) helps you plan for more.

If the cluster enforces Pod Security, label `ate-system` and `aviary-runtime` with the
level `privileged`, and the other [namespaces](./architecture.md#components) with
`baseline`. Do this while Helm waits, since the chart creates them.

You also need the issuer of the cluster's service account tokens. It is the field
`issuer` in this output:

```bash
kubectl get --raw /.well-known/openid-configuration
```

If it is not `https://kubernetes.default.svc.cluster.local`, set it in
`substrate.kubernetesIssuer`. With a wrong issuer, the installation succeeds but
agents cannot run. An issuer outside the cluster needs a public certificate, and the
pods in `ate-system` must be able to reach it.

## Example values

These values connect your own database, event log, bucket and identity provider, for
example on Amazon EKS, where Aviary has not been tested:

```yaml
supervisor:
  replicas: 2
  url: https://aviary.example.com
  serviceAccountAnnotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::123456789012:role/aviary-storage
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
    eks.amazonaws.com/role-arn: arn:aws:iam::123456789012:role/aviary-storage
auth:
  issuers:
    - url: https://idp.example.com/realms/company
      audiences: [aviary]
  admins:
    groups: [aviary-admins]
egress:
  allowedHosts:
    - https://api.openai.com
    - https://mcp.example.com
    - https://registry.npmjs.org
    - https://pypi.org
    - https://files.pythonhosted.org
workers:
  replicas: 4
  resources:
    requests: {cpu: "8", memory: 16Gi}
```

[Database and storage](./storage.md) shows how to prepare the database, both Secrets
and the role for the bucket. [Sign-in](./sign-in.md) describes `auth`,
[Network and egress](./egress.md#allowed-hosts) the allowed hosts, and
[Capacity](./capacity.md#workers) the workers.
[Configuration](../reference/configuration.md) lists all values.

## Install the chart

With Helm 4 and cluster-admin rights, install a
[version](https://github.com/aviary-project/aviary/releases) with your values:

```bash
helm upgrade --install aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --create-namespace --values my-values.yaml --wait --timeout 10m
```

While Helm waits, apply the Secrets that your values name, because the chart creates
the namespace `ate-system`. If Helm times out,
[find the reason](./troubleshooting.md#the-installation-times-out).

The chart pins all images by digest. To verify beforehand that it was built from
Aviary's repository, use the [GitHub CLI](https://cli.github.com):

```bash
gh attestation verify oci://ghcr.io/aviary-project/charts/aviary:<version> --repo aviary-project/aviary
```

GitOps tools can apply the chart too, but this has not been tested. In Argo CD, set
the sync option `SkipDryRunOnMissingResource=true`.

## Install the app

Apply the manifest for the version of your chart:

```bash
kubectl apply --filename https://github.com/aviary-project/aviary/releases/download/v<version>/aviary-app.yaml
```

It expects the chart in the namespace `aviary-system`. If people sign in with an
identity provider, also [register a client](./sign-in.md#register-a-client) at the
provider.

## Expose the API and the app

Route the address of your installation to port 80 of the Service `aviary-app` in
`aviary-system`. The app passes requests under `/v1` and `/a2a` on to the API, so
people and API clients can use the same address. Without the app, route to the
Service `aviary-supervisor`.

Set `supervisor.url` to this address. Clients find it in the Agent Cards.

Both Services speak plain HTTP, so your ingress or gateway has to provide HTTPS.
People can sign in to the app with an identity provider only over HTTPS or at
`localhost`. The ingress or gateway must also:

- pass on responses without buffering them, because answers are streamed
- wait up to 330 seconds for a response, because forking a session can take minutes
- pass on WebSockets and the original `Host` header, which terminals need
- accept request bodies up to `limits.maxFileBytes`

Then [create a space and an agent](../start/quick-start.md#create-an-agent). Before
you give the address to others, work through the
[security checklist](./security.md#before-you-open-it-to-others).

## Private registries

Substrate pulls the images of sandboxes itself, without the credentials of the nodes.
If a registry needs credentials, name the nodes' kubelet credential provider in
[`substrate.atelet.imageCredentialProvider`](../reference/configuration.md#agent-substrate).

:::caution
Every editor of a space can then run all images that the provider can pull. List the
registries that spaces can use in
[`sandbox.registries`](../reference/configuration.md#sandboxes).
:::
