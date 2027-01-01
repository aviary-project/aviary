---
title: Uninstall
description: Remove Aviary from a cluster and keep its data, or delete everything.
---

Uninstalling keeps your data. If you install Aviary again in the same namespace, it
continues with all agents and conversations.

```bash
helm uninstall aviary --namespace aviary-system --cascade foreground --wait
```

Helm first waits until all sandboxes are stored, and then removes the rest. If it
times out, run the command again. To remove the app, use `kubectl delete` with its
[manifest](./installation.md#install-the-app).

The volumes, the keys and the CRDs stay in the cluster.

## Without Helm

If another tool applied the chart, or if the cluster cannot pull Aviary's images,
store the sandboxes first:

1. Delete the WorkerPool `aviary` in the namespace `aviary-runtime`.
2. Wait until this namespace has no pods, and then one more minute for the last
   snapshots.
3. Delete the SandboxConfig `gvisor-default`.
4. Remove the rest:
   - With Helm, add `--no-hooks` to the command above. This also completes an
     uninstallation that was interrupted.
   - With `kubectl delete --cascade foreground`, leave out everything that has the
     annotation `helm.sh/resource-policy: keep`, such as the volume with the
     snapshots.

## Delete all data

:::caution
This deletes all conversations, files and keys. You cannot undo it.
:::

1. Before you uninstall, delete the
   [declared spaces](./gitops.md#delete-a-declared-space).
2. Uninstall Aviary.
3. [Clear the nodes](./backup.md#restore), which keep images and snapshots.
4. Delete the namespaces and the CRDs:

   ```bash
   kubectl delete namespace aviary-system ate-system
   kubectl get crds,clustertrustbundles --output name |
     grep -E '\.(aviary-project|ate)\.dev(:|$)' | xargs kubectl delete
   ```

5. If you connected your own database and bucket, delete Aviary's data there.
