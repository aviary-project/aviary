---
title: Upgrades and maintenance
description: Move to a new version or back to an earlier one, and take nodes out of service without losing files.
---

An upgrade keeps your agents, conversations and files. A patch version, such as
0.1.1, has only fixes. A minor version, such as 0.2.0, can also change the API,
the chart's values, the database and the release of Agent Substrate. Only the
latest minor version gets fixes.

Run release candidates and builds of `main` in a separate installation. Later
versions might not be able to use their database.

## Upgrade

Upgrade one minor version at a time. Otherwise, the earlier Supervisors can fail
while the new ones migrate the database. Before you upgrade to the next minor
version:

1. [Back up](./backup.md#back-up) the installation.
2. Apply Substrate's CRDs from the new chart, since Helm installs them only the
   first time:

   ```bash
   helm show crds oci://ghcr.io/aviary-project/charts/aviary --version <version> |
     kubectl apply --server-side --force-conflicts --filename -
   ```

3. If you set `substrate.gvisor.location`, copy the
   [gVisor releases](./mirrors.md#gvisor-releases) of the new chart there.
   Otherwise, the new workers do not become ready.
4. Remove the values that the chart no longer has. Helm refuses them.

Then upgrade the chart, and apply the manifest of the new
[app](./installation.md#install-the-app):

```bash
helm upgrade aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --values my-values.yaml --wait --timeout 10m
```

If you have no file with your values, leave out `--values`. Helm then keeps the
values that are set.

The earlier Supervisors keep running until the new ones have migrated the
database and are ready. If a migration fails, they stay.

Running turns continue, unless the release notes say that the version replaces
gVisor. In that case, upgrade outside working hours: running turns fail with
[`runner_error`](./troubleshooting.md#runner_error), and background work ends.

## Roll back

You can switch between patch versions of the same minor version, because they
have the same database schema:

```bash
helm rollback aviary --namespace aviary-system --wait
```

An earlier minor version might not start on the migrated database. To return to
one, [restore its backup](./backup.md#restore). Everything since then is lost.

## Sandboxes after an upgrade

A session gets the new images the next time its sandbox wakes, or the time after
if a turn or background work has to continue first. The same applies after you
change the image or the size of a sandbox. The sandbox then starts from scratch:
`/home` and the conversation are kept, and everything else is deleted, such as
`/tmp`. To apply a change at once,
[restart the sandbox](../use/conversations.md#work-in-the-sandbox).

Sandboxes that spaces define keep the images that they name. Keep those images
in the registry.

If a new image does not start or cannot read the conversation, turns fail with
[`sandbox_failed`](./troubleshooting.md#sandbox_failed) or
[`resume_failed`](../reference/api/turns.md#failure-reasons). Correct the image
or roll back, and send the message again. The sessions continue where they
stopped.

## Node maintenance

Make sure that the other nodes have capacity for the node's workers, and drain
it:

```bash
kubectl drain <node> --ignore-daemonsets --delete-emptydir-data
```

Aviary notices this within a minute, puts the node's sandboxes to sleep and
stores them. Running turns and background work continue on other workers. A turn
that finds no capacity there within 30 minutes fails with
[`runner_error`](./troubleshooting.md#runner_error). A change of
`workers.replicas` or `workers.resources` moves sandboxes in the same way.

:::caution
Give workers up to an hour to stop, also in the settings of your autoscaler and
of node upgrades. A sandbox that is not stored in time, for example on a spot
instance, loses what the agent did since it last slept.
:::

If a node fails, its sandboxes go back to when they last slept. Their sessions
are blocked until Kubernetes has removed the node's pods. Running turns fail
with [`sandbox_lost`](./troubleshooting.md#sandbox_lost) when that happens, or
after 30 minutes with `runner_error`. If the node does not come back, delete it:

```bash
kubectl delete node <node>
```

A drain can also move parts of Aviary that run only once.
[Availability](./architecture.md#availability) describes what stops in the
meantime.
