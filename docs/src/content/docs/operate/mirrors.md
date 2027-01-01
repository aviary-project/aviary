---
title: Mirrors
description: Run Aviary in a cluster that cannot reach the public registries.
---

Aviary's images come from `ghcr.io` and `docker.io`, and the gVisor releases that run
the sandboxes from Google Cloud Storage. If your cluster cannot reach them, for
example because it is air-gapped, host copies of both.

## Images

Name your mirrors in the chart's values:

```yaml
mirrors:
  docker.io: mirror.example.com/docker-hub
  ghcr.io: mirror.example.com/ghcr
```

The mirrors must have the images at the same paths and unchanged, because the chart
pins them by digest. The file `files/images.yaml` in the chart lists them:

```bash
helm pull oci://ghcr.io/aviary-project/charts/aviary --version <version> --untar
```

- Set these values even if your nodes already use mirrors. Substrate pulls the images
  of sandboxes itself, and does not know the configuration of the nodes.
- If a mirror needs credentials, set up a
  [credential provider](./installation.md#private-registries) on the nodes.
- The [app](./installation.md#install-the-app) has its own manifest. Change the
  address of its image there.

## gVisor releases

1. List the releases that the chart names:

   ```bash
   helm template aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
     --kube-version 1.37 | grep -o 'gs://gvisor/.*zstd'
   ```

2. Download them. The release at `gs://gvisor/<path>` is also at
   `https://storage.googleapis.com/gvisor/<path>`.
3. Copy each one to your [object storage](./storage.md#object-storage), such as to
   `s3://example-bucket/gvisor/<path>`. Substrate needs read access to this location.
   In the chart's own store, use `s3://aviary/gvisor/<path>`.
4. Name the location in the chart's values:

   ```yaml
   substrate:
     gvisor:
       location: s3://example-bucket/gvisor
   ```
