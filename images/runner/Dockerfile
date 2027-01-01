ARG DOCKER_IO=docker.io

# The A2UI agent SDK, bundled for the runner's QuickJS, and the skill that it
# writes from the agents' catalog.
FROM --platform=$BUILDPLATFORM ${DOCKER_IO}/library/node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS a2ui
ARG NPM_CONFIG_REGISTRY
WORKDIR /src/a2ui
COPY a2ui/package.json a2ui/package-lock.json a2ui/.npmrc ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY a2ui ./
RUN npm run build
# The build context project is the repository.
RUN --mount=type=bind,from=project,source=images/licenses,target=/gather \
    npm ls --omit=dev --all --parseable > /tmp/packages && \
    sed -n 's|^.*/node_modules/\(.*\)$|\1 &|p' /tmp/packages | sh /gather/gather.sh /licenses/a2ui
# The SBOM of the image takes the bundled packages from this one. npm makes none without a version.
RUN npm pkg set version=0.0.0 && npm sbom --omit=dev --sbom-format=spdx > /licenses/a2ui.spdx.json

# The compiler runs on the platform of the build, and compiles for that of the image with xx.
FROM --platform=$BUILDPLATFORM ${DOCKER_IO}/tonistiigi/xx:1.10.0@sha256:40fe21f44bb8cddf1eb1226db190d0a984118f62ee02a91b77d99448d28264a6 AS xx

FROM --platform=$BUILDPLATFORM ${DOCKER_IO}/library/rust:1.99.1-alpine3.24@sha256:44819b27be4c97b0e4d7203bd2e02c4820f97700211b6a37fb4c246a2de59383 AS build
COPY --from=xx / /
ENV RUSTUP_AUTO_INSTALL=0
# With mimalloc, the compiler takes a quarter of the time that it does with
# musl's own allocator, and makes the same runner. cargo-auditable has the
# compiler write into the runner which crates it has, for the SBOM of the image.
# Only the program is taken from its package, which asks for Alpine's compiler.
# DL_CDN_ALPINELINUX_ORG replaces the Alpine package server with a mirror.
ARG DL_CDN_ALPINELINUX_ORG=https://dl-cdn.alpinelinux.org
RUN sed -i "s|https://dl-cdn.alpinelinux.org|$DL_CDN_ALPINELINUX_ORG|" /etc/apk/repositories && \
    apk add --no-cache clang lld mimalloc2 && \
    apk fetch --no-cache --stdout cargo-auditable | tar -xz -C / usr/bin/cargo-auditable
ARG TARGETPLATFORM
RUN xx-apk add --no-cache gcc musl-dev
# Bubblewrap confines the harness and the commands that people run in the
# sandbox. It is linked statically, so that it runs in any harness image. With
# it goes what Alpine lists of its package, for the SBOM and the sources of the
# image.
RUN xx-apk add --no-cache bubblewrap-static && \
    cp "$(xx-info sysroot)usr/bin/bwrap.static" /bwrap && \
    awk -v RS= '/(^|\n)P:bubblewrap-static(\n|$)/ { print $0 "\n" }' "$(xx-info sysroot)lib/apk/db/installed" > /installed && \
    [ -s /installed ]
# A registry that replaces crates.io, if set.
ARG CRATES_IO
RUN [ -z "$CRATES_IO" ] || cat > "$CARGO_HOME/config.toml" <<EOF
[source.crates-io]
replace-with = "mirror"
[source.mirror]
registry = "$CRATES_IO"
EOF
# The build context is the runner's crate.
WORKDIR /src
COPY . .
COPY --from=a2ui /src/a2ui/dist a2ui/dist
# The builds of all checkouts share Cargo's output. Cargo goes by the times of
# the files, and could take the runner of another checkout for this one's: the
# touch has it compile this source. The lock keeps another build from putting
# its runner there before this one is copied.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,id=aviary-runner-$TARGETPLATFORM,target=/src/target,sharing=locked \
    touch src/main.rs && \
    LD_PRELOAD=/usr/lib/libmimalloc.so.2 xx-cargo auditable build --release --locked && \
    cp "target/$(xx-cargo --print-target-triple)/release/aviary-runner" /aviary-runner && \
    xx-verify --static /aviary-runner /bwrap
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=bind,from=project,source=images/licenses,target=/gather \
    cargo tree --locked --edges normal --prefix none --format '{p}' > /tmp/crates && \
    grep -v -e '(proc-macro)' -e '^aviary-runner ' /tmp/crates | sort -u | sed 's/ v/ /' | \
        while read -r name version _; do echo "$name $(ls -d "$CARGO_HOME"/registry/src/*/"$name-$version" | head -n 1)"; done | \
        sh /gather/gather.sh /licenses/aviary-runner && \
    cp "$(rustc --print sysroot)/share/doc/rust/COPYRIGHT-library.html" /licenses/aviary-runner/rust.html && \
    printf '%s\n' bubblewrap libcap musl | sh /gather/gather.sh /licenses/bwrap

FROM scratch
COPY --from=build /aviary-runner /aviary-runner
COPY --from=build /bwrap /bwrap
COPY --from=build /installed /lib/apk/db/installed
COPY --from=project LICENSE NOTICE /licenses/
COPY --from=a2ui /licenses /licenses
COPY --from=build /licenses /licenses
