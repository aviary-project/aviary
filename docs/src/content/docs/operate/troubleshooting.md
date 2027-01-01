---
title: Troubleshooting
description: Find out why an installation, a sign-in, a message or a turn fails, and how to fix it.
---

Below a message, the app shows why its turn failed. The entries about
[failed turns](#turns-fail) are titled with the reason code. This command shows
it as `last_turn.failure.reason`:

```bash
aviary sessions get <session> --output json
```

## Installation

### The installation times out

A pod did not become ready. Find it, and read its events:

```bash
kubectl get pods --all-namespaces
kubectl --namespace <namespace> describe pod <pod>
```

- **No node or volume**: the cluster lacks capacity or a default storage class.
  Check the [requirements](./installation.md#requirements).
- **No image**: the nodes cannot reach `ghcr.io` or `docker.io`. Use a
  [mirror](./mirrors.md#images).
- **No Secret**: one that your values name is missing in the pod's namespace.

### The Supervisors do not start

The line `supervisor stopped` at the end of their log shows the reason as
`error`:

```bash
kubectl --namespace aviary-system logs --selector app.kubernetes.io/component=supervisor \
  --all-containers --ignore-errors
```

- **`the encryption key … is not the one that encrypted the secrets`**: the
  Secret with the encryption keys does not belong to this database.
  [Restore the right one](./secrets.md#encryption-keys).
- **`this Supervisor is built for schema version …`**: a later minor version has
  changed the database. [Install that version](./upgrades.md#roll-back) again.
- **`waiting for the database`** or **`waiting for the event log`**: the
  connection fails. Check the address in the Secret and the network in between.

### The workers are not ready

`helm` does not wait for the workers. Until one is ready, all turns stay queued:

```bash
kubectl --namespace aviary-runtime describe pods
```

- **`FailedScheduling`**: no node has the capacity that a worker
  [requests](./capacity.md#workers).
- **`SandboxRuntimeSyncFailed`**: the node cannot download gVisor.
  [Copy it](./mirrors.md#gvisor-releases) to your object storage.

### A resource is not `Ready`

Aviary cannot use a [resource that declares a space](./gitops.md) or a part of
it. The `Ready` condition shows the
[reason](../reference/resources.md#conditions) and a message:

```bash
kubectl --namespace team-a get aviary
kubectl --namespace team-a describe agent helper
```

If the reason is `DependencyNotReady`, create what is missing.

## Sign-in

### A person sees no spaces

No space has a member with the user name or a group in the person's token. They
can see both in the account settings of the app, or as `USER` and `GROUPS` here:

```bash
aviary whoami
```

- If these are right, [add one of them as a member](./spaces.md#add-members).
  Groups are case-sensitive.
- If the groups are missing, or the user name is an ID, the token contains them
  in other claims. [Set the claims](./sign-in.md#user-names-and-groups).

### `401` after sign-in

The Supervisors refuse the person's token. Their log shows the reason as
`error`:

```bash
kubectl --namespace aviary-system logs deployment/aviary-supervisor --all-pods |
  grep 'credential refused'
```

- **`the token is for …, none of which the issuer's audiences are`**: make the
  identity provider add one of your `audiences` to the tokens of this client.
- **`the token's issuer … is not one of the installation's`**: set the `url` in
  [`auth.issuers`](./sign-in.md#connect-an-identity-provider) to exactly this
  issuer.
- **`discover issuer …`**: the Supervisors cannot reach the identity provider,
  or do not trust its certificate. For a private authority, set `caBundle`.

## Messages are refused

The app shows the refusal in words. Programs get these codes in the
[error](../reference/api/a2a.md#errors).

### `queue_full`

Too many turns wait in the whole installation. If as many sessions are
[active](../reference/limits.md#senders) as `limits.maxActiveSessions` allows,
raise it. If the workers are full, [add some or free capacity sooner](./capacity.md).
If neither, check that they are [ready](#the-workers-are-not-ready).

### `sender_queue_full`

Too many turns of one sender wait. Cancel some, or send the message again later.
If many people send with one key, [raise the limit](./capacity.md#shared-keys).

### `storage_rate`

One sender added more messages or files in a minute than allowed. Try again a
little later. If many people send with one key,
[raise the limits](./capacity.md#shared-keys).

With `storage_full`, the sender has reached a
[limit for what they store](../reference/limits.md#storage-per-sender). Delete
the records of ended sessions.

## Turns stay queued

The app shows below the message what it waits for:

- **Queued behind your other sessions**: the sender has as many
  [active sessions](../reference/limits.md#senders) as allowed. Wait for one of
  them, stop its background work, or close its terminal.
- **Queued behind 5 other sessions**: that is how many `limits.maxActiveSessions`
  lets everyone together have active. Wait for one of them, or raise the limit.
- **Queued for a worker**: no worker has the capacity for the sandbox. See
  [Capacity](./capacity.md#queue), or check that the workers are
  [ready](#the-workers-are-not-ready).
- **Queued**: an earlier turn of the session has not finished. It might wait for
  an answer, or the session is [quarantined](#a-session-is-quarantined).

A turn that waits longer than `limits.maxQueueWaitSeconds` ends as `expired`.
Send the message again.

## Turns fail

These are the reasons that an operator can resolve. The reference lists
[all of them](../reference/api/turns.md#failure-reasons).

### Before you repeat a turn

If the app says that the outcome is unknown, the agent might already have done a
part of the work. Check the affected services first. The
[egress log](../reference/logs.md#egress-gateway) shows which requests left the
sandbox, but not whether they took effect:

```bash
kubectl --namespace ate-system logs deployment/atenet-egress --container envoy |
  grep <session>
```

### `out_of_memory`

The sandbox reached its memory limit and was stopped, with its background work.
Files since it last slept are lost. Give the agent a
[larger sandbox](../use/agents.md#choose-a-sandbox), or instruct it to do less
at once.

### `sandbox_lost`

The sandbox crashed for another reason, for example because its worker restarted
or its node failed. Files since it last slept are lost, or all files if it never
slept. The agent [forgets](../reference/api/turns.md#forgotten-turns) the turns
since then. Look for restarts, then send the message again:

```bash
kubectl --namespace aviary-runtime get pods --output wide
```

If a node has no [pressure stall information](./installation.md#requirements), a
sandbox that runs out of memory can stop its whole worker. All turns there then
fail with `sandbox_lost`, and none with `out_of_memory`.

### `startup_timed_out`

The sandbox or its harness was not ready in time. The message shows what the
turn waited for:

- **`the session's sandbox is not running yet`**: usually, the node still
  downloads the image. The download continues, so send the message again later,
  or raise [`limits.maxStartupSeconds`](../reference/configuration.md#limits).
  Connections to the registry can also time out.
- **`waiting for session activity`**: the agent was changed while its
  [background work](../use/conversations.md#background-work) still runs. Stop
  that work, or send the message again after it finishes.
- **`token issuer … not trusted`**: `substrate.kubernetesIssuer` is not the
  [issuer of your cluster](./installation.md#requirements).
- **`runner control unavailable: HTTP 503`**: the router might still use the old
  certificate of a worker, for up to 90 minutes. The worker then logs
  `expired certificate`:

  ```bash
  kubectl --namespace aviary-runtime logs deployment/aviary --all-pods |
    grep 'expired certificate'
  ```

  Restart the router. Running turns continue:

  ```bash
  kubectl --namespace ate-system rollout restart deployment/atenet-router
  ```

### `sandbox_failed`

The sandbox did not start in several attempts. The message shows the reason: an
image that does not exist, a registry that the node cannot reach or that needs
[credentials](./installation.md#private-registries), or an image
[without a harness](./harness-images.md#build-an-image). Correct the
[sandbox](../use/agents.md#choose-a-sandbox) and send the message again. The
conversation and the files are kept.

### `stalled`

The harness reported nothing for too long, for example because a command waits
for input. The turn's last tool call shows where it stopped. The files are kept,
so a new message can continue from there.

If commands take that long without output, instruct the agent to print their
progress, or raise
[`limits.maxStallSeconds`](../reference/configuration.md#limits).

### `harness_error`

The harness did not start, or the model provider refused a request. The message
shows the provider's answer. Open the provider in the app and choose **Check**:

- **The provider does not answer**: compare its URL and key. Its certificate has
  to come from a [public authority](./egress.md#keys-and-headers).
- **It answers, but turns fail**: it might not have the agent's model, or not
  [the API that the harness uses](../use/model-providers.md).
- **It takes [user tokens](./secrets.md#user-tokens)**: the sender's token might
  have expired. Keep the app open while the turn runs, or give the provider its
  own key.

If you use [your own image](./harness-images.md), read the standard error of the
harness. The logs of the workers contain it, in lines with the session's ID:

```bash
kubectl --namespace aviary-runtime logs deployment/aviary --all-pods |
  grep <session>
```

### `runner_error`

Usually, Aviary lost contact with the sandbox during the turn, and did not get
it back in time. The message shows the reason:

- **`no worker has room`**: the sandbox had to wake on another worker, and all
  of them were full. [Add workers](./capacity.md#workers). If
  `sender has no more worker places` follows, the sender instead has as many
  [active sessions](../reference/limits.md#senders) as allowed, and has to stop
  some. With `the installation has no more worker places`, everyone together has
  as many as `limits.maxActiveSessions` allows.
- **`no longer has the turn`**: for example, an [upgrade](./upgrades.md#upgrade)
  replaced gVisor. Send the message again.
- **`out of reach`**: check the sandbox's worker and node, and the router in
  `ate-system`.

## A session is quarantined

Aviary could not confirm that a turn stopped, for example because it cannot
reach the sandbox. The agent might still be running. Until this is resolved,
later turns stay queued and nobody can work in the sandbox. Its files are kept.

1. Find the cause. The line names the `session`, the `turn`, the `reason` of the
   stop and the last `error`:

   ```bash
   kubectl --namespace aviary-system logs deployment/aviary-supervisor --all-pods |
     grep 'stop unconfirmed, session quarantined'
   ```

2. Restore the connection of the Supervisors to the database, the event log and
   Substrate. Aviary keeps trying. When the sandbox answers, it stops the turn
   and releases the session.
3. If the sandbox's node has failed,
   [delete the node](./upgrades.md#node-maintenance). The session then returns
   to its last stored state.
4. If the sandbox does not come back, cancel the queued turns and end the
   session. This deletes its files:

   ```bash
   aviary sessions delete <session>
   ```

[Check what the turn did](#before-you-repeat-a-turn) before you repeat it.

:::caution
Never edit the database to release a session. The agent might still be running
next to the turns that follow.
:::

## What agents cannot reach

### An agent cannot reach a host

Sandboxes reach only the [allowed hosts](./egress.md#allowed-hosts), and cannot
resolve other names. Add the host to `egress.allowedHosts`, which takes names,
not IP addresses. Ports other than 80 and 443 have to be part of the entry. For
a Service, use the full name, such as `models.llm.svc.cluster.local`.

### An MCP server's tools are missing

- **A server at a URL**: open it in the app and choose **Check**, which shows
  whether it answers and which tools it has. If a turn says that the agent can't
  use the server, the harness does not support MCP over HTTP.
- **A command**: a server that takes too long to start is left out of the turn.
  `npx` and `uvx` first download its package, so allow the host of the
  [package registry](./egress.md#allowed-hosts). To see what the server waits
  for, run the command in the terminal of the session.
