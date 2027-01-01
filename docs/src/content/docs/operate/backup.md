---
title: Backup and restore
description: Save the data and the keys of an installation together, and restore them in the same or in a new cluster.
---

A backup has three parts that must match: the database, the object storage and
the keys.

## What to back up

| Part | Your own | The chart's |
| --- | --- | --- |
| [Database](./storage.md#database) | The database in `database.external` | The volume of the claim `data-aviary-postgres-0` |
| [Object storage](./storage.md#object-storage) | `objectStorage.location`, and `objectStorage.files.location` if set | The volume of the claim `aviary-store` |
| Keys | The Secrets in `encryption.secret` and `auth.masterKey.secret` | The Secrets `aviary-encryption` and `aviary-master-key` |
| Certificate authority that sandboxes trust | The Secret `egress-mitm-ca-pool` in `ate-system` | The same |

:::caution
The database and the object storage must be from the same moment. A session
cannot continue without the snapshot that its record names.
:::

Also keep what you applied to the cluster yourself: the Secrets that your values
name, and the resources that [declare spaces](./gitops.md) with their Secrets.

## Back up

First save the chart's version and values, and the keys with their namespaces:

```bash
helm get metadata aviary --namespace aviary-system > release.txt
helm get values aviary --namespace aviary-system --output yaml > values.yaml
{
  kubectl get namespace aviary-system ate-system --output yaml
  echo ---
  kubectl --namespace aviary-system get secret aviary-encryption aviary-master-key --output yaml
  echo ---
  kubectl --namespace ate-system get secret egress-mitm-ca-pool --output yaml
} | grep -vE '^ +(creationTimestamp|resourceVersion|uid):' > keys.yaml
```

If your values name other Secrets for the keys, save those instead. Keep
`keys.yaml` apart from the database, because it decrypts the secrets there. Save
all three files again after an upgrade, and after you change a value or a key.

### Your own database and bucket

Turn on point-in-time recovery for both. Aviary keeps running, but the backup
lacks what awake sandboxes did since they last slept. Try a restore before you
rely on it.

If one of the two has no point-in-time recovery, use the steps below.

### The chart's volumes

Aviary is down during these steps, so that nothing changes between the copies.

1. [Uninstall](./uninstall.md) the chart. This first stores every sandbox, and
   keeps the volumes and the Secrets:

   ```bash
   helm uninstall aviary --namespace aviary-system --cascade foreground --wait
   ```

2. Take a volume snapshot of each claim, or
   [copy the volumes](#copy-the-volumes). Copy your own database or bucket with
   its own tools.
3. When the copies are complete, install the version in `release.txt` again. The
   sessions continue where they stopped:

   ```bash
   helm upgrade --install aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
     --namespace aviary-system --create-namespace --values values.yaml --wait --timeout 10m
   ```

### Copy the volumes

While Aviary is uninstalled, this copies both volumes into files:

```bash
copy() {
  kubectl --namespace aviary-system apply --filename - >&2 <<EOF
apiVersion: v1
kind: Pod
metadata: {name: copy-$1}
spec:
  containers:
    - name: copy
      image: docker.io/library/busybox:1.37
      command: [sleep, infinity]
      volumeMounts: [{name: data, mountPath: /data}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $1}}]
EOF
  kubectl --namespace aviary-system wait "pod/copy-$1" --for condition=Ready --timeout 5m >&2
  kubectl --namespace aviary-system exec --stdin "copy-$1" -- sh -c "$2" &&
    kubectl --namespace aviary-system delete pod "copy-$1" --now >&2
}

copy data-aviary-postgres-0 'tar -cf - -C /data .' > database.tar &&
  copy aviary-store 'tar -cf - -C /data .' > store.tar &&
  tar -tf database.tar > /dev/null && tar -tf store.tar > /dev/null && echo complete
```

Continue only after this prints `complete`.

## Restore

Agents, conversations and files return to the state of the backup. Everything
later is lost.

:::caution
Two installations must not use the same database or bucket. Before you restore
in a new cluster, make sure that the original installation no longer runs.
:::

1. In the same cluster, uninstall the chart as above. If no Supervisor runs,
   this cannot finish. Then
   [remove the chart by hand](./uninstall.md#without-helm), and delete the pods
   of the workers with `--force`, since nothing has to be stored.

   Also clear the nodes. They remember the latest snapshot of each session, and
   refuse an earlier one:

   ```bash
   for node in $(kubectl get nodes --output name); do
     kubectl --namespace ate-system debug "$node" --image docker.io/library/busybox:1.37 \
       --profile sysadmin -- rm -rf /host/var/lib/ate /host/var/lib/atelet
   done
   kubectl --namespace ate-system wait pods --selector app.kubernetes.io/managed-by=kubectl-debug \
     --for jsonpath='{.status.phase}'=Succeeded --timeout 5m
   kubectl --namespace ate-system delete pods --selector app.kubernetes.io/managed-by=kubectl-debug
   ```

2. Restore the namespaces and the keys:

   ```bash
   kubectl apply --server-side --force-conflicts --filename keys.yaml
   ```

3. In a new cluster, create the Secrets that your values name. Change the values
   that depend on the cluster, such as `substrate.kubernetesIssuer`.
4. If you use one of the chart's volumes,
   [restore it](#restore-the-charts-volumes) now, before your own database or
   bucket.
5. Restore your own database and bucket to the same moment, with their own
   tools. The bucket must have the same location as before, because the records
   name it.
6. If the values set `sandbox.retentionSeconds`, raise it. Otherwise, sessions
   without a message for that long end at once, and their files are deleted.
7. Install the version of the backup with its values, as
   [above](#the-charts-volumes).
8. In a new cluster, apply the [app](./installation.md#install-the-app) and all
   resources that [declare spaces](./gitops.md). Once a `Space` exists, Aviary
   deletes what its missing resources declared before, except agents.

### Restore the chart's volumes

In a new cluster, create the claims first: install the version of the backup,
and uninstall it again. Your own database, if you use one, must still be empty
at that time.

Then put back the files, with `copy` from [above](#copy-the-volumes):

```bash
copy data-aviary-postgres-0 'find /data -mindepth 1 -delete; tar -xpf - -C /data' < database.tar
copy aviary-store 'find /data -mindepth 1 -delete; tar -xpf - -C /data' < store.tar
```

If you took volume snapshots, create the claims from them instead, under the
same names. Then add `--take-ownership` to the installation.
