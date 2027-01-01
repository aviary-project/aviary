---
title: Upgrades and rollbacks
description: What a new version can change, how to upgrade to it, and when you can go back.
---

An upgrade keeps your agents, conversations and files. A patch version, such
as 0.1.1, has only fixes. A minor version, such as 0.2.0, can also change the
API, the chart's values, the database and the release of Agent Substrate.

Run release candidates and builds of `main` in an installation of their own. A
version may not be able to use their database.

## Upgrade

Before you upgrade to another minor version:

1. [Back up](./backup.md) the installation.
2. Apply Substrate's CRDs from the new chart, since Helm installs them only the
   first time:

   ```bash
   helm show crds oci://ghcr.io/aviary-project/charts/aviary --version 0.2.0 |
     kubectl apply --server-side --force-conflicts --filename -
   ```

3. If you set `substrate.gvisor.location`, copy the new chart's
   [releases of gVisor](./mirrors.md#the-releases-of-gvisor) there. New workers wait
   for them.
4. Remove the values that the chart no longer has. Helm refuses them.

Then run `helm upgrade` with the new chart, as for the
[installation](./installation.md#the-chart), and apply the manifest of the new
[app](./installation.md#the-app). If the release notes say that the version replaces
gVisor, do so while nobody works: running turns fail with `runner_error`, and
background work ends.

The new pods migrate the database before their Supervisors start, while the
earlier Supervisors go on. If a migration fails, the new pods do not start, and
the earlier ones stay.

## Roll back

Patch versions of the same minor version have the same database schema, so you
can go back from one to another:

```bash
helm rollback aviary --namespace aviary-system --wait
```

Going back to an earlier minor version is not supported. Its Supervisors may
not start on the migrated database.

## Sandboxes

After a change of a sandbox's image or size, or an upgrade that brings
another runner, a session gets the new ones the next time its sandbox wakes.
The sandbox starts anew then. Its `/home` and the conversation stay. What the
agent put elsewhere, such as in `/tmp`, is gone. A sandbox that is awake stays
as it is until it sleeps or is
[restarted](../use/conversations.md#restart-or-resize-the-sandbox), and one that
sleeps during a turn or background work until that is over.

Sandboxes that spaces define keep the images that they name, so keep those in
the registry.

If a new version does not start, or cannot read the conversations, turns fail
with [`sandbox_failed`](./troubleshooting.md#turns-fail-with-sandbox_failed) or
`resume_failed`. Correct the image or roll back, and send the message again:
the sessions go on where they were.
