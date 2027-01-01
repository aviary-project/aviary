---
title: Mirrors
description: How to build and run Aviary in a network that does not reach the public registries.
---

`make` downloads images and packages from public registries, and the
releases of Agent Substrate and gVisor from their projects, when it builds
the images, runs the tests and creates the local cluster. If your network
does not reach them, name their mirrors in the environment, on the `make`
command line, or in `.env`: a file at the root of the repository that Git
ignores, with `NAME=value` lines without quotes.

| Variable | Mirror of |
| --- | --- |
| `DOCKER_IO`, `GCR_IO`, `GHCR_IO`, `QUAY_IO`, `REGISTRY_K8S_IO` | The registry of that name. The value is a registry, with a path if the mirror has one, such as `mirror.example.com/docker-hub`. The nodes of the local cluster also pull the images of these registries from the mirrors, over HTTPS. |
| `GOPROXY` | The Go module proxy. Go's own variable. |
| `NPM_CONFIG_REGISTRY` | The npm registry. npm's own variable. |
| `CRATES_IO` | crates.io. The value is a registry as Cargo names one, such as `sparse+https://mirror.example.com/crates/index/`. |
| `DEB_DEBIAN_ORG` | `http://deb.debian.org`, for the Debian packages of the harness images. The value is an address that serves `debian` and `debian-security`, such as `https://mirror.example.com/deb`. The images keep it as their package source. |
| `DL_CDN_ALPINELINUX_ORG` | `https://dl-cdn.alpinelinux.org`, for packages of the builds of the runner and the app. The value is an address that serves `alpine`, such as `https://mirror.example.com/apk`. |
| `SUBSTRATE_REPO` | The Agent Substrate repository, `https://github.com/agent-substrate/substrate`, for the source of its release, from which `make chart` builds the part of the chart that installs Substrate. |
| `STORAGE_GOOGLEAPIS_COM` | `https://storage.googleapis.com`, for the [gVisor releases](#the-releases-of-gvisor) that the sandboxes run in. The value is an address that serves the bucket `gvisor`, such as `https://mirror.example.com/gcs`. `make deploy` copies the releases into the local cluster's store. |

Most images are pulled by digests that the repository pins, so a mirror must
serve its registry's images unchanged. rustup takes the Rust toolchain from
the server in its own variable, `RUSTUP_DIST_SERVER`. `make release` also gets
the sources of the packages in the images, from `snapshot.debian.org`,
`github.com` and `distfiles.alpinelinux.org`.

## The images of the chart

In a cluster of your own, name the mirrors in the chart's values. They must have the
images at the same paths, and unchanged:

```yaml
mirrors:
  docker.io: mirror.example.com/docker-hub
  ghcr.io: mirror.example.com/ghcr
```

`files/images.yaml` in the chart's package lists the images. Name the mirrors
even if containerd on your nodes has them: Substrate pulls the images of the
sandboxes itself. The manifest of the [app](./installation.md#the-app) names its
image, so change it there.

## The releases of gVisor

atelet, Substrate's agent on each node, downloads the gVisor releases that
the sandboxes run in, and checks them against the sha256 sums of the
release. By default it downloads them from the public bucket `gs://gvisor`,
and in the local cluster from the chart's store. If your cluster does not
reach the bucket, copy the releases to the object storage, each at the path
that it has under `gs://gvisor`, and set their location in
`substrate.gvisor.location`, such as `s3://my-bucket/gvisor`. atelet reads
them there with its access to the object storage. With the chart's store,
the location can be `s3://aviary/gvisor`, as in the local cluster, where
`make gvisor` copies them.

The chart's SandboxConfig names the releases, one for each architecture of
each version. The release at `gs://gvisor/<path>` is also at
`https://storage.googleapis.com/gvisor/<path>`. To list those of a version of the
chart:

```bash
helm template aviary oci://ghcr.io/aviary-project/charts/aviary --version <version> \
  --kube-version 1.37 | grep -o 'gs://gvisor/.*zstd'
```
