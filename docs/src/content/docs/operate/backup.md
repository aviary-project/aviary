---
title: Backup and restore
description: What to back up so that agents, conversations and files come back, and how to restore it.
---

A backup has three parts:

| Part | The chart's | Your own |
| --- | --- | --- |
| [Database](./storage.md#the-database) | The volume of the claim `data-aviary-postgres-0` | `database.external` |
| [Object storage](./storage.md#snapshots) | The volume of the claim `aviary-store` | `objectStorage.location`, and `objectStorage.files.location` if set |
| Keys | The Secrets `aviary-encryption` and `aviary-master-key`, and `egress-mitm-ca-pool` in `ate-system` | `encryption.secret` and `auth.masterKey.secret`, but the same `egress-mitm-ca-pool` |

**The database and the object storage must be of the same moment.** A session
cannot go on without the snapshot that its record names.

Keep what you applied to the cluster yourself as well: the Secrets that the values
name, and the resources that [declare spaces](./spaces.md) with their Secrets.

## Back up

Save the chart's version and values, which Helm forgets with the release, and the
keys with their namespaces. The keys open the secrets in the database, so keep them
apart from it:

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

[Uninstall](./installation.md#remove-aviary) the chart. This first stores every
sandbox, and keeps the volumes and the Secrets:

```bash
helm uninstall aviary --namespace aviary-system --cascade foreground --wait
```

Now nothing changes any more. Copy a database and a bucket of your own with their
tools, and the chart's volumes with volume snapshots, or into files:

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

Once it has said `complete`, install the same version again. The sessions go on
where they were:

```bash
helm upgrade --install aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --namespace aviary-system --create-namespace --values values.yaml --wait --timeout 10m
```

Aviary can go on during the backup if both are copied at one moment, such as by a
group snapshot of the volumes, or by point-in-time recovery of your own database and
bucket. What awake sandboxes did since they last slept is then missing.

## Restore

In a new cluster:

- Make the Secrets that the values name, and change the values that belong to the
  cluster, such as `substrate.kubernetesIssuer`.
- If you use a volume of the chart's, install the version of the backup, which makes it.
  A database of your own must still be empty then.
- At the end, also apply the [app](./installation.md#the-app) and the resources that
  [declare spaces](./spaces.md).

Uninstall the chart, as for a backup. If the Supervisors do not run, that waits for
them in vain: remove it [by hand](./installation.md#remove-aviary), and delete the
workers' pods with `--force`, since nothing has to be stored.

Nodes remember the latest snapshot of each session that they ran, and refuse an
earlier one. Have them forget all:

```bash
for node in $(kubectl get nodes --output name); do
  kubectl --namespace aviary-system debug "$node" --image docker.io/library/busybox:1.37 \
    --profile sysadmin -- rm -rf /host/var/lib/ate /host/var/lib/atelet
done
kubectl --namespace aviary-system wait pods --selector app.kubernetes.io/managed-by=kubectl-debug \
  --for jsonpath='{.status.phase}'=Succeeded --timeout 5m
kubectl --namespace aviary-system delete pods --selector app.kubernetes.io/managed-by=kubectl-debug
```

Put back all three parts. **Two installations must not use the same database or
bucket.** A bucket of your own has to be at the same location as before, since the
records name it. For volumes in files, with `copy` from above:

```bash
copy data-aviary-postgres-0 'find /data -mindepth 1 -delete; tar -xpf - -C /data' < database.tar
copy aviary-store 'find /data -mindepth 1 -delete; tar -xpf - -C /data' < store.tar
kubectl apply --server-side --force-conflicts --filename keys.yaml
```

From volume snapshots, make the claims again under their names, and add
`--take-ownership` to the installation.

Install the version of the backup with its values. If `sandbox.retentionSeconds` is
set, raise it for this: sessions that have had no message for that long end at once.
Agents, conversations and files are then as they were, and what came later is gone.
